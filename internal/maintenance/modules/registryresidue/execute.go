package registryresidue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"trashcleanup/internal/maintenance"
)

// errItemGone reports that an item disappeared between scanning and execution.
var errItemGone = errors.New("注册表残留项已不存在")

// valueData is the JSON payload for one registry value inside a key backup.
type valueData struct {
	Name        string   `json:"name"`
	Type        uint32   `json:"type"`
	StringValue string   `json:"stringValue,omitempty"`
	MultiString []string `json:"multiString,omitempty"`
	DWORD       uint32   `json:"dword,omitempty"`
	QWORD       uint64   `json:"qword,omitempty"`
	Binary      []byte   `json:"binary,omitempty"`
}

// keyBackup is the recursive JSON payload for a deleted registry key.
type keyBackup struct {
	Kind    string      `json:"kind"`
	Hive    string      `json:"hive"`
	View    uint32      `json:"view"`
	Key     string      `json:"key"`
	Values  []valueData `json:"values,omitempty"`
	SubKeys []keyBackup `json:"subkeys,omitempty"`
}

// valueBackup is the JSON payload for a deleted registry value.
type valueBackup struct {
	Kind string `json:"kind"`
	Hive string `json:"hive"`
	View uint32 `json:"view"`
	Key  string `json:"key"`
	valueData
}

func (v valueData) regValue() maintenance.RegValue {
	return maintenance.RegValue{
		Name:        v.Name,
		Type:        v.Type,
		String:      v.StringValue,
		MultiString: append([]string{}, v.MultiString...),
		DWORD:       v.DWORD,
		QWORD:       v.QWORD,
		Binary:      append([]byte{}, v.Binary...),
	}
}

func valueDataFromRegValue(value maintenance.RegValue) valueData {
	return valueData{
		Name:        value.Name,
		Type:        value.Type,
		StringValue: value.String,
		MultiString: append([]string{}, value.MultiString...),
		DWORD:       value.DWORD,
		QWORD:       value.QWORD,
		Binary:      append([]byte{}, value.Binary...),
	}
}

// Execute backs up and deletes the selected residue items. Each item is backed
// up immediately before its own deletion; a failed backup skips only that item.
func (m module) Execute(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest, progress func(maintenance.Progress)) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID:    moduleID,
		Action:      req.Action,
		Warnings:    []string{},
		Skipped:     []maintenance.SkippedItem{},
		Errors:      []string{},
		RestoreHint: "删除前已写入 JSON 备份，可在“备份”页恢复。",
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	if env == nil {
		return report, errors.New("注册表残留: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return report, fmt.Errorf("注册表残留: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionClean {
		return report, fmt.Errorf("注册表残留: 不支持动作 %q", req.Action)
	}
	if len(req.Options) > 0 {
		return report, errors.New("注册表残留: 不支持任何选项")
	}
	if env.Registry == nil {
		return report, errors.New("注册表残留: 注册表访问未配置")
	}
	if env.Backups == nil {
		return report, errors.New("注册表残留: 备份存储未配置")
	}
	if ctx.Err() != nil {
		return report, ctx.Err()
	}

	entries, warnings, errs, scanErr := scanEntries(ctx, env)
	report.Warnings = append(report.Warnings, warnings...)
	report.Errors = append(report.Errors, errs...)
	if scanErr != nil {
		return report, scanErr
	}
	byID := make(map[string]scanEntry, len(entries))
	for _, entry := range entries {
		byID[entry.item.ID] = entry
	}

	seen := make(map[string]bool, len(req.ItemIDs))
	for _, id := range req.ItemIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if ctx.Err() != nil {
			report.Canceled = true
			break
		}
		entry, ok := byID[id]
		if !ok {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonUnknownItem})
			continue
		}
		if entry.requiresAdm && !env.IsAdmin {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonRequiresAdmin})
			continue
		}

		backup, backupErr := createItemBackup(ctx, env, entry)
		if backup.ID != "" {
			setReportBackup(&report, backup.ID)
		}
		if backupErr != nil {
			if errors.Is(backupErr, errItemGone) {
				report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonItemNotFound})
				continue
			}
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", entry.item.Path, backupErr))
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonBackupFailed})
			continue
		}

		var deleteErr error
		if entry.deleteValue {
			deleteErr = env.Registry.DeleteValue(entry.hive, entry.view, entry.key, entry.value)
		} else {
			deleteErr = env.Registry.DeleteKey(entry.hive, entry.view, entry.key)
		}
		if deleteErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("删除 %s 失败: %v", entry.item.Path, deleteErr))
			continue
		}

		report.Affected++
		logResult(env, entry.item.Path, "deleted", entry.reason)
		emitProgress(progress, entry.item.Name, report.Affected, "正在清理注册表残留")
	}
	return report, nil
}

// Preview describes exactly what will be deleted without changing anything.
func (m module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if env == nil {
		return "", errors.New("注册表残留: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return "", fmt.Errorf("注册表残留: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionClean {
		return "", fmt.Errorf("注册表残留: 不支持动作 %q", req.Action)
	}
	if len(req.Options) > 0 {
		return "", errors.New("注册表残留: 不支持任何选项")
	}
	if env.Registry == nil {
		return "", errors.New("注册表残留: 注册表访问未配置")
	}
	if env.Backups == nil {
		return "", errors.New("注册表残留: 备份存储未配置")
	}
	if len(req.ItemIDs) == 0 {
		return "未发现高置信度残留。", nil
	}

	entries, _, _, err := scanEntries(ctx, env)
	if err != nil {
		return "", err
	}
	byID := make(map[string]scanEntry, len(entries))
	for _, entry := range entries {
		byID[entry.item.ID] = entry
	}

	eligible := make([]scanEntry, 0, len(req.ItemIDs))
	seen := make(map[string]bool, len(req.ItemIDs))
	for _, id := range req.ItemIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		entry, ok := byID[id]
		if !ok {
			return "", fmt.Errorf("注册表残留: 条目 %q 不在本次扫描结果中", id)
		}
		if entry.requiresAdm && !env.IsAdmin {
			continue
		}
		eligible = append(eligible, entry)
	}
	if len(eligible) == 0 {
		return "未发现高置信度残留。", nil
	}

	lines := []string{fmt.Sprintf("将删除 %d 项注册表残留：", len(eligible))}
	for _, entry := range eligible {
		lines = append(lines, fmt.Sprintf("- %s（%s）：%s", entry.item.Name, entry.item.Path, entry.item.Detail))
	}
	lines = append(lines,
		"",
		"执行前会为每一项写入并校验 JSON 备份，备份成功后才删除；备份失败的条目会跳过且不会修改。",
		"备份可在“备份”页查看和恢复。",
	)
	return strings.Join(lines, "\n"), nil
}

// createItemBackup captures the current registry state immediately before
// deletion. Backup data is never derived from the scan result alone.
func createItemBackup(ctx context.Context, env *maintenance.Env, entry scanEntry) (maintenance.Backup, error) {
	if ctx.Err() != nil {
		return maintenance.Backup{}, ctx.Err()
	}
	if !allowedRestoreTarget(entry.hive, entry.view, entry.key) {
		return maintenance.Backup{}, errors.New("注册表残留: 目标不在允许的 Uninstall / App Paths 范围内")
	}
	if entry.deleteValue {
		return createValueBackup(env, entry)
	}
	return createKeyBackup(ctx, env, entry)
}

func createKeyBackup(ctx context.Context, env *maintenance.Env, entry scanEntry) (maintenance.Backup, error) {
	record, err := captureKey(ctx, env.Registry, entry.hive, entry.view, entry.key, 0)
	if err != nil {
		return maintenance.Backup{}, err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("序列化注册表备份失败: %w", err)
	}
	const fileName = "item-0001.json"
	backup, err := env.Backups.Create(
		moduleID,
		fmt.Sprintf("删除注册表残留 %s（%s）", entry.item.Name, entry.item.Path),
		map[string][]byte{fileName: data},
		[]maintenance.ManifestItem{{
			Kind: manifestKindKey,
			Hive: string(entry.hive),
			View: entry.view,
			Key:  entry.key,
			File: fileName,
		}},
	)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("写入注册表备份失败: %w", err)
	}
	return backup, nil
}

func createValueBackup(env *maintenance.Env, entry scanEntry) (maintenance.Backup, error) {
	values, err := env.Registry.Values(entry.hive, entry.view, entry.key)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("读取注册表值失败: %w", err)
	}
	value, ok := valueByName(values, entry.value)
	if !ok {
		return maintenance.Backup{}, errItemGone
	}
	if !isWritableValueType(value.Type) {
		return maintenance.Backup{}, fmt.Errorf("不支持的注册表值类型 %d", value.Type)
	}
	record := valueBackup{
		Kind:      manifestKindValue,
		Hive:      string(entry.hive),
		View:      entry.view,
		Key:       entry.key,
		valueData: valueDataFromRegValue(value),
	}
	data, err := json.Marshal(record)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("序列化注册表备份失败: %w", err)
	}
	const fileName = "item-0001.json"
	backup, err := env.Backups.Create(
		moduleID,
		fmt.Sprintf("删除注册表残留 %s（%s）", entry.item.Name, entry.item.Path),
		map[string][]byte{fileName: data},
		[]maintenance.ManifestItem{{
			Kind:  manifestKindValue,
			Hive:  string(entry.hive),
			View:  entry.view,
			Key:   entry.key,
			Value: entry.value,
			File:  fileName,
		}},
	)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("写入注册表备份失败: %w", err)
	}
	return backup, nil
}

// captureKey recursively snapshots a key, its values, and all descendants.
func captureKey(ctx context.Context, reg maintenance.RegistryAccess, hive maintenance.Hive, view uint32, key string, depth int) (keyBackup, error) {
	if ctx.Err() != nil {
		return keyBackup{}, ctx.Err()
	}
	if depth > maxKeyDepth {
		return keyBackup{}, fmt.Errorf("注册表键层级超过 %d", maxKeyDepth)
	}
	exists, err := registryKeyExists(reg, hive, view, key)
	if err != nil {
		return keyBackup{}, fmt.Errorf("检查注册表键失败: %w", err)
	}
	if !exists {
		return keyBackup{}, errItemGone
	}

	values, err := reg.Values(hive, view, key)
	if err != nil {
		return keyBackup{}, fmt.Errorf("读取注册表值失败: %w", err)
	}
	subkeys, err := reg.SubKeys(hive, view, key)
	if err != nil {
		return keyBackup{}, fmt.Errorf("读取注册表子键失败: %w", err)
	}

	record := keyBackup{
		Kind:    manifestKindKey,
		Hive:    string(hive),
		View:    view,
		Key:     key,
		Values:  make([]valueData, 0, len(values)),
		SubKeys: make([]keyBackup, 0, len(subkeys)),
	}
	for _, value := range values {
		if !isWritableValueType(value.Type) {
			return keyBackup{}, fmt.Errorf("不支持的注册表值类型 %d", value.Type)
		}
		record.Values = append(record.Values, valueDataFromRegValue(value))
	}
	for _, name := range subkeys {
		child, err := captureKey(ctx, reg, hive, view, key+`\`+name, depth+1)
		if err != nil {
			return keyBackup{}, err
		}
		record.SubKeys = append(record.SubKeys, child)
	}
	return record, nil
}

// registryKeyExists checks the key's parent instead of relying on empty
// enumeration results, which cannot distinguish a missing key from an empty one.
func registryKeyExists(reg maintenance.RegistryAccess, hive maintenance.Hive, view uint32, key string) (bool, error) {
	trimmed := strings.Trim(key, `\`)
	if trimmed == "" {
		return true, nil
	}
	parent, base := splitRegistryKey(trimmed)
	children, err := reg.SubKeys(hive, view, parent)
	if err != nil {
		return false, err
	}
	for _, child := range children {
		if strings.EqualFold(child, base) {
			return true, nil
		}
	}
	return false, nil
}

func splitRegistryKey(key string) (string, string) {
	if idx := strings.LastIndex(key, `\`); idx >= 0 {
		return key[:idx], key[idx+1:]
	}
	return "", key
}
