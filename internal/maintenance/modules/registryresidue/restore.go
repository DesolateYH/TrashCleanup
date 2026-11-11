package registryresidue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	winreg "golang.org/x/sys/windows/registry"

	"trashcleanup/internal/maintenance"
)

const reasonOutOfScope = "out_of_scope"

// typedValueSetter is implemented by registry adapters that can write a value
// with its exact original type.
type typedValueSetter interface {
	SetRegValue(hive maintenance.Hive, view uint32, path string, value maintenance.RegValue) error
}

// Restore implements maintenance.BackupRestorer. Every manifest item and every
// nested key record is re-validated against the module's allowed roots before
// anything is written; out-of-scope or malformed records are rejected.
func (m module) Restore(ctx context.Context, env *maintenance.Env, backup maintenance.Backup, manifest maintenance.Manifest) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID:    moduleID,
		Action:      "restore",
		BackupID:    backup.ID,
		Warnings:    []string{},
		Skipped:     []maintenance.SkippedItem{},
		Errors:      []string{},
		RestoreHint: "恢复会把备份中的注册表键或值写回原位置。",
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	if env == nil {
		return report, errors.New("注册表残留: Env 不能为空")
	}
	if env.Registry == nil {
		return report, errors.New("注册表残留: 注册表访问未配置")
	}
	if env.Backups == nil {
		return report, errors.New("注册表残留: 备份存储未配置")
	}
	if backup.ModuleID != moduleID || manifest.ModuleID != moduleID {
		return report, errors.New("注册表残留: 备份不属于注册表残留模块")
	}
	if backup.ID != manifest.ID {
		return report, fmt.Errorf("注册表残留: 备份 ID %q 与清单 ID %q 不一致", backup.ID, manifest.ID)
	}
	if len(manifest.Items) == 0 {
		return report, errors.New("注册表残留: 备份不包含条目")
	}

	var errs []error
	restorable := 0
	for _, item := range manifest.Items {
		if item.Kind != manifestKindKey && item.Kind != manifestKindValue {
			err := fmt.Errorf("不支持的备份条目类型 %q", item.Kind)
			report.Errors = append(report.Errors, err.Error())
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: manifestItemID(item), Reason: reasonInternalError})
			errs = append(errs, err)
			continue
		}
		restorable++
		if item.Hive == string(maintenance.HiveLocalMachine) && !env.IsAdmin {
			err := fmt.Errorf("条目 %q 需要管理员权限", manifestItemPath(item))
			report.Errors = append(report.Errors, err.Error())
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: manifestItemID(item), Reason: reasonRequiresAdmin})
			errs = append(errs, err)
			continue
		}
		if !allowedRestoreTarget(maintenance.Hive(item.Hive), item.View, item.Key) {
			err := fmt.Errorf("条目 %q 不在允许的 Uninstall / App Paths 范围内", manifestItemPath(item))
			report.Errors = append(report.Errors, err.Error())
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: manifestItemID(item), Reason: reasonOutOfScope})
			errs = append(errs, err)
			continue
		}
		if err := restoreManifestItem(ctx, env, backup, item); err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", manifestItemPath(item), err))
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: manifestItemID(item), Reason: reasonInternalError})
			errs = append(errs, err)
			continue
		}
		report.Affected++
		logResult(env, manifestItemPath(item), "restored", "")
	}
	if restorable == 0 {
		if len(errs) > 0 {
			return report, errors.Join(errs...)
		}
		return report, errors.New("注册表残留: 备份中没有可恢复的条目")
	}
	if report.Affected == 0 && len(errs) == 0 {
		return report, errors.New("注册表残留: 备份中没有可恢复的条目")
	}
	return report, errors.Join(errs...)
}

func restoreManifestItem(ctx context.Context, env *maintenance.Env, backup maintenance.Backup, item maintenance.ManifestItem) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if item.File == "" {
		return errors.New("缺少备份数据文件")
	}
	data, err := env.Backups.LoadFile(backup.ID, item.File)
	if err != nil {
		return fmt.Errorf("读取备份数据失败: %w", err)
	}
	if maintenance.HashBytes(data) != item.SHA256 {
		return errors.New("备份数据校验失败")
	}

	switch item.Kind {
	case manifestKindKey:
		var record keyBackup
		if err := json.Unmarshal(data, &record); err != nil {
			return fmt.Errorf("备份记录损坏: %w", err)
		}
		if !keyBackupMatches(record, item) {
			return errors.New("备份记录与清单不一致")
		}
		if err := validateKeyRecordTree(record, "", 0); err != nil {
			return err
		}
		return writeKeyRecord(ctx, env, record, 0)
	case manifestKindValue:
		var record valueBackup
		if err := json.Unmarshal(data, &record); err != nil {
			return fmt.Errorf("备份记录损坏: %w", err)
		}
		if !valueBackupMatches(record, item) {
			return errors.New("备份记录与清单不一致")
		}
		if err := validateValueRecord(record); err != nil {
			return err
		}
		return writeValueRecord(ctx, env, record)
	default:
		return fmt.Errorf("不支持的备份条目类型 %q", item.Kind)
	}
}

func keyBackupMatches(record keyBackup, item maintenance.ManifestItem) bool {
	return record.Kind == manifestKindKey &&
		strings.EqualFold(record.Hive, item.Hive) &&
		record.View == item.View &&
		strings.EqualFold(strings.Trim(record.Key, `\`), strings.Trim(item.Key, `\`))
}

func valueBackupMatches(record valueBackup, item maintenance.ManifestItem) bool {
	return record.Kind == manifestKindValue &&
		strings.EqualFold(record.Hive, item.Hive) &&
		record.View == item.View &&
		strings.EqualFold(strings.Trim(record.Key, `\`), strings.Trim(item.Key, `\`)) &&
		strings.EqualFold(record.Name, item.Value)
}

// validateKeyRecordTree checks the full recursive payload before the first
// registry write. Child keys must be exactly one segment below their parent,
// every key must remain under an allowed root, and every value type must be
// restorable.
func validateKeyRecordTree(record keyBackup, parentKey string, depth int) error {
	if depth > maxKeyDepth {
		return fmt.Errorf("注册表键层级超过 %d", maxKeyDepth)
	}
	if record.Kind != manifestKindKey {
		return fmt.Errorf("备份记录类型 %q 不是 registryKey", record.Kind)
	}
	hive := maintenance.Hive(record.Hive)
	if !allowedRestoreTarget(hive, record.View, record.Key) {
		return errors.New("目标不在允许的 Uninstall / App Paths 范围内")
	}
	if parentKey != "" {
		parentNorm := normalizeRegistryKey(parentKey)
		childNorm := normalizeRegistryKey(record.Key)
		prefix := parentNorm + `\`
		if !strings.HasPrefix(childNorm, prefix) {
			return errors.New("子键不是父键的后代")
		}
		segment := childNorm[len(prefix):]
		if segment == "" || strings.Contains(segment, `\`) {
			return errors.New("子键必须直接位于父键之下")
		}
	}
	for _, value := range record.Values {
		if !isWritableValueType(value.Type) {
			return fmt.Errorf("不支持的注册表值类型 %d", value.Type)
		}
	}
	for _, subkey := range record.SubKeys {
		if !strings.EqualFold(subkey.Hive, record.Hive) || subkey.View != record.View {
			return errors.New("子键的 hive/view 与父键不一致")
		}
		if err := validateKeyRecordTree(subkey, record.Key, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// writeKeyRecord writes a payload that has already passed
// validateKeyRecordTree.
func writeKeyRecord(ctx context.Context, env *maintenance.Env, record keyBackup, depth int) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if depth > maxKeyDepth {
		return fmt.Errorf("注册表键层级超过 %d", maxKeyDepth)
	}
	hive := maintenance.Hive(record.Hive)
	if err := env.Registry.CreateKey(hive, record.View, record.Key); err != nil {
		return fmt.Errorf("创建注册表键失败: %w", err)
	}
	for _, value := range record.Values {
		if err := setRegValue(env.Registry, hive, record.View, record.Key, value.regValue()); err != nil {
			return fmt.Errorf("写回注册表值失败: %w", err)
		}
	}
	for _, subkey := range record.SubKeys {
		if err := writeKeyRecord(ctx, env, subkey, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func validateValueRecord(record valueBackup) error {
	hive := maintenance.Hive(record.Hive)
	if !allowedRestoreTarget(hive, record.View, record.Key) {
		return errors.New("目标不在允许的 Uninstall / App Paths 范围内")
	}
	if !isWritableValueType(record.Type) {
		return fmt.Errorf("不支持的注册表值类型 %d", record.Type)
	}
	return nil
}

func writeValueRecord(ctx context.Context, env *maintenance.Env, record valueBackup) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	hive := maintenance.Hive(record.Hive)
	if err := setRegValue(env.Registry, hive, record.View, record.Key, record.regValue()); err != nil {
		return fmt.Errorf("写回注册表值失败: %w", err)
	}
	return nil
}

// setRegValue writes a value with its original type when the adapter supports
// the typed extension, falling back to the interface's string/binary methods.
func setRegValue(reg maintenance.RegistryAccess, hive maintenance.Hive, view uint32, key string, value maintenance.RegValue) error {
	if setter, ok := reg.(typedValueSetter); ok {
		return setter.SetRegValue(hive, view, key, value)
	}
	switch value.Type {
	case winreg.SZ, winreg.EXPAND_SZ:
		return reg.SetString(hive, view, key, value.Name, value.String)
	case winreg.BINARY:
		return reg.SetBinary(hive, view, key, value.Name, value.Binary)
	default:
		return fmt.Errorf("当前注册表实现不支持恢复类型 %d", value.Type)
	}
}

// allowedRestoreTarget accepts only keys strictly below one of the module's
// Uninstall or App Paths roots. The root itself is never a valid delete or
// restore target.
func allowedRestoreTarget(hive maintenance.Hive, view uint32, key string) bool {
	switch view {
	case 0, 32, 64:
	default:
		return false
	}
	normalized := normalizeRegistryKey(key)
	if normalized == "" || !validRegistryKeyPath(normalized) {
		return false
	}
	for _, root := range registryRoots() {
		if root.Hive != hive {
			continue
		}
		rootKey := normalizeRegistryKey(root.Key)
		if strings.HasPrefix(normalized, rootKey+`\`) {
			return true
		}
	}
	return false
}

func normalizeRegistryKey(key string) string {
	return strings.ToLower(strings.Trim(key, `\`))
}

// validRegistryKeyPath rejects empty segments, relative components, and control
// characters so a backup cannot smuggle in an ambiguous registry path.
func validRegistryKeyPath(path string) bool {
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, part := range strings.Split(path, `\`) {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func manifestItemPath(item maintenance.ManifestItem) string {
	switch item.Kind {
	case manifestKindKey:
		return keyDisplayPath(maintenance.Hive(item.Hive), item.Key)
	case manifestKindValue:
		return valueDisplayPath(maintenance.Hive(item.Hive), item.Key, item.Value)
	default:
		return item.File
	}
}

func manifestItemID(item maintenance.ManifestItem) string {
	return maintenance.StableID(
		moduleID,
		item.Kind,
		strings.ToLower(item.Hive),
		strconv.FormatUint(uint64(item.View), 10),
		strings.ToLower(strings.Trim(item.Key, `\`)),
		strings.ToLower(item.Value),
	)
}
