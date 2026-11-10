package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	ruleassets "trashcleanup/assets"
	"trashcleanup/internal/cleaner"
	"trashcleanup/internal/config"
	"trashcleanup/internal/duplicates"
	"trashcleanup/internal/largefiles"
	"trashcleanup/internal/safety"
	"trashcleanup/internal/winutil"
)

type LargeFilesRequest struct {
	Roots       []string `json:"roots"`
	ThresholdMB int      `json:"thresholdMB"`
}

type DuplicatesRequest struct {
	Roots     []string `json:"roots"`
	MinSizeMB int      `json:"minSizeMB"`
}

// FileDeleteRequest asks DeleteFiles to remove user-selected files. Permanent
// false (the default) moves files to the Recycle Bin; Permanent true deletes
// them permanently via os.Remove.
type FileDeleteRequest struct {
	Paths     []string `json:"paths"`
	Permanent bool     `json:"permanent"`
}

type App struct {
	ctx context.Context

	mu               sync.Mutex
	cfg              config.Config
	configWarning    string
	policy           *safety.Policy
	logger           *config.Logger
	scanner          *cleaner.Scanner
	cleaner          *cleaner.Cleaner
	cancelScan       context.CancelFunc
	cancelLargeFiles context.CancelFunc
	cancelDuplicates context.CancelFunc
	activeTaskID     string
	largeFilesTaskID string
	duplicatesTaskID string
	scanSeq          atomic.Int64
	fileSession      map[string]time.Time
	recycleFn        func([]string) (winutil.RecycleResult, error)
}

func NewApp() *App {
	return &App{
		fileSession: map[string]time.Time{},
		recycleFn:   winutil.RecyclePaths,
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	cfg, err := config.Load()
	if err != nil {
		a.configWarning = err.Error()
	}
	a.cfg = cfg
	a.policy = safety.NewPolicy()
	dir, dirErr := config.Dir()
	if dirErr != nil {
		a.configWarning = joinWarning(a.configWarning, dirErr.Error())
	} else {
		logger, loggerErr := config.NewLogger(dir, cfg.LogRetentionDays)
		if loggerErr == nil {
			a.logger = logger
			_ = logger.Prune(time.Now())
		} else {
			a.configWarning = joinWarning(a.configWarning, loggerErr.Error())
		}
	}
	a.scanner = cleaner.NewScanner(a.policy)
	a.cleaner = cleaner.NewCleaner(a.policy, a.logger)
}

func (a *App) shutdown(ctx context.Context) {
	a.mu.Lock()
	if a.cancelScan != nil {
		a.cancelScan()
		a.cancelScan = nil
	}
	if a.cancelLargeFiles != nil {
		a.cancelLargeFiles()
		a.cancelLargeFiles = nil
	}
	if a.cancelDuplicates != nil {
		a.cancelDuplicates()
		a.cancelDuplicates = nil
	}
	logger := a.logger
	a.mu.Unlock()
	if logger != nil {
		_ = logger.Prune(time.Now())
	}
}

func joinWarning(existing, next string) string {
	if existing == "" {
		return next
	}
	return existing + "；" + next
}

func (a *App) GetConfig() (config.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg, nil
}

func (a *App) GetConfigWarning() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.configWarning
}

func (a *App) currentRulesLocked() ([]cleaner.Rule, error) {
	builtin, err := cleaner.LoadBuiltinRules(ruleassets.Rules)
	if err != nil {
		return nil, err
	}
	return cleaner.ApplyConfig(builtin, a.cfg)
}

func (a *App) GetRules() ([]cleaner.Rule, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentRulesLocked()
}

func normalizeCustomRules(rules []config.CustomRule) []config.CustomRule {
	now := time.Now().UnixNano()
	seen := map[string]bool{}
	out := make([]config.CustomRule, 0, len(rules))
	for i, rule := range rules {
		rule.Name = strings.TrimSpace(rule.Name)
		rule.ID = strings.TrimSpace(rule.ID)
		if !strings.HasPrefix(rule.ID, "user.") || seen[rule.ID] {
			rule.ID = fmt.Sprintf("user.%d.%d", now, i)
		}
		seen[rule.ID] = true
		for j := range rule.Paths {
			rule.Paths[j] = strings.TrimSpace(rule.Paths[j])
		}
		out = append(out, rule)
	}
	return out
}

func (a *App) validateCustomRulesLocked(cfg config.Config) error {
	builtin, err := cleaner.LoadBuiltinRules(ruleassets.Rules)
	if err != nil {
		return err
	}
	rules, err := cleaner.ApplyConfig(builtin, cfg)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if rule.Builtin {
			continue
		}
		paths, err := cleaner.ExpandRulePaths(rule)
		if err != nil {
			return fmt.Errorf("自定义规则 %q: %w", rule.Name, err)
		}
		for _, path := range paths {
			if err := a.policy.ValidateRuleRoot(path, false); err != nil {
				return fmt.Errorf("自定义规则 %q: %w", rule.Name, err)
			}
		}
	}
	return nil
}

func (a *App) SaveConfig(cfg config.Config) (config.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cfg = config.Normalize(cfg)
	cfg.CustomRules = normalizeCustomRules(cfg.CustomRules)
	if err := a.validateCustomRulesLocked(cfg); err != nil {
		return cfg, err
	}
	if err := config.Save(cfg); err != nil {
		return cfg, err
	}
	a.cfg = cfg
	if a.logger != nil {
		a.logger.SetRetentionDays(cfg.LogRetentionDays)
	}
	return cfg, nil
}

func buildWarnings(isAdmin bool, rules []cleaner.Rule, running []string) []string {
	var warnings []string
	if len(running) > 0 {
		warnings = append(warnings, fmt.Sprintf("以下程序正在运行，相关缓存可能被跳过：%s", strings.Join(running, "、")))
	}
	if !isAdmin {
		for _, rule := range rules {
			if rule.Enabled && rule.RequiresAdmin {
				warnings = append(warnings, "部分清理项需要管理员权限，点击“以管理员身份重启”后可清理。")
				break
			}
		}
	}
	return warnings
}

func (a *App) ScanJunk(categories []string) (cleaner.ScanResult, error) {
	taskID := fmt.Sprintf("scan-%d", a.scanSeq.Add(1))
	a.mu.Lock()
	if a.cancelScan != nil {
		a.cancelScan()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelScan = cancel
	a.activeTaskID = taskID
	rules, err := a.currentRulesLocked()
	exclusions := append([]string{}, a.cfg.Exclusions...)
	a.mu.Unlock()
	if err != nil {
		cancel()
		a.mu.Lock()
		if a.activeTaskID == taskID {
			a.cancelScan = nil
			a.activeTaskID = ""
		}
		a.mu.Unlock()
		return cleaner.ScanResult{}, err
	}
	var enabledRules []cleaner.Rule
	for _, rule := range rules {
		if rule.Enabled {
			enabledRules = append(enabledRules, rule)
		}
	}

	isAdmin := winutil.IsAdmin()
	var progressMu sync.Mutex
	var lastEmit time.Time
	result, err := a.scanner.Scan(ctx, enabledRules, cleaner.ScanOptions{
		Categories: categories,
		IsAdmin:    isAdmin,
		Exclusions: exclusions,
	}, func(p cleaner.Progress) {
		progressMu.Lock()
		defer progressMu.Unlock()
		now := time.Now()
		if now.Sub(lastEmit) < 100*time.Millisecond {
			return
		}
		lastEmit = now
		p.TaskID = taskID
		runtime.EventsEmit(a.ctx, "scan:progress", p)
	})
	cancel()

	a.mu.Lock()
	if a.activeTaskID == taskID {
		a.cancelScan = nil
		a.activeTaskID = ""
	}
	a.mu.Unlock()
	if err != nil {
		return result, err
	}

	running, _ := winutil.RunningProcesses([]string{"chrome.exe", "msedge.exe", "firefox.exe", "discord.exe", "Code.exe"})
	result.TaskID = taskID
	result.Warnings = buildWarnings(isAdmin, enabledRules, running)
	runtime.EventsEmit(a.ctx, "scan:done", map[string]string{"taskId": taskID})
	return result, nil
}

func (a *App) CancelScan() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancelScan != nil {
		a.cancelScan()
	}
	return nil
}

func (a *App) CancelLargeFiles() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancelLargeFiles != nil {
		a.cancelLargeFiles()
	}
	return nil
}

func (a *App) CancelDuplicates() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancelDuplicates != nil {
		a.cancelDuplicates()
	}
	return nil
}

func (a *App) CleanJunk(ruleIDs []string) (cleaner.CleanReport, error) {
	a.mu.Lock()
	rules, err := a.currentRulesLocked()
	exclusions := append([]string{}, a.cfg.Exclusions...)
	logger := a.logger
	a.mu.Unlock()
	if err != nil {
		return cleaner.CleanReport{}, err
	}
	isAdmin := winutil.IsAdmin()
	report, err := a.cleaner.Clean(a.ctx, rules, ruleIDs, cleaner.CleanOptions{
		IsAdmin:    isAdmin,
		Exclusions: exclusions,
	})
	if err != nil {
		return report, err
	}
	if logger != nil {
		_ = logger.Prune(time.Now())
	}
	return report, nil
}

func (a *App) ScanLargeFiles(req LargeFilesRequest) (largefiles.Result, error) {
	taskID := fmt.Sprintf("large-%d", a.scanSeq.Add(1))
	a.mu.Lock()
	if a.cancelLargeFiles != nil {
		a.cancelLargeFiles()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelLargeFiles = cancel
	a.largeFilesTaskID = taskID
	policy := a.policy
	exclusions := append([]string{}, a.cfg.Exclusions...)
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		if a.largeFilesTaskID == taskID {
			a.cancelLargeFiles = nil
			a.largeFilesTaskID = ""
		}
		a.mu.Unlock()
	}()

	result, err := largefiles.Scan(ctx, policy, largefiles.Options{
		Roots:          req.Roots,
		ThresholdBytes: int64(req.ThresholdMB) * 1024 * 1024,
		Exclusions:     exclusions,
	}, func(p largefiles.Progress) {
		runtime.EventsEmit(a.ctx, "largefiles:progress", p)
	})
	if err != nil {
		return result, err
	}
	paths := make([]string, 0, len(result.Files))
	for _, file := range result.Files {
		paths = append(paths, file.Path)
	}
	a.addSessionPaths(paths)
	return result, nil
}

func (a *App) ScanDuplicates(req DuplicatesRequest) (duplicates.Result, error) {
	taskID := fmt.Sprintf("dup-%d", a.scanSeq.Add(1))
	a.mu.Lock()
	if a.cancelDuplicates != nil {
		a.cancelDuplicates()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelDuplicates = cancel
	a.duplicatesTaskID = taskID
	policy := a.policy
	exclusions := append([]string{}, a.cfg.Exclusions...)
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		if a.duplicatesTaskID == taskID {
			a.cancelDuplicates = nil
			a.duplicatesTaskID = ""
		}
		a.mu.Unlock()
	}()

	result, err := duplicates.Scan(ctx, policy, duplicates.Options{
		Roots:        req.Roots,
		MinSizeBytes: int64(req.MinSizeMB) * 1024 * 1024,
		Exclusions:   exclusions,
	}, func(p duplicates.Progress) {
		runtime.EventsEmit(a.ctx, "duplicates:progress", p)
	})
	if err != nil {
		return result, err
	}
	paths := make([]string, 0)
	for _, group := range result.Groups {
		for _, file := range group.Files {
			paths = append(paths, file.Path)
		}
	}
	a.addSessionPaths(paths)
	return result, nil
}

func (a *App) addSessionPaths(paths []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for path, added := range a.fileSession {
		if now.Sub(added) > time.Hour {
			delete(a.fileSession, path)
		}
	}
	if len(a.fileSession)+len(paths) > 10000 {
		// Keep the current scan's paths rather than stale entries from older
		// scans, then enforce the cap during insertion below.
		a.fileSession = map[string]time.Time{}
	}
	for _, path := range paths {
		if len(a.fileSession) >= 10000 {
			break
		}
		canonical, err := safety.CanonicalPath(path)
		if err != nil {
			continue
		}
		a.fileSession[canonical] = now
	}
}

func (a *App) sessionAllows(canonical string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	added, ok := a.fileSession[canonical]
	return ok && now.Sub(added) <= time.Hour
}

func addReportError(report *cleaner.CleanReport, err error) {
	if err == nil || len(report.Errors) >= 20 {
		return
	}
	report.Errors = append(report.Errors, err.Error())
}

func addReportSkipped(report *cleaner.CleanReport, path, reason string, size int64) {
	report.SkippedCount++
	if len(report.Skipped) < 200 {
		report.Skipped = append(report.Skipped, cleaner.SkippedItem{Path: path, Reason: reason, Bytes: size})
	}
}

func (a *App) DeleteFiles(req FileDeleteRequest) (cleaner.CleanReport, error) {
	start := time.Now()
	report := cleaner.CleanReport{Skipped: []cleaner.SkippedItem{}, Errors: []string{}}
	a.mu.Lock()
	policy := a.policy
	logger := a.logger
	exclusions := append([]string{}, a.cfg.Exclusions...)
	recycleFn := a.recycleFn
	a.mu.Unlock()

	seen := map[string]bool{}
	for _, raw := range req.Paths {
		if a.ctx.Err() != nil {
			report.Canceled = true
			break
		}
		canonical, err := safety.CanonicalPath(raw)
		if err != nil {
			addReportError(&report, err)
			continue
		}
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		if safety.IsExcluded(exclusions, canonical) {
			addReportSkipped(&report, canonical, "排除项", 0)
			if logger != nil {
				logger.LogClean("user.files", canonical, 0, "blocked", "排除项")
			}
			continue
		}
		if !a.sessionAllows(canonical, time.Now()) {
			addReportSkipped(&report, canonical, "文件不在本次扫描结果中", 0)
			if logger != nil {
				logger.LogClean("user.files", canonical, 0, "blocked", "文件不在本次扫描结果中")
			}
			continue
		}
		if err := policy.ValidateStandaloneFile(canonical); err != nil {
			addReportSkipped(&report, canonical, err.Error(), 0)
			if logger != nil {
				logger.LogClean("user.files", canonical, 0, "blocked", err.Error())
			}
			continue
		}
		info, err := os.Lstat(canonical)
		if err != nil {
			addReportSkipped(&report, canonical, err.Error(), 0)
			continue
		}
		if req.Permanent {
			if err := os.Remove(canonical); err != nil {
				addReportSkipped(&report, canonical, err.Error(), info.Size())
				if logger != nil {
					logger.LogClean("user.files", canonical, info.Size(), "skipped", err.Error())
				}
				continue
			}
			report.FreedBytes += info.Size()
			report.DeletedFiles++
			report.DeletedEntries++
			if logger != nil {
				logger.LogClean("user.files", canonical, info.Size(), "deleted", "")
			}
			a.mu.Lock()
			delete(a.fileSession, canonical)
			a.mu.Unlock()
			continue
		}

		result, err := recycleFn([]string{canonical})
		if err != nil {
			addReportError(&report, err)
			addReportSkipped(&report, canonical, err.Error(), info.Size())
			if logger != nil {
				logger.LogClean("user.files", canonical, info.Size(), "skipped", err.Error())
			}
			continue
		}
		if result.Recycled <= 0 {
			reason := "未移入回收站"
			if len(result.Errors) > 0 {
				reason = strings.Join(result.Errors, "；")
			}
			addReportSkipped(&report, canonical, reason, info.Size())
			if logger != nil {
				logger.LogClean("user.files", canonical, info.Size(), "skipped", reason)
			}
			for _, e := range result.Errors {
				addReportError(&report, fmt.Errorf("%s", e))
			}
			continue
		}
		report.FreedBytes += info.Size()
		report.DeletedFiles += int64(result.Recycled)
		report.DeletedEntries += int64(result.Recycled)
		if logger != nil {
			logger.LogClean("user.files", canonical, info.Size(), "recycled", "")
		}
		a.mu.Lock()
		delete(a.fileSession, canonical)
		a.mu.Unlock()
	}
	report.DurationMS = time.Since(start).Milliseconds()
	return report, nil
}

func (a *App) GetAdminStatus() bool {
	return winutil.IsAdmin()
}

func (a *App) RelaunchElevated() error {
	if err := winutil.RelaunchElevated(); err != nil {
		return err
	}
	runtime.Quit(a.ctx)
	return nil
}

func (a *App) ListDrives() ([]string, error) {
	return winutil.ListDrives()
}

func (a *App) OpenInExplorer(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	return exec.Command("explorer.exe", "/select,"+path).Start()
}

func (a *App) OpenLogFolder() error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}
	return exec.Command("explorer.exe", logDir).Start()
}
