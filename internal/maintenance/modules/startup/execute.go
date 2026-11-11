package startup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"trashcleanup/internal/maintenance"
)

// Execute disables, enables, or permanently deletes the selected startup
// items. Disable always writes and verifies a backup before touching the Run
// value or shortcut; a backup failure leaves the item untouched.
func (m module) Execute(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest, progress func(maintenance.Progress)) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID:    moduleID,
		Action:      req.Action,
		Warnings:    []string{},
		Skipped:     []maintenance.SkippedItem{},
		Errors:      []string{},
		RestoreHint: "禁用后可随时在启动项页点击“启用”恢复；备份会保留在“备份”页中。",
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	if env == nil {
		return report, errors.New("启动项: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return report, fmt.Errorf("启动项: 模块 ID %q 不匹配", req.ModuleID)
	}
	if err := validateAction(req.Action); err != nil {
		return report, err
	}
	if len(req.Options) > 0 {
		return report, errors.New("启动项: 不支持任何选项")
	}
	if ctx.Err() != nil {
		return report, ctx.Err()
	}
	if env.Registry == nil {
		return report, errors.New("启动项: 注册表访问未配置")
	}
	if env.Backups == nil {
		return report, errors.New("启动项: 备份存储未配置")
	}
	if req.Action == actionDelete {
		report.RestoreHint = "已永久删除的启动项及其备份无法恢复。"
	}

	// Execution resolves IDs against the full task list so an item scanned
	// with IncludeMicrosoftTasks stays actionable.
	entries, warnings, errs, scanErr := scanEntries(ctx, env, maintenance.ScanOptions{IncludeMicrosoftTasks: true})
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
		if entry.item.RequiresAdmin && !env.IsAdmin {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonRequiresAdmin})
			continue
		}

		switch req.Action {
		case actionDisable:
			if !entry.active {
				report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonNotActive})
				continue
			}
			backup, err := disableEntry(ctx, env, entry)
			if backup.ID != "" {
				setReportBackup(&report, backup.ID)
			}
			if err != nil {
				handleExecutionError(&report, ctx, entry, err)
				continue
			}
			report.Affected++
			logResult(env, entry.item.Path, "disabled", "")
			emitProgress(progress, entry.item.Name, report.Affected, 0)
		case actionEnable:
			if entry.active || entry.backupID == "" || !entry.restorable {
				report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonNotBackup})
				continue
			}
			backup, err := enableEntry(ctx, env, entry)
			if backup.ID != "" {
				setReportBackup(&report, backup.ID)
			}
			if err != nil {
				handleExecutionError(&report, ctx, entry, err)
				continue
			}
			report.Affected++
			logResult(env, entry.item.Path, "enabled", "")
			emitProgress(progress, entry.item.Name, report.Affected, 0)
		case actionDelete:
			if !entry.active && entry.backupID == "" {
				report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonItemNotFound})
				continue
			}
			backupID, mutated, err := deleteEntry(ctx, env, entry)
			if backupID != "" {
				setReportBackup(&report, backupID)
			}
			if err != nil {
				if mutated {
					// The active item was removed/disabled even though its
					// backup could not be removed; report it as affected and
					// surface the error.
					report.Affected++
				}
				handleExecutionError(&report, ctx, entry, err)
				continue
			}
			report.Affected++
			logResult(env, entry.item.Path, "deleted", "")
			emitProgress(progress, entry.item.Name, report.Affected, 0)
		}
	}
	return report, nil
}

func validateAction(action string) error {
	switch action {
	case actionDisable, actionEnable, actionDelete:
		return nil
	default:
		return fmt.Errorf("启动项: 不支持动作 %q", action)
	}
}

func hasTaskEntries(entries []scanEntry) bool {
	for _, entry := range entries {
		if entry.kind == kindTask {
			return true
		}
	}
	return false
}

func handleExecutionError(report *maintenance.Report, ctx context.Context, entry scanEntry, err error) {
	if errors.Is(err, errItemGone) {
		report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: entry.item.ID, Reason: reasonItemNotFound})
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		report.Canceled = true
	}
	report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", entry.item.Name, err))
}

// Preview describes the requested action without running it.
func (m module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if env == nil {
		return "", errors.New("启动项: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return "", fmt.Errorf("启动项: 模块 ID %q 不匹配", req.ModuleID)
	}
	if err := validateAction(req.Action); err != nil {
		return "", err
	}
	if len(req.Options) > 0 {
		return "", errors.New("启动项: 不支持任何选项")
	}
	if env.Registry == nil {
		return "", errors.New("启动项: 注册表访问未配置")
	}
	if env.Backups == nil {
		return "", errors.New("启动项: 备份存储未配置")
	}

	entries, _, _, err := scanEntries(ctx, env, maintenance.ScanOptions{IncludeMicrosoftTasks: true})
	if err != nil {
		return "", err
	}
	byID := make(map[string]scanEntry, len(entries))
	for _, entry := range entries {
		byID[entry.item.ID] = entry
	}

	requested := make([]scanEntry, 0, len(req.ItemIDs))
	seen := make(map[string]bool, len(req.ItemIDs))
	for _, id := range req.ItemIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		entry, ok := byID[id]
		if !ok {
			return "", fmt.Errorf("启动项: 条目 %q 不在本次扫描结果中", id)
		}
		requested = append(requested, entry)
	}

	eligible := make([]scanEntry, 0, len(requested))
	backupDirs := make([]string, 0, len(requested))
	seenDirs := map[string]bool{}
	for _, entry := range requested {
		if entry.item.RequiresAdmin && !env.IsAdmin {
			continue
		}
		// Execute refuses unknown-state active tasks for disable/delete; do not
		// advertise those actions in the preview.
		if entry.kind == kindTask && entry.active && entry.item.State == stateUnknown {
			continue
		}
		switch req.Action {
		case actionDisable:
			if !entry.active {
				continue
			}
		case actionEnable:
			if entry.active || entry.backupID == "" || !entry.restorable {
				continue
			}
		case actionDelete:
			if !entry.active && entry.backupID == "" {
				continue
			}
		}
		eligible = append(eligible, entry)
		if entry.backupDir != "" && !seenDirs[entry.backupDir] {
			seenDirs[entry.backupDir] = true
			backupDirs = append(backupDirs, entry.backupDir)
		}
	}
	if len(eligible) == 0 {
		return "", fmt.Errorf("启动项: 没有可执行“%s”的条目", req.Action)
	}

	lines := []string{}
	switch req.Action {
	case actionDisable:
		lines = append(lines, fmt.Sprintf("将禁用 %d 个启动项：", len(eligible)))
	case actionEnable:
		lines = append(lines, fmt.Sprintf("将启用 %d 个由 TrashCleanup 禁用的启动项：", len(eligible)))
	case actionDelete:
		lines = append(lines, fmt.Sprintf("将永久删除 %d 个启动项及其备份：", len(eligible)))
	}
	for _, entry := range eligible {
		lines = append(lines, fmt.Sprintf("- %s（%s）", entry.item.Name, entry.item.Path))
	}
	lines = append(lines, "")

	switch req.Action {
	case actionDisable:
		lines = append(lines,
			"执行前会先写入并校验备份，备份成功后才删除 Run 值、移走快捷方式或禁用计划任务；备份失败时不会修改启动项。",
			"备份位置：TrashCleanup 备份目录（可在“备份”页查看）；需要恢复时可在启动项页点击“启用”。",
		)
		if hasTaskEntries(eligible) {
			lines = append(lines, "计划任务会先记录原始状态，再通过 Disable-ScheduledTask 禁用。")
		}
	case actionEnable:
		lines = append(lines,
			"将从启动项备份恢复原来的 Run 值、快捷方式或计划任务状态，并写回原始的 StartupApproved 状态。",
		)
		if len(backupDirs) > 0 {
			lines = append(lines, "备份位置："+strings.Join(backupDirs, "；"))
		}
		if hasTaskEntries(eligible) {
			lines = append(lines, "计划任务通过 Enable-ScheduledTask 恢复；备份记录原本为禁用状态时不执行任何命令。")
		}
		lines = append(lines, "恢复后条目仍在启动项列表中，状态变为已启用。")
	case actionDelete:
		lines = append(lines,
			"此操作不可恢复：删除后不会保留可用于恢复的备份。",
		)
		if len(backupDirs) > 0 {
			lines = append(lines, "将删除的备份："+strings.Join(backupDirs, "；"))
		}
		for _, entry := range eligible {
			if entry.active {
				lines = append(lines, "活动启动项会先写入备份，再立即删除该备份。")
				break
			}
		}
		if hasTaskEntries(eligible) {
			lines = append(lines, "计划任务会先写入备份，再通过 Unregister-ScheduledTask 注销任务；注销成功后才会删除该备份。")
		}
	}
	return strings.Join(lines, "\n"), nil
}

func disableEntry(ctx context.Context, env *maintenance.Env, entry scanEntry) (maintenance.Backup, error) {
	if ctx.Err() != nil {
		return maintenance.Backup{}, ctx.Err()
	}
	switch entry.kind {
	case kindValue:
		return disableValue(env, entry)
	case kindShortcut:
		return disableShortcut(env, entry)
	case kindTask:
		return disableTask(ctx, env, entry)
	default:
		return maintenance.Backup{}, fmt.Errorf("启动项: 未知条目类型 %q", entry.kind)
	}
}

func disableValue(env *maintenance.Env, entry scanEntry) (maintenance.Backup, error) {
	if !allowedView(entry.view) || !isAllowedRunKey(entry.hive, entry.key) {
		return maintenance.Backup{}, errors.New("启动项: 目标不在允许的 Run/RunOnce 范围内")
	}
	value, found, err := currentValue(env.Registry, entry.hive, entry.view, entry.key, entry.name)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("读取启动项值失败: %w", err)
	}
	if !found {
		return maintenance.Backup{}, errItemGone
	}
	if !isWritableValueType(value.Type) {
		return maintenance.Backup{}, fmt.Errorf("启动项: 不支持备份并恢复的注册表值类型 %d", value.Type)
	}
	approvedKey := entry.approvedKey
	if approvedKey == "" {
		approvedKey = expectedApprovedKey(entry.key)
	}
	normalizedApproved, ok := normalizeApprovedKey(approvedKey)
	if !ok || !strings.EqualFold(strings.Trim(normalizedApproved, `\`), strings.Trim(expectedApprovedKey(entry.key), `\`)) {
		return maintenance.Backup{}, errors.New("启动项: StartupApproved 键与目标不匹配")
	}
	approved, approvedPresent, err := readApprovedStrict(env.Registry, entry.hive, entry.view, normalizedApproved, entry.name)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("读取 StartupApproved 失败: %w", err)
	}
	record := valueRecord{
		Kind:            kindValue,
		Hive:            string(entry.hive),
		View:            entry.view,
		Key:             entry.key,
		Name:            entry.name,
		Type:            value.Type,
		StringValue:     value.String,
		MultiString:     append([]string{}, value.MultiString...),
		DWORD:           value.DWORD,
		QWORD:           value.QWORD,
		Binary:          append([]byte{}, value.Binary...),
		ApprovedKey:     normalizedApproved,
		Approved:        approved,
		ApprovedPresent: approvedPresent,
	}
	data, err := json.Marshal(record)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("序列化启动项备份失败: %w", err)
	}
	const fileName = "value-0001.json"
	backup, err := env.Backups.Create(moduleID, "禁用启动项 "+entry.name, map[string][]byte{fileName: data},
		[]maintenance.ManifestItem{{
			Kind:  kindValue,
			Hive:  string(entry.hive),
			View:  entry.view,
			Key:   entry.key,
			Value: entry.name,
			File:  fileName,
		}})
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("写入启动项备份失败: %w", err)
	}
	if err := env.Registry.DeleteValue(entry.hive, entry.view, entry.key, entry.name); err != nil {
		return backup, fmt.Errorf("删除启动项值失败: %w", err)
	}
	return backup, nil
}

func disableShortcut(env *maintenance.Env, entry scanEntry) (maintenance.Backup, error) {
	source, ok := folderSourceForPath(env, entry.filePath)
	if !ok {
		return maintenance.Backup{}, errors.New("启动项: 快捷方式不在允许的启动文件夹内")
	}
	fileName := filepath.Base(entry.filePath)
	if !strings.EqualFold(filepath.Ext(fileName), ".lnk") {
		return maintenance.Backup{}, errors.New("启动项: 仅支持备份 .lnk 快捷方式")
	}
	data, err := os.ReadFile(entry.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return maintenance.Backup{}, errItemGone
		}
		return maintenance.Backup{}, fmt.Errorf("读取快捷方式失败: %w", err)
	}
	approved, approvedPresent, err := readApprovedStrict(env.Registry, source.Hive, 0, approvedFolderKey, fileName)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("读取快捷方式 StartupApproved 失败: %w", err)
	}
	record := shortcutRecord{
		Kind:            kindShortcut,
		Folder:          source.Dir,
		FileName:        fileName,
		Data:            data,
		Approved:        approved,
		ApprovedPresent: approvedPresent,
	}
	payload, err := json.Marshal(record)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("序列化快捷方式备份失败: %w", err)
	}
	const fileNameInBackup = "shortcut-0001.json"
	backup, err := env.Backups.Create(moduleID, "禁用启动项 "+fileName, map[string][]byte{fileNameInBackup: payload},
		[]maintenance.ManifestItem{{
			Kind:  kindShortcut,
			Hive:  string(source.Hive),
			View:  0,
			Key:   source.Dir,
			Value: fileName,
			File:  fileNameInBackup,
		}})
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("写入快捷方式备份失败: %w", err)
	}
	if err := os.Remove(entry.filePath); err != nil {
		return backup, fmt.Errorf("删除快捷方式失败: %w", err)
	}
	return backup, nil
}

const (
	taskVerbDisable    = "Disable-ScheduledTask"
	taskVerbEnable     = "Enable-ScheduledTask"
	taskVerbUnregister = "Unregister-ScheduledTask"
)

// createTaskBackup records the task's original enabled state and identity
// before a mutation. Backups are always written before Disable/Unregister.
func createTaskBackup(env *maintenance.Env, entry scanEntry, description string) (maintenance.Backup, string, string, error) {
	taskPath, taskName, err := taskTarget(entry.key, entry.name)
	if err != nil {
		return maintenance.Backup{}, "", "", err
	}
	record := taskRecord{
		Kind:       kindTask,
		TaskPath:   taskPath,
		TaskName:   taskName,
		WasEnabled: entry.item.State == stateEnabled,
	}
	data, err := json.Marshal(record)
	if err != nil {
		return maintenance.Backup{}, "", "", fmt.Errorf("序列化计划任务备份失败: %w", err)
	}
	const fileName = "task-0001.json"
	backup, err := env.Backups.Create(moduleID, description+taskName, map[string][]byte{fileName: data},
		[]maintenance.ManifestItem{{
			Kind:  kindTask,
			Key:   taskPath,
			Value: taskName,
			File:  fileName,
		}})
	if err != nil {
		return maintenance.Backup{}, "", "", fmt.Errorf("写入计划任务备份失败: %w", err)
	}
	return backup, taskPath, taskName, nil
}

// disableTask records the task's original enabled state before disabling it.
// Scheduled tasks are not removed by disable, so the backup is what makes a
// later enable/restore possible.
func disableTask(ctx context.Context, env *maintenance.Env, entry scanEntry) (maintenance.Backup, error) {
	if ctx.Err() != nil {
		return maintenance.Backup{}, ctx.Err()
	}
	if entry.item.State == stateUnknown {
		return maintenance.Backup{}, errors.New("启动项: 计划任务状态未知，无法安全禁用")
	}
	backup, taskPath, taskName, err := createTaskBackup(env, entry, "禁用计划任务 ")
	if err != nil {
		return maintenance.Backup{}, err
	}
	if err := runScheduledTaskCommand(ctx, env, taskVerbDisable, taskPath, taskName); err != nil {
		return backup, err
	}
	return backup, nil
}

// deleteTaskEntry backs up an active task and then unregisters it from Windows.
// The backup is removed only after unregistration succeeds; a failed
// unregistration leaves the backup (and task) recoverable.
func deleteTaskEntry(ctx context.Context, env *maintenance.Env, entry scanEntry) (string, bool, error) {
	if entry.active {
		if entry.item.State == stateUnknown {
			return "", false, errors.New("启动项: 计划任务状态未知，无法安全删除")
		}
		backup, taskPath, taskName, err := createTaskBackup(env, entry, "删除计划任务 ")
		if err != nil {
			return backup.ID, false, err
		}
		if err := runScheduledTaskCommand(ctx, env, taskVerbUnregister, taskPath, taskName); err != nil {
			return backup.ID, false, err
		}
		if err := removeBackupsForItem(env, entry.item.ID, backup); err != nil {
			return backup.ID, true, err
		}
		return backup.ID, true, nil
	}

	if entry.backupID == "" {
		return "", false, errItemGone
	}
	taskPath, taskName, err := taskTarget(entry.key, entry.name)
	if err != nil {
		return entry.backupID, false, err
	}
	if err := runScheduledTaskCommand(ctx, env, taskVerbUnregister, taskPath, taskName); err != nil {
		return entry.backupID, false, err
	}
	fallback := maintenance.Backup{ID: entry.backupID, Dir: entry.backupDir, ModuleID: moduleID}
	if err := removeBackupsForItem(env, entry.item.ID, fallback); err != nil {
		return entry.backupID, true, err
	}
	return entry.backupID, true, nil
}

// taskTarget normalizes and validates a task path/name before it is written to
// a backup or used in a command.
func taskTarget(taskPath, taskName string) (string, string, error) {
	path := normalizeTaskPath(taskPath)
	if err := validateTaskTarget(path, taskName); err != nil {
		return "", "", err
	}
	return path, taskName, nil
}

// validateTaskTarget rejects empty or malformed task identities. Single quotes
// are legal in both parts and are escaped by psQuote; control characters and
// path separators in a task name are never valid and are rejected outright.
func validateTaskTarget(taskPath, taskName string) error {
	if taskPath == "" || !strings.HasPrefix(taskPath, `\`) {
		return errors.New("计划任务路径必须以反斜杠开头")
	}
	if hasControlChars(taskPath) {
		return errors.New("计划任务路径包含控制字符")
	}
	if taskName == "" {
		return errors.New("计划任务名称不能为空")
	}
	if strings.ContainsAny(taskName, `\/`) {
		return errors.New("计划任务名称不能包含路径分隔符")
	}
	if hasControlChars(taskName) {
		return errors.New("计划任务名称包含控制字符")
	}
	return nil
}

func hasControlChars(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// psQuote renders value as a PowerShell single-quoted literal, doubling any
// embedded single quote. The resulting script is passed as one argument to
// powershell.exe -Command through Env.Runner; no cmd.exe shell is involved.
func psQuote(value string) (string, error) {
	if hasControlChars(value) {
		return "", errors.New("计划任务参数包含控制字符")
	}
	return "'" + strings.ReplaceAll(value, "'", "''") + "'", nil
}

func runScheduledTaskCommand(ctx context.Context, env *maintenance.Env, verb, taskPath, taskName string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if env.Runner == nil {
		return errors.New("启动项: 命令执行器未配置")
	}
	quotedPath, err := psQuote(taskPath)
	if err != nil {
		return err
	}
	quotedName, err := psQuote(taskName)
	if err != nil {
		return err
	}
	suffix := " -ErrorAction Stop"
	if verb == taskVerbUnregister {
		suffix = " -Confirm:$false" + suffix
	}
	script := fmt.Sprintf("%s -TaskPath %s -TaskName %s%s", verb, quotedPath, quotedName, suffix)
	out, err := env.Runner.Run(ctx, maintenance.Command{
		Exe:     "powershell.exe",
		Args:    []string{"-NoProfile", "-NonInteractive", "-Command", script},
		Timeout: taskCommandTimeout,
	})
	if err != nil {
		return fmt.Errorf("启动项: %s 计划任务失败: %s", verb, commandOutputDetail(out, err))
	}
	if stderr := strings.TrimSpace(out.Stderr); stderr != "" {
		return fmt.Errorf("启动项: %s 计划任务失败: %s", verb, stderr)
	}
	return nil
}

func currentValue(reg maintenance.RegistryAccess, hive maintenance.Hive, view uint32, key, name string) (maintenance.RegValue, bool, error) {
	values, err := reg.Values(hive, view, key)
	if err != nil {
		return maintenance.RegValue{}, false, err
	}
	for _, value := range values {
		if strings.EqualFold(value.Name, name) {
			return value, true, nil
		}
	}
	return maintenance.RegValue{}, false, nil
}

func readApprovedStrict(reg maintenance.RegistryAccess, hive maintenance.Hive, view uint32, key, name string) ([]byte, bool, error) {
	data, err := reg.GetBinary(hive, view, key, name)
	if err != nil {
		if isRegistryNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return append([]byte{}, data...), true, nil
}

func enableEntry(ctx context.Context, env *maintenance.Env, entry scanEntry) (maintenance.Backup, error) {
	if entry.backupID == "" || !entry.restorable {
		return maintenance.Backup{}, errors.New("启动项: 该条目没有可恢复的备份")
	}
	backup, manifest, err := env.Backups.Load(entry.backupID)
	if err != nil {
		return maintenance.Backup{}, fmt.Errorf("读取启动项备份失败: %w", err)
	}
	if backup.ModuleID != moduleID || manifest.ModuleID != moduleID {
		return backup, errors.New("启动项: 备份不属于启动项模块")
	}
	item, ok := findManifestItem(manifest, entry.kind, entry.backupItemFile, entry.item.ID)
	if !ok {
		return backup, errors.New("启动项: 备份中未找到对应条目")
	}
	if err := restoreManifestItem(ctx, env, backup, item); err != nil {
		return backup, err
	}
	return backup, nil
}

func findManifestItem(manifest maintenance.Manifest, kind, file, id string) (maintenance.ManifestItem, bool) {
	for _, item := range manifest.Items {
		if item.Kind != kind {
			continue
		}
		if file != "" && item.File != file {
			continue
		}
		if id != "" && manifestItemID(item) != id {
			continue
		}
		return item, true
	}
	return maintenance.ManifestItem{}, false
}

func deleteEntry(ctx context.Context, env *maintenance.Env, entry scanEntry) (string, bool, error) {
	if entry.kind == kindTask {
		return deleteTaskEntry(ctx, env, entry)
	}
	fallback := maintenance.Backup{ID: entry.backupID, Dir: entry.backupDir, ModuleID: moduleID}
	if entry.active {
		backup, err := disableEntry(ctx, env, entry)
		if err != nil {
			return backup.ID, false, err
		}
		fallback = backup
		if err := removeBackupsForItem(env, entry.item.ID, fallback); err != nil {
			return fallback.ID, true, err
		}
		return fallback.ID, true, nil
	}
	if entry.backupID == "" {
		return "", false, errItemGone
	}
	if err := removeBackupsForItem(env, entry.item.ID, fallback); err != nil {
		return fallback.ID, false, err
	}
	return fallback.ID, true, nil
}

func removeBackupsForItem(env *maintenance.Env, itemID string, fallback maintenance.Backup) error {
	if env.Backups == nil {
		return errors.New("启动项: 备份存储未配置")
	}
	toRemove := map[string]maintenance.Backup{}
	if fallback.ID != "" {
		toRemove[fallback.ID] = fallback
	}
	backups, err := env.Backups.List()
	if err != nil {
		return fmt.Errorf("读取备份列表失败: %w", err)
	}
	for _, backup := range backups {
		if backup.ModuleID != moduleID {
			continue
		}
		_, manifest, err := env.Backups.Load(backup.ID)
		if err != nil {
			if backup.ID == fallback.ID {
				toRemove[backup.ID] = backup
			}
			continue
		}
		for _, item := range manifest.Items {
			if manifestItemID(item) == itemID {
				toRemove[backup.ID] = backup
				break
			}
		}
	}
	if len(toRemove) == 0 {
		return errors.New("启动项: 未找到对应的备份")
	}

	ids := make([]string, 0, len(toRemove))
	for id := range toRemove {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	remover, hasRemover := env.Backups.(backupRemover)
	var errs []error
	for _, id := range ids {
		backup := toRemove[id]
		if hasRemover {
			if err := remover.Remove(id); err != nil {
				errs = append(errs, fmt.Errorf("启动项: 删除备份 %s 失败: %w", id, err))
			}
			continue
		}
		// BackupStore has no removal API; fall back to the store-provided
		// directory, but only when its basename matches the backup ID.
		if backup.Dir == "" || filepath.Base(backup.Dir) != backup.ID {
			errs = append(errs, fmt.Errorf("启动项: 备份 %s 的目录无效，已跳过", id))
			continue
		}
		if err := os.RemoveAll(backup.Dir); err != nil {
			errs = append(errs, fmt.Errorf("启动项: 删除备份 %s 失败: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// backupRemover is implemented by FileBackupStore to remove a backup through a
// root-confined, ID-validated API instead of deleting an arbitrary directory.
type backupRemover interface {
	Remove(id string) error
}
