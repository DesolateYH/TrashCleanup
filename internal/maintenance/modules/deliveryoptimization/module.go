// Package deliveryoptimization cleans the Windows Delivery Optimization
// download cache through the official Delete-DeliveryOptimizationCache cmdlet.
package deliveryoptimization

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
	moduleID       = "system.deliveryoptimization"
	actionClean    = "clean"
	commandTimeout = 15 * time.Minute
)

// module implements maintenance.Module for the Delivery Optimization cache.
type module struct{}

// New returns the Delivery Optimization maintenance module.
func New() maintenance.Module {
	return module{}
}

// Meta implements maintenance.Module.
func (module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupSystem,
		Name:          "传递优化缓存",
		Description:   "清理 Windows 传递优化（Delivery Optimization）下载缓存，使用系统自带的 Delete-DeliveryOptimizationCache 命令。",
		Risk:          maintenance.RiskLow,
		RequiresAdmin: true,
		DefaultScan:   true,
		Actions: []maintenance.ActionSpec{
			{Name: actionClean, Label: "清理缓存"},
		},
		Notice: "将调用系统官方命令删除传递优化缓存；正在进行的下载可能需要重新开始。",
	}
}

// Scan reports the delivery optimization cache as a single item.
func (m module) Scan(ctx context.Context, env *maintenance.Env, opts maintenance.ScanOptions, progress func(maintenance.Progress)) (maintenance.ModuleResult, error) {
	result := maintenance.ModuleResult{
		ModuleID:  moduleID,
		Meta:      m.Meta(),
		Available: true,
		Items:     []maintenance.Item{},
		Warnings:  []string{},
		Errors:    []string{},
	}
	if env == nil {
		return result, errors.New("传递优化缓存: Env 不能为空")
	}
	path := cachePath(env)
	if path == "" {
		result.Available = false
		result.UnavailableReason = "无法定位 ProgramData 目录"
		return result, nil
	}

	size, exists, err := cacheSize(ctx, path)
	if err != nil {
		return result, err
	}
	detail := "Windows 传递优化下载缓存"
	if !exists {
		detail = "缓存目录不存在或为空"
	}
	item := maintenance.Item{
		ID:                itemID(path),
		Name:              "传递优化缓存",
		Detail:            detail,
		Path:              path,
		Bytes:             size,
		Risk:              maintenance.RiskLow,
		RequiresAdmin:     true,
		State:             "ready",
		SelectedByDefault: size > 0,
	}
	result.Items = append(result.Items, item)
	result.Bytes = size
	result.ItemCount = 1
	emitProgress(progress, item.Name, result.ItemCount, result.Bytes)
	return result, nil
}

// Execute runs the official Delivery Optimization cleanup cmdlet.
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
		report.Errors = append(report.Errors, "未选择有效的传递优化缓存目标")
		return report, errors.New("传递优化缓存: 请求不包含本次扫描的条目")
	}
	if !env.IsAdmin {
		report.Errors = append(report.Errors, "需要管理员权限")
		return report, errors.New("传递优化缓存: 需要管理员权限")
	}
	if env.Runner == nil {
		report.Errors = append(report.Errors, "命令执行器未配置")
		return report, errors.New("传递优化缓存: 命令执行器未配置")
	}

	before, _, _ := cacheSize(ctx, path)
	cmd := maintenance.Command{
		Exe: "powershell.exe",
		Args: []string{
			"-NoProfile",
			"-NonInteractive",
			"-Command",
			"Delete-DeliveryOptimizationCache -Force",
		},
		Timeout: commandTimeout,
	}
	out, runErr := env.Runner.Run(ctx, cmd)
	if runErr != nil {
		failure := commandFailure("Delete-DeliveryOptimizationCache", out, runErr)
		report.Errors = append(report.Errors, failure.Error())
		logResult(env, path, 0, "failed", failure.Error())
		return report, failure
	}

	after, _, _ := cacheSize(ctx, path)
	freed := before - after
	if freed < 0 {
		freed = 0
	}
	report.FreedBytes = freed
	report.Affected = 1
	logResult(env, path, freed, "deleted", "")
	if progress != nil {
		progress(maintenance.Progress{
			ScannedItems: 1,
			ScannedBytes: freed,
			CurrentItem:  "传递优化缓存",
			Message:      "已清理传递优化缓存",
		})
	}
	return report, nil
}

// Preview describes the command Execute would run without running it.
func (m module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	path, expected, err := validateRequest(env, req)
	if err != nil {
		return "", err
	}
	matched, _ := matchItems(req.ItemIDs, expected)
	if !matched {
		return "", errors.New("传递优化缓存: 请求不包含本次扫描的条目")
	}
	return fmt.Sprintf(
		"将执行系统官方命令清理传递优化缓存：\npowershell.exe -NoProfile -NonInteractive -Command \"Delete-DeliveryOptimizationCache -Force\"\n目标目录：%s",
		path,
	), nil
}

// cachePath resolves the fixed delivery optimization cache directory.
func cachePath(env *maintenance.Env) string {
	if env == nil || strings.TrimSpace(env.Paths.ProgramData) == "" {
		return ""
	}
	return filepath.Join(env.Paths.ProgramData, "Microsoft", "Windows", "DeliveryOptimization", "Cache")
}

func itemID(path string) string {
	return maintenance.StableID(moduleID, "cache", strings.ToLower(filepath.Clean(path)))
}

// validateRequest checks the module, action and fixed target, returning the
// cache path and the only item ID Execute accepts.
func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) (string, string, error) {
	if env == nil {
		return "", "", errors.New("传递优化缓存: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return "", "", fmt.Errorf("传递优化缓存: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionClean {
		return "", "", fmt.Errorf("传递优化缓存: 不支持动作 %q", req.Action)
	}
	path := cachePath(env)
	if path == "" {
		return "", "", errors.New("传递优化缓存: 无法定位 ProgramData 目录")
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

// cacheSize returns the total size of regular files under root, whether root
// exists, and any fatal error. Reparse points are never followed.
func cacheSize(ctx context.Context, root string) (int64, bool, error) {
	info, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("读取传递优化缓存目录 %q 失败: %w", root, err)
	}
	if !info.IsDir() {
		return 0, true, fmt.Errorf("传递优化缓存路径 %q 不是目录", root)
	}
	reparse, err := safety.IsReparsePoint(root)
	if err != nil {
		return 0, true, fmt.Errorf("检查传递优化缓存目录 %q 的重解析点属性失败: %w", root, err)
	}
	if reparse {
		return 0, true, fmt.Errorf("传递优化缓存目录 %q 是重解析点，拒绝扫描", root)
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
		return total, true, fmt.Errorf("遍历传递优化缓存目录 %q 失败: %w", root, walkErr)
	}
	return total, true, nil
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
