package startup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"trashcleanup/internal/maintenance"
)

// Restore implements maintenance.BackupRestorer. It restores startup values
// and shortcuts from a backup, but only after re-validating that every target
// still lives in an allowed Run/RunOnce key or Startup folder.
func (m module) Restore(ctx context.Context, env *maintenance.Env, backup maintenance.Backup, manifest maintenance.Manifest) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID:    moduleID,
		Action:      "restore",
		BackupID:    backup.ID,
		Warnings:    []string{},
		Skipped:     []maintenance.SkippedItem{},
		Errors:      []string{},
		RestoreHint: "恢复会写回启动项；如不再需要，请在启动项页禁用或永久删除。",
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	if env == nil {
		return report, errors.New("启动项: Env 不能为空")
	}
	if env.Registry == nil {
		return report, errors.New("启动项: 注册表访问未配置")
	}
	if env.Backups == nil {
		return report, errors.New("启动项: 备份存储未配置")
	}
	if backup.ModuleID != moduleID || manifest.ModuleID != moduleID {
		return report, errors.New("启动项: 备份不属于启动项模块")
	}
	if backup.ID != manifest.ID {
		return report, fmt.Errorf("启动项: 备份 ID %q 与清单 ID %q 不一致", backup.ID, manifest.ID)
	}
	if len(manifest.Items) == 0 {
		return report, errors.New("启动项: 备份不包含条目")
	}

	var errs []error
	restorable := 0
	for _, item := range manifest.Items {
		if !isOurKind(item.Kind) {
			continue
		}
		restorable++
		if manifestItemRequiresAdmin(env, item) && !env.IsAdmin {
			err := fmt.Errorf("条目 %q 需要管理员权限", manifestItemPath(item))
			report.Errors = append(report.Errors, err.Error())
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: manifestItemID(item), Reason: reasonRequiresAdmin})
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
		return report, errors.New("启动项: 备份中没有可恢复的条目")
	}
	if report.Affected == 0 && len(errs) == 0 {
		return report, errors.New("启动项: 备份中没有可恢复的条目")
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
	switch item.Kind {
	case kindValue:
		var record valueRecord
		if err := json.Unmarshal(data, &record); err != nil {
			return fmt.Errorf("备份记录损坏: %w", err)
		}
		if !valueRecordMatches(record, item) {
			return errors.New("备份记录与清单不一致")
		}
		return restoreValueRecord(ctx, env, record)
	case kindShortcut:
		var record shortcutRecord
		if err := json.Unmarshal(data, &record); err != nil {
			return fmt.Errorf("备份记录损坏: %w", err)
		}
		if !shortcutRecordMatches(record, item) {
			return errors.New("备份记录与清单不一致")
		}
		return restoreShortcutRecord(ctx, env, record)
	case kindTask:
		var record taskRecord
		if err := json.Unmarshal(data, &record); err != nil {
			return fmt.Errorf("备份记录损坏: %w", err)
		}
		if !taskRecordMatches(record, item) {
			return errors.New("备份记录与清单不一致")
		}
		return restoreTaskRecord(ctx, env, record)
	default:
		return fmt.Errorf("不支持的条目类型 %q", item.Kind)
	}
}

func restoreValueRecord(ctx context.Context, env *maintenance.Env, record valueRecord) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	hive := maintenance.Hive(record.Hive)
	if !allowedView(record.View) || !isAllowedRunKey(hive, record.Key) {
		return errors.New("目标不在允许的 Run/RunOnce 范围内")
	}
	if strings.TrimSpace(record.Name) == "" {
		return errors.New("备份记录缺少值名称")
	}
	if !isWritableValueType(record.Type) {
		return fmt.Errorf("备份记录包含不支持的注册表值类型 %d", record.Type)
	}
	approvedKey := record.ApprovedKey
	if approvedKey == "" {
		approvedKey = expectedApprovedKey(record.Key)
	}
	normalizedApproved, ok := normalizeApprovedKey(approvedKey)
	if !ok || !strings.EqualFold(strings.Trim(normalizedApproved, `\`), strings.Trim(expectedApprovedKey(record.Key), `\`)) {
		return errors.New("备份记录的 StartupApproved 键与目标不匹配")
	}

	value := record.regValue()
	if setter, ok := env.Registry.(typedValueSetter); ok {
		if err := setter.SetRegValue(hive, record.View, record.Key, value); err != nil {
			return fmt.Errorf("写回启动项值失败: %w", err)
		}
	} else if record.Type == regTypeString {
		if err := env.Registry.SetString(hive, record.View, record.Key, record.Name, record.StringValue); err != nil {
			return fmt.Errorf("写回启动项值失败: %w", err)
		}
	} else {
		return fmt.Errorf("当前注册表实现不支持恢复类型 %d", record.Type)
	}

	return restoreApproved(env.Registry, hive, record.View, normalizedApproved, record.Name, record.Approved, record.ApprovedPresent)
}

func restoreShortcutRecord(ctx context.Context, env *maintenance.Env, record shortcutRecord) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	source, ok := allowedStartupFolder(env, record.Folder)
	if !ok {
		return errors.New("目标不在允许的启动文件夹内")
	}
	fileName := record.FileName
	if fileName == "" || filepath.Base(fileName) != fileName || strings.ContainsAny(fileName, `/\`) {
		return errors.New("快捷方式文件名无效")
	}
	if !strings.EqualFold(filepath.Ext(fileName), ".lnk") {
		return errors.New("仅支持恢复 .lnk 快捷方式")
	}
	target := filepath.Join(source.Dir, fileName)
	if !strings.EqualFold(filepath.Dir(target), filepath.Clean(source.Dir)) {
		return errors.New("快捷方式目标越出启动文件夹")
	}
	if err := os.MkdirAll(source.Dir, 0o755); err != nil {
		return fmt.Errorf("创建启动文件夹失败: %w", err)
	}
	if err := os.WriteFile(target, record.Data, 0o644); err != nil {
		return fmt.Errorf("写回快捷方式失败: %w", err)
	}
	return restoreApproved(env.Registry, source.Hive, 0, approvedFolderKey, fileName, record.Approved, record.ApprovedPresent)
}

// restoreTaskRecord re-enables a task only when the backup says it was enabled
// before TrashCleanup disabled it. A task that was already disabled is a
// successful no-op: the original state is already in place.
func restoreTaskRecord(ctx context.Context, env *maintenance.Env, record taskRecord) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	taskPath, taskName, err := taskTarget(record.TaskPath, record.TaskName)
	if err != nil {
		return err
	}
	if !record.WasEnabled {
		return nil
	}
	return runScheduledTaskCommand(ctx, env, taskVerbEnable, taskPath, taskName)
}

func restoreApproved(reg maintenance.RegistryAccess, hive maintenance.Hive, view uint32, key, name string, approved []byte, present bool) error {
	if present {
		if err := reg.SetBinary(hive, view, key, name, approved); err != nil {
			return fmt.Errorf("恢复 StartupApproved 失败: %w", err)
		}
		return nil
	}
	if err := reg.DeleteValue(hive, view, key, name); err != nil && !isRegistryNotExist(err) {
		return fmt.Errorf("清除 StartupApproved 失败: %w", err)
	}
	return nil
}

func manifestItemRequiresAdmin(env *maintenance.Env, item maintenance.ManifestItem) bool {
	switch item.Kind {
	case kindValue:
		return requiresAdminForHive(maintenance.Hive(item.Hive))
	case kindShortcut:
		if source, ok := allowedStartupFolder(env, item.Key); ok {
			return source.RequiresAdmin
		}
	case kindTask:
		return true
	}
	return false
}

func manifestItemPath(item maintenance.ManifestItem) string {
	switch item.Kind {
	case kindValue:
		return fmt.Sprintf(`%s\%s\%s`, item.Hive, item.Key, item.Value)
	case kindShortcut:
		return filepath.Join(item.Key, item.Value)
	case kindTask:
		return taskDisplayPath(item.Key, item.Value)
	default:
		return item.File
	}
}
