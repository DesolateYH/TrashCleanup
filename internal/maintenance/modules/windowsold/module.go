// Package windowsold cleans the folders Windows leaves behind after a feature
// upgrade. It never deletes them directly: the only supported path is the
// official cleanmgr "Previous Installations" and temporary setup handlers.
package windowsold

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
	moduleID    = "system.windowsold"
	actionClean = "clean"
)

// fixedFolders are the only paths this module ever scans. Any other name,
// including look-alikes such as Windows.old.bak, is ignored.
var fixedFolders = []string{"Windows.old", "$Windows.~BT", "$Windows.~WS"}

// cleanupHandlers are the cleanmgr VolumeCaches handlers that remove previous
// installations and the temporary setup state left by an upgrade.
var cleanupHandlers = []maintenance.CleanmgrHandler{
	maintenance.HandlerPreviousInstallations,
	maintenance.HandlerTemporarySetupFiles,
	maintenance.HandlerSetupLogFiles,
}

// module implements maintenance.Module for Windows upgrade leftovers.
type module struct{}

// New returns the Windows.old maintenance module.
func New() maintenance.Module {
	return module{}
}

// Meta implements maintenance.Module.
func (module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupSystem,
		Name:          "以前的 Windows 安装",
		Description:   "清理系统盘中的 Windows.old、$Windows.~BT 和 $Windows.~WS 目录，通过 Windows 磁盘清理的“以前的 Windows 安装”与“临时安装文件”处理器完成。",
		Risk:          maintenance.RiskHigh,
		RequiresAdmin: true,
		DefaultScan:   false,
		Actions: []maintenance.ActionSpec{
			{Name: actionClean, Label: "清理以前的 Windows 安装"},
		},
		SupportsBackup: false,
		Notice:         "清理后无法回滚到升级前的 Windows 版本，旧系统文件也无法恢复。",
	}
}

// Scan reports one item per fixed folder that currently exists.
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
		return result, errors.New("以前的 Windows 安装: Env 不能为空")
	}
	root := systemRoot(env.Paths.SystemDrive)
	if root == "" {
		result.UnavailableReason = "无法定位系统盘"
		return result, nil
	}
	result.Available = true

	for _, name := range fixedFolders {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		path := filepath.Join(root, name)
		size, exists, err := folderSize(ctx, path)
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.Errors = append(result.Errors, fmt.Sprintf("扫描目录 %q 失败: %v", path, err))
			continue
		}
		if !exists {
			continue
		}
		item := maintenance.Item{
			ID:                itemID(path),
			Name:              name,
			Detail:            "Windows 升级遗留的旧安装或临时安装目录",
			Path:              path,
			Bytes:             size,
			Risk:              maintenance.RiskHigh,
			RequiresAdmin:     true,
			State:             "ready",
			SelectedByDefault: false,
		}
		result.Items = append(result.Items, item)
		result.Bytes += size
		result.ItemCount++
		emitProgress(progress, item.Name, result.ItemCount, result.Bytes)
	}
	return result, nil
}

// Execute runs the cleanmgr handlers and never falls back to deleting the
// folders itself. A failure leaves every directory untouched and is reported.
func (m module) Execute(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest, progress func(maintenance.Progress)) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID: moduleID,
		Action:   actionClean,
		Warnings: []string{},
		Skipped:  []maintenance.SkippedItem{},
		Errors:   []string{},
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	root, err := validateRequest(env, req)
	if err != nil {
		return report, err
	}
	if !env.IsAdmin {
		report.Errors = append(report.Errors, "需要管理员权限")
		return report, errors.New("以前的 Windows 安装: 需要管理员权限")
	}
	if env.Runner == nil {
		report.Errors = append(report.Errors, "命令执行器未配置")
		return report, errors.New("以前的 Windows 安装: 命令执行器未配置")
	}
	if env.VolumeCaches == nil {
		report.Errors = append(report.Errors, "VolumeCaches 存储未配置")
		return report, errors.New("以前的 Windows 安装: VolumeCaches 存储未配置")
	}

	known := make(map[string]string, len(fixedFolders))
	for _, name := range fixedFolders {
		path := filepath.Join(root, name)
		known[itemID(path)] = path
	}
	selected := selectPaths(req.ItemIDs, known, &report)
	if len(selected) == 0 {
		report.Errors = append(report.Errors, "未选择有效的以前 Windows 安装目录")
		return report, errors.New("以前的 Windows 安装: 请求不包含本次扫描的条目")
	}

	// Snapshot which selected folders exist at execution start. A folder may
	// already be gone because another module (for example upgradeleftovers)
	// cleaned the same path; that is a skip, not a failure.
	before := make([]scannedTarget, 0, len(selected))
	for _, path := range selected {
		size, exists, err := folderSize(ctx, path)
		if err != nil {
			report.Errors = append(report.Errors, err.Error())
			logResult(env, path, 0, "failed", err.Error())
			return report, err
		}
		if !exists {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: itemID(path), Reason: "already_gone"})
			logResult(env, path, 0, "skipped", "目录已不存在")
			continue
		}
		before = append(before, scannedTarget{path: path, size: size})
	}
	if len(before) == 0 {
		const warning = "所选以前的 Windows 安装目录已不存在（可能已被其他模块清理），无需再次清理。"
		report.Warnings = append(report.Warnings, warning)
		if progress != nil {
			progress(maintenance.Progress{
				CurrentItem: "以前的 Windows 安装",
				Message:     warning,
			})
		}
		return report, nil
	}

	// RunVolumeCleanup silently skips a handler whose VolumeCaches subkey is
	// absent, so cleanmgr would exit 0 without doing anything. Detect that
	// before touching the registry flags or running the command.
	missing, handlerErr := missingHandlers(env.VolumeCaches, cleanupHandlers)
	if handlerErr != nil {
		report.Errors = append(report.Errors, handlerErr.Error())
		return report, handlerErr
	}
	if len(missing) > 0 {
		failure := fmt.Errorf(
			"以前的 Windows 安装: 磁盘清理缺少处理器 %s，请打开 Windows 磁盘清理（cleanmgr）确认该处理器可用",
			strings.Join(missing, "、"),
		)
		report.Errors = append(report.Errors, failure.Error())
		return report, failure
	}

	if cleanupErr := maintenance.RunVolumeCleanup(ctx, env.Runner, env.VolumeCaches, maintenance.DefaultCleanmgrSageset, cleanupHandlers); cleanupErr != nil {
		failure := fmt.Errorf("清理以前的 Windows 安装失败: %w", cleanupErr)
		report.Errors = append(report.Errors, failure.Error())
		for _, target := range before {
			logResult(env, target.path, 0, "failed", failure.Error())
		}
		return report, failure
	}

	var freed int64
	var affected int64
	var remaining []string
	unverified := false
	for _, target := range before {
		after, exists, sizeErr := folderSize(ctx, target.path)
		if sizeErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("统计目录 %q 清理后大小失败: %v", target.path, sizeErr))
			unverified = true
			continue
		}
		delta := target.size - after
		if delta < 0 {
			delta = 0
		}
		freed += delta
		if exists {
			remaining = append(remaining, target.path)
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: itemID(target.path), Reason: "still_present"})
			logResult(env, target.path, delta, "skipped", "目录仍然存在")
			continue
		}
		affected++
		logResult(env, target.path, delta, "deleted", "")
	}

	report.FreedBytes = freed
	report.Affected = affected
	if len(remaining) > 0 || unverified {
		const hint = "cleanmgr 未删除所选目录，请打开 Windows 磁盘清理（cleanmgr）检查“以前的 Windows 安装”“临时安装文件”“安装日志文件”处理器后重试。"
		report.RestoreHint = hint
		var failure error
		if len(remaining) > 0 {
			failure = fmt.Errorf("以前的 Windows 安装: 清理后以下目录仍然存在：%s。%s", strings.Join(remaining, "；"), hint)
		} else {
			failure = fmt.Errorf("以前的 Windows 安装: 无法确认清理结果。%s", hint)
		}
		report.Errors = append(report.Errors, failure.Error())
		if progress != nil {
			progress(maintenance.Progress{
				ScannedItems: affected,
				ScannedBytes: freed,
				CurrentItem:  "以前的 Windows 安装",
				Message:      "Windows 磁盘清理未完成，请打开 Windows 磁盘清理检查",
			})
		}
		return report, failure
	}

	if freed == 0 {
		const warning = "所选以前的 Windows 安装目录已清理，但未释放可统计的空间（目录可能为空）。"
		report.Warnings = append(report.Warnings, warning)
		if progress != nil {
			progress(maintenance.Progress{
				ScannedItems: affected,
				ScannedBytes: freed,
				CurrentItem:  "以前的 Windows 安装",
				Message:      warning,
			})
		}
		return report, nil
	}

	if progress != nil {
		progress(maintenance.Progress{
			ScannedItems: report.Affected,
			ScannedBytes: freed,
			CurrentItem:  "以前的 Windows 安装",
			Message:      "已通过 Windows 磁盘清理清理以前的 Windows 安装",
		})
	}
	return report, nil
}

// Preview describes the cleanmgr action without running it.
func (m module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	root, err := validateRequest(env, req)
	if err != nil {
		return "", err
	}
	known := make(map[string]string, len(fixedFolders))
	order := make([]string, 0, len(fixedFolders))
	for _, name := range fixedFolders {
		path := filepath.Join(root, name)
		known[itemID(path)] = path
		order = append(order, path)
	}
	selected := make(map[string]bool, len(req.ItemIDs))
	matched := false
	for _, id := range req.ItemIDs {
		if path, ok := known[id]; ok {
			selected[path] = true
			matched = true
		}
	}
	if !matched {
		return "", errors.New("以前的 Windows 安装: 请求不包含本次扫描的条目")
	}

	lines := []string{
		"将打开 Windows 磁盘清理处理器清理以前的 Windows 安装/临时安装文件。",
		"处理器：Previous Installations、Temporary Setup Files、Setup Log Files",
		"处理器按类别清理，可能同时删除其他位置的相关升级残留文件。",
		"目标目录：",
	}
	for _, path := range order {
		if selected[path] {
			lines = append(lines, "- "+path)
		}
	}
	return strings.Join(lines, "\n"), nil
}

// scannedTarget is a selected folder and the size measured before cleanup.
type scannedTarget struct {
	path string
	size int64
}

// systemRoot normalizes the SystemDrive value. A bare drive letter ("C:") is
// relative on Windows, so it is turned into a rooted path ("C:\").
func systemRoot(systemDrive string) string {
	root := strings.TrimSpace(systemDrive)
	if root == "" {
		return ""
	}
	if len(root) == 2 && root[1] == ':' {
		return root + string(os.PathSeparator)
	}
	return root
}

func itemID(path string) string {
	return maintenance.StableID(moduleID, "folder", strings.ToLower(filepath.Clean(path)))
}

// validateRequest checks the module, action and system drive, returning the
// scan root.
func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if env == nil {
		return "", errors.New("以前的 Windows 安装: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return "", fmt.Errorf("以前的 Windows 安装: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionClean {
		return "", fmt.Errorf("以前的 Windows 安装: 不支持动作 %q", req.Action)
	}
	root := systemRoot(env.Paths.SystemDrive)
	if root == "" {
		return "", errors.New("以前的 Windows 安装: 无法定位系统盘")
	}
	return root, nil
}

// selectPaths maps requested item IDs to their fixed folders. Unknown IDs are
// recorded as skipped.
func selectPaths(ids []string, known map[string]string, report *maintenance.Report) []string {
	selected := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		path, ok := known[id]
		if !ok {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: "unknown_item"})
			continue
		}
		selected = append(selected, path)
	}
	return selected
}

// missingHandlers returns the required cleanmgr handlers whose VolumeCaches
// subkey is absent. Presence must be checked through Keys: Get only reports the
// StateFlags value for the store's bound sageset, which is normally absent
// before the first run even when the handler itself exists.
func missingHandlers(store maintenance.VolumeCacheStore, handlers []maintenance.CleanmgrHandler) ([]string, error) {
	keys, err := store.Keys()
	if err != nil {
		return nil, fmt.Errorf("枚举磁盘清理处理器失败: %w", err)
	}
	present := make(map[string]bool, len(keys))
	for _, key := range keys {
		present[key] = true
	}
	var missing []string
	for _, handler := range handlers {
		if !present[string(handler)] {
			missing = append(missing, string(handler))
		}
	}
	return missing, nil
}

// folderSize returns the total size of regular files under root, whether root
// exists, and any fatal error. Reparse points are never followed.
func folderSize(ctx context.Context, root string) (int64, bool, error) {
	info, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("读取目录 %q 失败: %w", root, err)
	}
	if !info.IsDir() {
		return 0, true, fmt.Errorf("路径 %q 不是目录", root)
	}
	reparse, err := safety.IsReparsePoint(root)
	if err != nil {
		return 0, true, fmt.Errorf("检查目录 %q 的重解析点属性失败: %w", root, err)
	}
	if reparse {
		return 0, true, fmt.Errorf("目录 %q 是重解析点，拒绝扫描", root)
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
		return total, true, fmt.Errorf("遍历目录 %q 失败: %w", root, walkErr)
	}
	return total, true, nil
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
