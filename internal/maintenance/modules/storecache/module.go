// Package storecache resets the Microsoft Store cache with the official
// wsreset.exe utility.
package storecache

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
	moduleID       = "system.storecache"
	actionClean    = "clean"
	commandTimeout = 10 * time.Minute
	storePackage   = "Microsoft.WindowsStore_8wekyb3d8bbwe"
)

// module implements maintenance.Module for the Microsoft Store cache.
type module struct{}

// New returns the Microsoft Store cache maintenance module.
func New() maintenance.Module {
	return module{}
}

// Meta implements maintenance.Module.
func (module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupSystem,
		Name:          "Microsoft Store 缓存",
		Description:   "使用系统自带的 wsreset.exe 重置 Microsoft Store 缓存，并重新启动商店。",
		Risk:          maintenance.RiskLow,
		RequiresAdmin: false,
		DefaultScan:   true,
		Actions: []maintenance.ActionSpec{
			{Name: actionClean, Label: "重置商店缓存"},
		},
		Notice: "Microsoft Store 将关闭并重新启动；未完成的下载可能需要重新开始。",
	}
}

// Scan reports whether the Microsoft Store package data directory exists.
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
		return result, errors.New("Microsoft Store 缓存: Env 不能为空")
	}
	path := storePath(env)
	if path == "" {
		result.UnavailableReason = "无法定位 LocalAppData 目录"
		return result, nil
	}

	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			result.UnavailableReason = "未检测到 Microsoft Store 应用数据目录"
			return result, nil
		}
		return result, fmt.Errorf("读取 Microsoft Store 数据目录 %q 失败: %w", path, err)
	}
	if !info.IsDir() {
		result.UnavailableReason = "Microsoft Store 数据路径不是目录"
		return result, nil
	}

	item := maintenance.Item{
		ID:                itemID(path),
		Name:              "Microsoft Store 缓存",
		Detail:            "Microsoft Store 应用数据目录；执行 wsreset.exe 重置商店缓存",
		Path:              path,
		Bytes:             0,
		Risk:              maintenance.RiskLow,
		RequiresAdmin:     false,
		State:             "ready",
		SelectedByDefault: true,
	}
	result.Available = true
	result.Items = append(result.Items, item)
	result.ItemCount = 1
	emitProgress(progress, item.Name, result.ItemCount, 0)
	return result, nil
}

// Execute runs wsreset.exe once for the scanned Store package.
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
		report.Errors = append(report.Errors, "未选择有效的 Microsoft Store 缓存目标")
		return report, errors.New("Microsoft Store 缓存: 请求不包含本次扫描的条目")
	}
	if err := revalidateTarget(path); err != nil {
		report.Errors = append(report.Errors, err.Error())
		logResult(env, path, 0, "failed", err.Error())
		return report, err
	}
	if env.Runner == nil {
		report.Errors = append(report.Errors, "命令执行器未配置")
		return report, errors.New("Microsoft Store 缓存: 命令执行器未配置")
	}

	cmd := maintenance.Command{Exe: "wsreset.exe", Timeout: commandTimeout}
	out, runErr := env.Runner.Run(ctx, cmd)
	if runErr != nil {
		failure := commandFailure("wsreset.exe", out, runErr)
		report.Errors = append(report.Errors, failure.Error())
		logResult(env, path, 0, "failed", failure.Error())
		return report, failure
	}

	report.Affected = 1
	logResult(env, path, 0, "deleted", "")
	if progress != nil {
		progress(maintenance.Progress{
			ScannedItems: 1,
			CurrentItem:  "Microsoft Store 缓存",
			Message:      "已重置 Microsoft Store 缓存",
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
		return "", errors.New("Microsoft Store 缓存: 请求不包含本次扫描的条目")
	}
	return fmt.Sprintf(
		"将运行系统自带工具重置 Microsoft Store 缓存：\nwsreset.exe\n目标目录：%s\nMicrosoft Store 会在重置后重新启动。",
		path,
	), nil
}

// storePath resolves the fixed Microsoft Store package data directory.
func storePath(env *maintenance.Env) string {
	if env == nil || strings.TrimSpace(env.Paths.LocalAppData) == "" {
		return ""
	}
	return filepath.Join(env.Paths.LocalAppData, "Packages", storePackage)
}

func itemID(path string) string {
	return maintenance.StableID(moduleID, "store", strings.ToLower(filepath.Clean(path)))
}

func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) (string, string, error) {
	if env == nil {
		return "", "", errors.New("Microsoft Store 缓存: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return "", "", fmt.Errorf("Microsoft Store 缓存: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionClean {
		return "", "", fmt.Errorf("Microsoft Store 缓存: 不支持动作 %q", req.Action)
	}
	path := storePath(env)
	if path == "" {
		return "", "", errors.New("Microsoft Store 缓存: 无法定位 LocalAppData 目录")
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

// revalidateTarget confirms the fixed Store package directory still exists and
// is a real directory before running wsreset.exe.
func revalidateTarget(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("Microsoft Store 数据目录 %q 已不存在", path)
		}
		return fmt.Errorf("读取 Microsoft Store 数据目录 %q 失败: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("Microsoft Store 数据路径 %q 不是目录", path)
	}
	return nil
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
