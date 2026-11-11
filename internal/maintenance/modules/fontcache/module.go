// Package fontcache clears the Windows font cache. It stops the FontCache
// service, removes the contents of the fixed cache directory, and starts the
// service again. A failure to stop the service aborts before anything is
// deleted.
package fontcache

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"trashcleanup/internal/maintenance"
	"trashcleanup/internal/safety"
)

const (
	moduleID       = "system.fontcache"
	actionClean    = "clean"
	serviceName    = "FontCache"
	serviceTimeout = time.Minute
)

// module implements maintenance.Module for the Windows font cache.
type module struct{}

// New returns the font cache maintenance module.
func New() maintenance.Module {
	return module{}
}

// Meta implements maintenance.Module.
func (module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupSystem,
		Name:          "字体缓存",
		Description:   "停止 FontCache 服务，删除系统字体缓存目录中的内容，然后重新启动服务。",
		Risk:          maintenance.RiskMedium,
		RequiresAdmin: true,
		DefaultScan:   true,
		Actions: []maintenance.ActionSpec{
			{Name: actionClean, Label: "重建字体缓存"},
		},
		Notice: "清理期间字体可能短暂显示异常；FontCache 服务会在清理后自动重新启动。",
	}
}

// Scan reports the size of the fixed font cache directory.
func (m module) Scan(ctx context.Context, env *maintenance.Env, opts maintenance.ScanOptions, progress func(maintenance.Progress)) (maintenance.ModuleResult, error) {
	result := maintenance.ModuleResult{
		ModuleID:  moduleID,
		Meta:      m.Meta(),
		Available: false,
		Items:     []maintenance.Item{},
		Warnings:  []string{},
		Errors:    []string{},
	}
	if env == nil {
		return result, errors.New("字体缓存: Env 不能为空")
	}
	path := fontCachePath(env)
	if path == "" {
		result.UnavailableReason = "无法定位 Windows 目录"
		return result, nil
	}

	size, exists, err := cacheSize(ctx, path)
	if err != nil {
		return result, err
	}
	if !exists {
		result.UnavailableReason = "未检测到系统字体缓存目录"
		return result, nil
	}

	item := maintenance.Item{
		ID:                itemID(path),
		Name:              "字体缓存",
		Detail:            "系统字体缓存目录（FontCache 服务）",
		Path:              path,
		Bytes:             size,
		Risk:              maintenance.RiskMedium,
		RequiresAdmin:     true,
		State:             "ready",
		SelectedByDefault: size > 0,
	}
	result.Available = true
	result.Items = append(result.Items, item)
	result.Bytes = size
	result.ItemCount = 1
	emitProgress(progress, item.Name, result.ItemCount, result.Bytes)
	return result, nil
}

// Execute stops the FontCache service, deletes the cache contents and starts
// the service again. The service is restarted even when deletion reports
// errors, so a partial cleanup cannot leave it stopped.
func (m module) Execute(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest, progress func(maintenance.Progress)) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID: moduleID,
		Action:   actionClean,
		Skipped:  []maintenance.SkippedItem{},
		Errors:   []string{},
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	path, expected, err := validateRequest(env, req)
	if err != nil {
		return report, err
	}
	matched, skipped := matchItems(req.ItemIDs, expected)
	report.Skipped = append(report.Skipped, skipped...)
	if !matched {
		report.Errors = append(report.Errors, "未选择有效的字体缓存目标")
		return report, errors.New("字体缓存: 请求不包含本次扫描的条目")
	}
	if !env.IsAdmin {
		report.Errors = append(report.Errors, "需要管理员权限")
		return report, errors.New("字体缓存: 需要管理员权限")
	}
	if env.Runner == nil {
		report.Errors = append(report.Errors, "命令执行器未配置")
		return report, errors.New("字体缓存: 命令执行器未配置")
	}
	if err := revalidateTarget(path); err != nil {
		report.Errors = append(report.Errors, err.Error())
		logResult(env, path, 0, "failed", err.Error())
		return report, err
	}

	stopOut, stopErr := env.Runner.Run(ctx, maintenance.Command{
		Exe:     "sc.exe",
		Args:    []string{"stop", serviceName},
		Timeout: serviceTimeout,
	})
	if stopErr != nil && !serviceAlreadyStopped(stopOut) {
		failure := commandFailure("sc.exe stop "+serviceName, stopOut, stopErr)
		report.Errors = append(report.Errors, failure.Error())
		logResult(env, path, 0, "failed", failure.Error())
		// Stop failures abort: deleting files while the service still holds
		// them can corrupt the cache and leave the service in an unknown state.
		return report, failure
	}

	freed, deleteErrs := removeContents(ctx, path)
	report.FreedBytes = freed

	// Restart the service even if the caller canceled or deletion failed.
	startCtx := context.WithoutCancel(ctx)
	startOut, startErr := env.Runner.Run(startCtx, maintenance.Command{
		Exe:     "sc.exe",
		Args:    []string{"start", serviceName},
		Timeout: serviceTimeout,
	})
	var failures []error
	for _, deleteErr := range deleteErrs {
		report.Errors = append(report.Errors, deleteErr.Error())
		failures = append(failures, deleteErr)
	}
	if startErr != nil {
		failure := commandFailure("sc.exe start "+serviceName, startOut, startErr)
		report.Errors = append(report.Errors, failure.Error())
		failures = append(failures, failure)
	}
	if len(failures) > 0 {
		combined := errors.Join(failures...)
		logResult(env, path, freed, "failed", combined.Error())
		return report, combined
	}

	report.Affected = 1
	logResult(env, path, freed, "deleted", "")
	if progress != nil {
		progress(maintenance.Progress{
			ScannedItems: 1,
			ScannedBytes: freed,
			CurrentItem:  "字体缓存",
			Message:      "已重建字体缓存",
		})
	}
	return report, nil
}

// Preview describes the service and deletion steps without running them.
func (m module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	path, expected, err := validateRequest(env, req)
	if err != nil {
		return "", err
	}
	matched, _ := matchItems(req.ItemIDs, expected)
	if !matched {
		return "", errors.New("字体缓存: 请求不包含本次扫描的条目")
	}
	return fmt.Sprintf(
		"将按以下顺序重建字体缓存：\n1. sc.exe stop FontCache\n2. 删除 %s 中的全部内容（不删除目录本身）\n3. sc.exe start FontCache",
		path,
	), nil
}

// fontCachePath resolves the fixed font cache directory.
func fontCachePath(env *maintenance.Env) string {
	if env == nil || strings.TrimSpace(env.Paths.WindowsDir) == "" {
		return ""
	}
	return filepath.Join(env.Paths.WindowsDir, "ServiceProfiles", "LocalService", "AppData", "Local", "FontCache")
}

func itemID(path string) string {
	return maintenance.StableID(moduleID, "cache", strings.ToLower(filepath.Clean(path)))
}

func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) (string, string, error) {
	if env == nil {
		return "", "", errors.New("字体缓存: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return "", "", fmt.Errorf("字体缓存: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionClean {
		return "", "", fmt.Errorf("字体缓存: 不支持动作 %q", req.Action)
	}
	path := fontCachePath(env)
	if path == "" {
		return "", "", errors.New("字体缓存: 无法定位 Windows 目录")
	}
	return path, itemID(path), nil
}

func matchItems(ids []string, expected string) (bool, []maintenance.SkippedItem) {
	matched := false
	skipped := []maintenance.SkippedItem{}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if id == expected {
			matched = true
			continue
		}
		skipped = append(skipped, maintenance.SkippedItem{ID: id, Reason: "unknown_item"})
	}
	return matched, skipped
}

// revalidateTarget confirms the fixed cache directory still exists, is a real
// directory and is not a reparse point.
func revalidateTarget(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("字体缓存目录 %q 已不存在", path)
		}
		return fmt.Errorf("读取字体缓存目录 %q 失败: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("字体缓存路径 %q 不是目录", path)
	}
	reparse, err := safety.HasReparseComponent(path)
	if err != nil {
		return fmt.Errorf("检查字体缓存目录 %q 的重解析点属性失败: %w", path, err)
	}
	if reparse {
		return fmt.Errorf("字体缓存目录 %q 或其上级目录是重解析点，拒绝清理", path)
	}
	return nil
}

// removeContents deletes every entry below root and returns the number of
// bytes removed. Reparse points are skipped rather than followed. Errors are
// returned individually so a partial cleanup can still be reported.
func removeContents(ctx context.Context, root string) (int64, []error) {
	var freed int64
	var failures []error

	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, []error{fmt.Errorf("读取字体缓存目录 %q 失败: %w", root, err)}
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			failures = append(failures, ctx.Err())
			break
		}
		path := filepath.Join(root, entry.Name())
		info, err := entry.Info()
		if err != nil {
			failures = append(failures, fmt.Errorf("读取字体缓存条目 %q 失败: %w", path, err))
			continue
		}
		reparse, err := safety.IsReparsePoint(path)
		if err != nil {
			failures = append(failures, fmt.Errorf("检查字体缓存条目 %q 的重解析点属性失败: %w", path, err))
			continue
		}
		if reparse {
			failures = append(failures, fmt.Errorf("跳过字体缓存中的重解析点 %q", path))
			continue
		}
		if info.IsDir() {
			subFreed, subFailures := removeContents(ctx, path)
			freed += subFreed
			failures = append(failures, subFailures...)
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failures = append(failures, fmt.Errorf("删除字体缓存目录 %q 失败: %w", path, err))
			}
			continue
		}
		size := info.Size()
		if err := os.Remove(path); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				failures = append(failures, fmt.Errorf("删除字体缓存文件 %q 失败: %w", path, err))
			}
			continue
		}
		freed += size
	}
	return freed, failures
}

// cacheSize returns the total size of regular files under root, whether root
// exists, and any fatal error. Reparse points are never followed.
func cacheSize(ctx context.Context, root string) (int64, bool, error) {
	info, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("读取字体缓存目录 %q 失败: %w", root, err)
	}
	if !info.IsDir() {
		return 0, true, fmt.Errorf("字体缓存路径 %q 不是目录", root)
	}
	reparse, err := safety.IsReparsePoint(root)
	if err != nil {
		return 0, true, fmt.Errorf("检查字体缓存目录 %q 的重解析点属性失败: %w", root, err)
	}
	if reparse {
		return 0, true, fmt.Errorf("字体缓存目录 %q 是重解析点，拒绝扫描", root)
	}

	var total int64
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		if path == root {
			return nil
		}
		if d.IsDir() {
			reparse, err := safety.IsReparsePoint(path)
			if err != nil || reparse {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	if walkErr != nil {
		if ctx.Err() != nil {
			return total, true, ctx.Err()
		}
		return total, true, fmt.Errorf("遍历字体缓存目录 %q 失败: %w", root, walkErr)
	}
	return total, true, nil
}

// serviceAlreadyStopped reports whether sc stop failed because the service was
// not running (Win32 ERROR_SERVICE_NOT_ACTIVE, 1062). FontCache is a
// demand-start service, so "not started" is a normal state, not a failure.
func serviceAlreadyStopped(out maintenance.CommandOutput) bool {
	if out.ExitCode == 1062 {
		return true
	}
	detail := strings.ToLower(out.Stdout + "\n" + out.Stderr)
	return strings.Contains(detail, "1062") ||
		strings.Contains(detail, "not been started") ||
		strings.Contains(detail, "not started")
}

func commandFailure(name string, out maintenance.CommandOutput, err error) error {
	detail := strings.TrimSpace(out.Stderr)
	if detail == "" {
		detail = strings.TrimSpace(out.Stdout)
	}
	if detail != "" {
		return fmt.Errorf("%s 失败: %w（输出：%s）", name, err, detail)
	}
	return fmt.Errorf("%s 失败: %w", name, err)
}

func logResult(env *maintenance.Env, path string, bytes int64, result, reason string) {
	if env != nil && env.Logger != nil {
		env.Logger.LogClean(moduleID, path, bytes, result, reason)
	}
}

func emitProgress(progress func(maintenance.Progress), name string, items, bytes int64) {
	if progress == nil {
		return
	}
	progress(maintenance.Progress{
		ScannedItems: items,
		ScannedBytes: bytes,
		CurrentItem:  name,
		Message:      name,
	})
}
