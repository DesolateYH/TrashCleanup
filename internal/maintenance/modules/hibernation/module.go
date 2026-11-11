// Package hibernation disables the Windows hibernation file (hiberfil.sys).
// It never deletes the file itself: the only supported path is the official
// powercfg command, which also disables fast startup and hybrid sleep.
package hibernation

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
)

const (
	moduleID    = "system.hibernation"
	actionClean = "clean"

	// hiberfilName is the only file this module ever scans.
	hiberfilName = "hiberfil.sys"

	// disableTimeout bounds powercfg; disabling hibernation is quick, so a
	// stuck command must not block the whole maintenance run.
	disableTimeout = time.Minute

	// restoreHint explains how to undo the action.
	restoreHint = "如需恢复休眠、快速启动和混合睡眠，请以管理员身份运行 powercfg /hibernate on。"
)

// module implements maintenance.Module for the Windows hibernation file.
type module struct{}

// New returns the hibernation file maintenance module.
func New() maintenance.Module {
	return module{}
}

// Meta implements maintenance.Module.
func (module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupSystem,
		Name:          "休眠文件",
		Description:   "关闭 Windows 休眠并删除系统盘根目录下的 hiberfil.sys，回收与内存大小相当的空间。关闭休眠会同时禁用快速启动和混合睡眠。",
		Risk:          maintenance.RiskMedium,
		RequiresAdmin: true,
		DefaultScan:   true,
		Actions: []maintenance.ActionSpec{
			{Name: actionClean, Label: "关闭休眠并删除休眠文件"},
		},
		SupportsBackup: false,
		Notice:         "关闭休眠会同时禁用快速启动和混合睡眠；之后可用 powercfg /hibernate on 重新启用。",
	}
}

// Scan reports the hibernation file when it exists. It never walks the disk:
// only SystemDrive\hiberfil.sys is inspected.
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
		return result, errors.New("休眠文件: Env 不能为空")
	}
	root := systemRoot(env.Paths.SystemDrive)
	if root == "" {
		result.UnavailableReason = "无法定位系统盘"
		return result, nil
	}
	result.Available = true
	if ctx.Err() != nil {
		return result, ctx.Err()
	}

	path := filepath.Join(root, hiberfilName)
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return result, nil
		}
		result.Errors = append(result.Errors, fmt.Sprintf("扫描文件 %q 失败: %v", path, err))
		return result, nil
	}
	if !info.Mode().IsRegular() {
		result.Errors = append(result.Errors, fmt.Sprintf("路径 %q 不是普通文件", path))
		return result, nil
	}

	item := maintenance.Item{
		ID:                itemID(path),
		Name:              hiberfilName,
		Detail:            "Windows 休眠文件，大小约等于物理内存；关闭休眠后系统会自动删除",
		Path:              path,
		Bytes:             info.Size(),
		Risk:              maintenance.RiskMedium,
		RequiresAdmin:     true,
		State:             "ready",
		SelectedByDefault: false,
	}
	result.Items = append(result.Items, item)
	result.Bytes = item.Bytes
	result.ItemCount = 1
	if progress != nil {
		progress(maintenance.Progress{
			ScannedItems: result.ItemCount,
			ScannedBytes: result.Bytes,
			CurrentItem:  item.Name,
			Message:      item.Name,
		})
	}
	return result, nil
}

// Execute runs powercfg /hibernate off and never deletes the file itself. A
// successful command is reported as one affected item; freed space is claimed
// only when hiberfil.sys is actually gone afterwards.
func (m module) Execute(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest, progress func(maintenance.Progress)) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID:    moduleID,
		Action:      actionClean,
		Warnings:    []string{},
		Skipped:     []maintenance.SkippedItem{},
		Errors:      []string{},
		RestoreHint: restoreHint,
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	path, err := validateRequest(env, req)
	if err != nil {
		return report, err
	}
	if !env.IsAdmin {
		report.Errors = append(report.Errors, "需要管理员权限")
		return report, errors.New("休眠文件: 需要管理员权限")
	}
	if env.Runner == nil {
		report.Errors = append(report.Errors, "命令执行器未配置")
		return report, errors.New("休眠文件: 命令执行器未配置")
	}

	id := itemID(path)
	selected := false
	seen := make(map[string]bool, len(req.ItemIDs))
	for _, requested := range req.ItemIDs {
		if seen[requested] {
			continue
		}
		seen[requested] = true
		if requested != id {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: requested, Reason: "unknown_item"})
			continue
		}
		selected = true
	}
	if !selected {
		report.Errors = append(report.Errors, "未选择有效的休眠文件条目")
		return report, errors.New("休眠文件: 请求不包含本次扫描的条目")
	}

	size, exists, err := fileSize(path)
	if err != nil {
		report.Errors = append(report.Errors, err.Error())
		logResult(env, path, 0, "failed", err.Error())
		return report, err
	}
	if !exists {
		const warning = "休眠文件已不存在（休眠可能已关闭），无需再次清理。"
		report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: "already_gone"})
		report.Warnings = append(report.Warnings, warning)
		logResult(env, path, 0, "skipped", "文件已不存在")
		emitProgress(progress, "休眠文件", warning)
		return report, nil
	}

	if runErr := runPowercfg(ctx, env); runErr != nil {
		failure := fmt.Errorf("关闭休眠失败: %w", runErr)
		report.Errors = append(report.Errors, failure.Error())
		logResult(env, path, 0, "failed", failure.Error())
		return report, failure
	}

	report.Affected = 1
	_, present, statErr := fileSize(path)
	switch {
	case statErr != nil:
		report.Warnings = append(report.Warnings, fmt.Sprintf("无法确认休眠文件是否已删除: %v", statErr))
		logResult(env, path, 0, "cleaned", "无法确认文件状态")
	case !present:
		report.FreedBytes = size
		logResult(env, path, size, "cleaned", "已关闭休眠并删除休眠文件")
	default:
		report.Warnings = append(report.Warnings, "已执行关闭休眠命令，但 hiberfil.sys 仍然存在，空间可能需要在重启后才会释放。")
		logResult(env, path, 0, "cleaned", "命令成功但文件仍然存在")
	}

	emitProgress(progress, "休眠文件", "已关闭 Windows 休眠")
	return report, nil
}

// Preview describes the hibernation action and its side effects without
// running it.
func (m module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	path, err := validateRequest(env, req)
	if err != nil {
		return "", err
	}
	id := itemID(path)
	selected := false
	for _, requested := range req.ItemIDs {
		if requested == id {
			selected = true
			break
		}
	}
	if !selected {
		return "", errors.New("休眠文件: 请求不包含本次扫描的条目")
	}

	lines := []string{
		"将执行 powercfg.exe /hibernate off 关闭 Windows 休眠并删除休眠文件。",
		"关闭休眠会同时禁用快速启动和混合睡眠。",
		"如需恢复休眠、快速启动和混合睡眠，请以管理员身份运行 powercfg /hibernate on。",
		"目标文件：",
		"- " + path,
	}
	return strings.Join(lines, "\n"), nil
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

// itemID derives the stable ID of the hibernation file item.
func itemID(path string) string {
	return maintenance.StableID(moduleID, "file", strings.ToLower(filepath.Clean(path)))
}

// validateRequest checks the module, the action and resolves the target path.
func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if env == nil {
		return "", errors.New("休眠文件: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return "", fmt.Errorf("休眠文件: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionClean {
		return "", fmt.Errorf("休眠文件: 不支持动作 %q", req.Action)
	}
	root := systemRoot(env.Paths.SystemDrive)
	if root == "" {
		return "", errors.New("休眠文件: 无法定位系统盘")
	}
	return filepath.Join(root, hiberfilName), nil
}

// runPowercfg executes powercfg.exe /hibernate off through the injected runner.
func runPowercfg(ctx context.Context, env *maintenance.Env) error {
	_, err := env.Runner.Run(ctx, maintenance.Command{
		Exe:     "powercfg.exe",
		Args:    []string{"/hibernate", "off"},
		Timeout: disableTimeout,
	})
	return err
}

// fileSize returns the size of path and whether it exists.
func fileSize(path string) (int64, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("读取文件 %q 失败: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return 0, false, fmt.Errorf("路径 %q 不是普通文件", path)
	}
	return info.Size(), true, nil
}

func logResult(env *maintenance.Env, path string, bytes int64, result, reason string) {
	if env != nil && env.Logger != nil {
		env.Logger.LogClean(moduleID, path, bytes, result, reason)
	}
}

func emitProgress(progress func(maintenance.Progress), name, message string) {
	if progress == nil {
		return
	}
	progress(maintenance.Progress{
		CurrentItem: name,
		Message:     message,
	})
}
