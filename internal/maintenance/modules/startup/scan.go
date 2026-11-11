package startup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"trashcleanup/internal/maintenance"
)

const (
	// taskScanScript lists logon-triggered tasks. It is a fixed script: task
	// names are never interpolated here, only parsed from its JSON output.
	taskScanScript = `Get-ScheduledTask | Where-Object { $_.Triggers.CimClass.CimClassName -match 'Logon' } | Select-Object TaskName,TaskPath,State | ConvertTo-Json -Compress`

	// taskCommandTimeout bounds Get/Disable/Enable-ScheduledTask so a stuck
	// PowerShell does not block the whole maintenance run.
	taskCommandTimeout = 2 * time.Minute
)

// scheduledTask is one Get-ScheduledTask row as emitted by ConvertTo-Json.
// State accepts both the enum name and its numeric serialization.
type scheduledTask struct {
	TaskName string    `json:"TaskName"`
	TaskPath string    `json:"TaskPath"`
	State    taskState `json:"State"`
}

type taskState string

// UnmarshalJSON accepts the string and numeric forms PowerShell may emit for
// an enum value, plus null for a missing state.
func (s *taskState) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*s = ""
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		*s = taskState(value)
		return nil
	}
	var value json.Number
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*s = taskState(value.String())
	return nil
}

// scanEntry is the internal representation of a scan item. It carries the
// location and backup identity needed for execution, which Item.Meta only
// mirrors for display.
type scanEntry struct {
	item            maintenance.Item
	kind            string
	hive            maintenance.Hive
	view            uint32
	key             string
	name            string
	valueType       uint32
	command         string
	filePath        string
	approvedKey     string
	approved        []byte
	approvedPresent bool
	backupID        string
	backupDir       string
	backupItemFile  string
	restorable      bool
	active          bool
}

// Scan reports active Run/RunOnce values, Startup-folder shortcuts, and
// disabled items that this application backed up and can restore.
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
		return result, errors.New("启动项: Env 不能为空")
	}
	result.Available = true
	if ctx.Err() != nil {
		return result, ctx.Err()
	}

	entries, warnings, errs, err := scanEntries(ctx, env, opts)
	result.Warnings = append(result.Warnings, warnings...)
	result.Errors = append(result.Errors, errs...)
	if err != nil {
		return result, err
	}
	for _, entry := range entries {
		result.Items = append(result.Items, entry.item)
		result.ItemCount++
		result.Bytes += entry.item.Bytes
		logResult(env, entry.item.Path, "scanned", "")
		emitProgress(progress, entry.item.Name, result.ItemCount, result.Bytes)
	}
	return result, nil
}

func scanEntries(ctx context.Context, env *maintenance.Env, opts maintenance.ScanOptions) ([]scanEntry, []string, []string, error) {
	if env == nil {
		return nil, nil, nil, errors.New("启动项: Env 不能为空")
	}
	if env.Registry == nil {
		return nil, nil, nil, errors.New("启动项: 注册表访问未配置")
	}

	warnings := []string{}
	errs := []string{}
	active := []scanEntry{}

	for _, source := range registrySources() {
		if err := ctx.Err(); err != nil {
			return nil, warnings, errs, err
		}
		values, err := env.Registry.Values(source.Hive, source.View, source.Key)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("读取 %s 失败: %v", source.Label, err))
			continue
		}
		for _, value := range values {
			if value.Name == "" {
				continue
			}
			approved, present := readApprovedForScan(env.Registry, source.Hive, source.View, source.ApprovedKey, value.Name)
			active = append(active, buildValueEntry(source, value, approved, present))
		}
	}

	for _, source := range folderSources(env) {
		if err := ctx.Err(); err != nil {
			return nil, warnings, errs, err
		}
		if source.Dir == "" {
			continue
		}
		dirents, err := os.ReadDir(source.Dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			warnings = append(warnings, fmt.Sprintf("读取 %s 失败: %v", source.Label, err))
			continue
		}
		for _, dirent := range dirents {
			if dirent.IsDir() || !strings.EqualFold(filepath.Ext(dirent.Name()), ".lnk") {
				continue
			}
			info, err := dirent.Info()
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("读取启动项 %q 失败: %v", dirent.Name(), err))
				continue
			}
			if !info.Mode().IsRegular() {
				continue
			}
			approved, present := readApprovedForScan(env.Registry, source.Hive, 0, approvedFolderKey, dirent.Name())
			active = append(active, buildShortcutEntry(source, source.Dir, dirent.Name(), info, approved, present))
		}
	}

	taskEntries, taskWarnings, taskErr := scanScheduledTasks(ctx, env)
	warnings = append(warnings, taskWarnings...)
	if taskErr != nil {
		return nil, warnings, errs, taskErr
	}
	active = append(active, taskEntries...)

	backupEntries, backupWarnings, backupErrs := scanBackupEntries(env)
	warnings = append(warnings, backupWarnings...)
	errs = append(errs, backupErrs...)

	// Backups normally lose to an active item with the same stable ID. A
	// scheduled task is not removed by disable, so when it is currently
	// disabled and we hold a restorable backup, the backup row is the one that
	// carries the original state and stays enableable.
	backupByID := make(map[string]scanEntry, len(backupEntries))
	for _, entry := range backupEntries {
		backupByID[entry.item.ID] = entry
	}
	merged := make([]scanEntry, 0, len(active)+len(backupEntries))
	for _, entry := range active {
		if entry.kind == kindTask {
			// Prefer any backup row, including a corrupt one, so a damaged
			// backup is surfaced as unknown instead of being masked by the
			// task's own disabled state.
			if backup, ok := backupByID[entry.item.ID]; ok && entry.item.State == stateDisabled {
				merged = append(merged, backup)
				delete(backupByID, entry.item.ID)
				continue
			}
		}
		merged = append(merged, entry)
		delete(backupByID, entry.item.ID)
	}
	for _, entry := range backupEntries {
		if backup, ok := backupByID[entry.item.ID]; ok {
			merged = append(merged, backup)
			delete(backupByID, entry.item.ID)
		}
	}
	if !opts.IncludeMicrosoftTasks {
		visible := make([]scanEntry, 0, len(merged))
		for _, entry := range merged {
			// Filter only active Microsoft task rows. Backup-derived rows stay
			// visible so a task disabled by TrashCleanup can always be restored.
			if entry.kind == kindTask && entry.backupID == "" && isMicrosoftTaskPath(entry.item.Meta["taskPath"]) {
				continue
			}
			visible = append(visible, entry)
		}
		merged = visible
	}
	sort.SliceStable(merged, func(i, j int) bool {
		left := strings.ToLower(merged[i].item.Name)
		right := strings.ToLower(merged[j].item.Name)
		if left != right {
			return left < right
		}
		return merged[i].item.ID < merged[j].item.ID
	})
	return merged, warnings, errs, nil
}

// scanScheduledTasks runs the fixed task query and turns each logon-triggered
// task into an item. Task-scan failures are warnings: the registry and folder
// sources must still be reported if PowerShell is unavailable.
func scanScheduledTasks(ctx context.Context, env *maintenance.Env) ([]scanEntry, []string, error) {
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if env.Runner == nil {
		return nil, []string{"命令执行器未配置，已跳过计划任务扫描。"}, nil
	}
	out, err := env.Runner.Run(ctx, maintenance.Command{
		Exe:     "powershell.exe",
		Args:    []string{"-NoProfile", "-NonInteractive", "-Command", taskScanScript},
		Timeout: taskCommandTimeout,
	})
	stderr := strings.TrimSpace(out.Stderr)
	if strings.TrimSpace(out.Stdout) == "" {
		if err != nil {
			return nil, []string{"查询计划任务失败: " + commandOutputDetail(out, err)}, nil
		}
		if stderr != "" {
			return nil, []string{"查询计划任务失败: " + stderr}, nil
		}
		return nil, nil, nil
	}

	// Valid stdout is authoritative even when PowerShell also wrote a
	// non-terminating warning to stderr or returned a non-zero status.
	tasks, warnings, parseErr := parseScheduledTasks(out.Stdout)
	if parseErr != nil {
		detail := "解析计划任务列表失败: " + parseErr.Error()
		if err != nil {
			detail += "；" + commandOutputDetail(out, err)
		} else if stderr != "" {
			detail += "；输出：" + stderr
		}
		return nil, []string{detail}, nil
	}
	if err != nil {
		warnings = append(warnings, "查询计划任务返回错误: "+commandOutputDetail(out, err))
	}
	if stderr != "" {
		warnings = append(warnings, "查询计划任务警告: "+stderr)
	}
	entries := make([]scanEntry, 0, len(tasks))
	for _, task := range tasks {
		entries = append(entries, buildTaskEntry(task))
	}
	return entries, warnings, nil
}

// parseScheduledTasks accepts the empty output produced when the filter matches
// nothing, a single JSON object, or a JSON array. Invalid rows are reported as
// warnings and never become items.
func parseScheduledTasks(stdout string) ([]scheduledTask, []string, error) {
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" || strings.EqualFold(trimmed, "null") {
		return nil, nil, nil
	}

	var tasks []scheduledTask
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &tasks); err != nil {
			return nil, nil, err
		}
	} else {
		var single scheduledTask
		if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
			return nil, nil, err
		}
		tasks = []scheduledTask{single}
	}

	valid := make([]scheduledTask, 0, len(tasks))
	warnings := []string{}
	for _, task := range tasks {
		name := task.TaskName
		path := normalizeTaskPath(task.TaskPath)
		if strings.TrimSpace(name) == "" {
			warnings = append(warnings, "计划任务条目缺少名称，已忽略。")
			continue
		}
		if err := validateTaskTarget(path, name); err != nil {
			warnings = append(warnings, fmt.Sprintf("计划任务 %q 无效，已忽略: %v", name, err))
			continue
		}
		task.TaskPath = path
		valid = append(valid, task)
	}
	return valid, warnings, nil
}

func buildTaskEntry(task scheduledTask) scanEntry {
	path := normalizeTaskPath(task.TaskPath)
	display := taskDisplayPath(path, task.TaskName)
	state := taskStateFor(string(task.State))
	meta := map[string]string{
		"source":   sourceTask,
		"taskPath": path,
		"taskName": task.TaskName,
		"command":  display,
		"scope":    scopeLabel(true),
	}
	return scanEntry{
		item: maintenance.Item{
			ID:                taskID(path, task.TaskName),
			Name:              task.TaskName,
			Detail:            fmt.Sprintf("来源：计划任务；任务：%s；状态：%s", display, stateLabel(state)),
			Path:              display,
			Risk:              maintenance.RiskMedium,
			RequiresAdmin:     true,
			State:             state,
			SelectedByDefault: false,
			Meta:              meta,
		},
		kind:    kindTask,
		key:     path,
		name:    task.TaskName,
		command: display,
		active:  true,
	}
}

// commandOutputDetail appends the command's own diagnostic output to an error.
func commandOutputDetail(out maintenance.CommandOutput, err error) string {
	detail := strings.TrimSpace(out.Stderr)
	if detail == "" {
		detail = strings.TrimSpace(out.Stdout)
	}
	if detail != "" {
		return fmt.Sprintf("%v（输出：%s）", err, detail)
	}
	return err.Error()
}

func readApprovedForScan(reg maintenance.RegistryAccess, hive maintenance.Hive, view uint32, key, name string) ([]byte, bool) {
	data, err := reg.GetBinary(hive, view, key, name)
	if err != nil {
		return nil, false
	}
	return append([]byte{}, data...), true
}

func buildValueEntry(source registrySource, value maintenance.RegValue, approved []byte, approvedPresent bool) scanEntry {
	state := classifyApproved(approved, approvedPresent)
	command := commandOf(value)
	displayPath := fmt.Sprintf(`%s\%s\%s`, source.Hive, source.Key, value.Name)
	detail := fmt.Sprintf("来源：%s；命令：%s；状态：%s", source.Label, command, stateLabel(state))
	meta := map[string]string{
		"source":      source.Source,
		"hive":        string(source.Hive),
		"view":        strconv.FormatUint(uint64(source.View), 10),
		"key":         source.Key,
		"value":       value.Name,
		"command":     command,
		"scope":       scopeLabel(source.RequiresAdmin),
		"approvedKey": source.ApprovedKey,
	}
	return scanEntry{
		item: maintenance.Item{
			ID:                valueID(source.Hive, source.View, source.Key, value.Name),
			Name:              value.Name,
			Detail:            detail,
			Path:              displayPath,
			Risk:              maintenance.RiskMedium,
			RequiresAdmin:     source.RequiresAdmin,
			State:             state,
			SelectedByDefault: false,
			Meta:              meta,
		},
		kind:            kindValue,
		hive:            source.Hive,
		view:            source.View,
		key:             source.Key,
		name:            value.Name,
		valueType:       value.Type,
		command:         command,
		approvedKey:     source.ApprovedKey,
		approved:        approved,
		approvedPresent: approvedPresent,
		active:          true,
	}
}

func buildShortcutEntry(source folderSource, dir, name string, info os.FileInfo, approved []byte, approvedPresent bool) scanEntry {
	state := classifyApproved(approved, approvedPresent)
	path := filepath.Join(dir, name)
	detail := fmt.Sprintf("来源：%s；文件：%s；状态：%s", source.Label, path, stateLabel(state))
	meta := map[string]string{
		"source":  source.Source,
		"file":    path,
		"command": path,
		"scope":   scopeLabel(source.RequiresAdmin),
	}
	return scanEntry{
		item: maintenance.Item{
			ID:                shortcutID(dir, name),
			Name:              name,
			Detail:            detail,
			Path:              path,
			Bytes:             info.Size(),
			Risk:              maintenance.RiskMedium,
			RequiresAdmin:     source.RequiresAdmin,
			State:             state,
			SelectedByDefault: false,
			Meta:              meta,
		},
		kind:            kindShortcut,
		hive:            source.Hive,
		view:            0,
		filePath:        path,
		approved:        approved,
		approvedPresent: approvedPresent,
		active:          true,
	}
}

func scanBackupEntries(env *maintenance.Env) ([]scanEntry, []string, []string) {
	if env.Backups == nil {
		return nil, []string{"备份存储未配置，无法显示由 TrashCleanup 禁用的启动项。"}, nil
	}
	backups, err := env.Backups.List()
	if err != nil {
		return nil, []string{fmt.Sprintf("读取备份列表失败: %v", err)}, nil
	}

	warnings := []string{}
	entries := []scanEntry{}
	index := map[string]int{}
	for _, backup := range backups {
		if backup.ModuleID != moduleID {
			continue
		}
		_, manifest, loadErr := env.Backups.Load(backup.ID)
		if loadErr != nil {
			warnings = append(warnings, fmt.Sprintf("备份 %s 校验失败: %v", backup.ID, loadErr))
			display, err := readManifestForDisplay(backup)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("无法读取备份 %s 的清单: %v", backup.ID, err))
				continue
			}
			if display.ModuleID != moduleID {
				continue
			}
			for i, item := range display.Items {
				if !isOurKind(item.Kind) {
					continue
				}
				mergeBackupEntry(&entries, index, unknownBackupEntry(env, backup, i+1, item))
			}
			continue
		}
		if manifest.ModuleID != moduleID || manifest.ID != backup.ID {
			warnings = append(warnings, fmt.Sprintf("备份 %s 的模块信息不一致，已忽略。", backup.ID))
			continue
		}
		for i, item := range manifest.Items {
			var entry scanEntry
			switch item.Kind {
			case kindValue:
				entry = backupValueEntry(env, backup, i+1, item)
			case kindShortcut:
				entry = backupShortcutEntry(env, backup, i+1, item)
			case kindTask:
				entry = backupTaskEntry(env, backup, i+1, item)
			default:
				continue
			}
			mergeBackupEntry(&entries, index, entry)
		}
	}
	return entries, warnings, nil
}

func readManifestForDisplay(backup maintenance.Backup) (maintenance.Manifest, error) {
	if backup.Dir == "" || filepath.Base(backup.Dir) != backup.ID {
		return maintenance.Manifest{}, errors.New("备份目录无效")
	}
	data, err := os.ReadFile(filepath.Join(backup.Dir, "manifest.json"))
	if err != nil {
		return maintenance.Manifest{}, err
	}
	var manifest maintenance.Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return maintenance.Manifest{}, err
	}
	return manifest, nil
}

func mergeBackupEntry(entries *[]scanEntry, index map[string]int, entry scanEntry) {
	if i, ok := index[entry.item.ID]; ok {
		// Backups are listed oldest first; the newest record wins.
		(*entries)[i] = entry
		return
	}
	index[entry.item.ID] = len(*entries)
	*entries = append(*entries, entry)
}

func backupValueEntry(env *maintenance.Env, backup maintenance.Backup, index int, item maintenance.ManifestItem) scanEntry {
	id := valueID(maintenance.Hive(item.Hive), item.View, item.Key, item.Value)
	if item.File == "" {
		return unknownBackupEntryWithID(env, backup, index, item, id, "备份记录缺少数据文件，无法启用")
	}
	data, err := env.Backups.LoadFile(backup.ID, item.File)
	if err != nil {
		return unknownBackupEntryWithID(env, backup, index, item, id, "备份数据缺失，无法启用")
	}
	var record valueRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return unknownBackupEntryWithID(env, backup, index, item, id, "备份记录损坏，无法启用")
	}
	if !valueRecordMatches(record, item) {
		return unknownBackupEntryWithID(env, backup, index, item, id, "备份记录与清单不一致，无法启用")
	}
	approvedKey := record.ApprovedKey
	if approvedKey == "" {
		approvedKey = expectedApprovedKey(record.Key)
	}
	normalizedApproved, ok := normalizeApprovedKey(approvedKey)
	if !ok || !strings.EqualFold(strings.Trim(normalizedApproved, `\`), strings.Trim(expectedApprovedKey(record.Key), `\`)) {
		return unknownBackupEntryWithID(env, backup, index, item, id, "备份记录的 StartupApproved 键与目标不匹配，无法启用")
	}
	approvedKey = normalizedApproved

	hive := maintenance.Hive(record.Hive)
	command := commandOf(record.regValue())
	displayPath := fmt.Sprintf(`%s\%s\%s`, record.Hive, record.Key, record.Name)
	detail := fmt.Sprintf("由 TrashCleanup 于 %s 禁用；命令：%s；备份：%s", formatBackupTime(backup), command, backup.ID)
	meta := map[string]string{
		"source":      sourceForRunKey(record.Key),
		"hive":        record.Hive,
		"view":        strconv.FormatUint(uint64(record.View), 10),
		"key":         record.Key,
		"value":       record.Name,
		"command":     command,
		"scope":       scopeLabel(requiresAdminForHive(hive)),
		"approvedKey": approvedKey,
		"backupId":    backup.ID,
		"backupItem":  strconv.Itoa(index),
	}
	return scanEntry{
		item: maintenance.Item{
			ID:                id,
			Name:              record.Name,
			Detail:            detail,
			Path:              displayPath,
			Risk:              maintenance.RiskMedium,
			RequiresAdmin:     requiresAdminForHive(hive),
			State:             stateDisabled,
			SelectedByDefault: false,
			Meta:              meta,
		},
		kind:            kindValue,
		hive:            hive,
		view:            record.View,
		key:             record.Key,
		name:            record.Name,
		valueType:       record.Type,
		command:         command,
		approvedKey:     approvedKey,
		approved:        append([]byte{}, record.Approved...),
		approvedPresent: record.ApprovedPresent,
		backupID:        backup.ID,
		backupDir:       backup.Dir,
		backupItemFile:  item.File,
		restorable:      true,
	}
}

func backupShortcutEntry(env *maintenance.Env, backup maintenance.Backup, index int, item maintenance.ManifestItem) scanEntry {
	id := shortcutID(item.Key, item.Value)
	if item.File == "" {
		return unknownBackupEntryWithID(env, backup, index, item, id, "备份记录缺少快捷方式数据文件，无法启用")
	}
	data, err := env.Backups.LoadFile(backup.ID, item.File)
	if err != nil {
		return unknownBackupEntryWithID(env, backup, index, item, id, "快捷方式备份数据缺失，无法启用")
	}
	var record shortcutRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return unknownBackupEntryWithID(env, backup, index, item, id, "快捷方式备份记录损坏，无法启用")
	}
	if !shortcutRecordMatches(record, item) {
		return unknownBackupEntryWithID(env, backup, index, item, id, "快捷方式备份记录与清单不一致，无法启用")
	}

	requiresAdmin := false
	if source, ok := allowedStartupFolder(env, record.Folder); ok {
		requiresAdmin = source.RequiresAdmin
	}
	path := filepath.Join(record.Folder, record.FileName)
	detail := fmt.Sprintf("由 TrashCleanup 于 %s 禁用；文件：%s；备份：%s", formatBackupTime(backup), path, backup.ID)
	meta := map[string]string{
		"source":     sourceFolder,
		"file":       path,
		"command":    path,
		"scope":      scopeLabel(requiresAdmin),
		"backupId":   backup.ID,
		"backupItem": strconv.Itoa(index),
	}
	return scanEntry{
		item: maintenance.Item{
			ID:                id,
			Name:              record.FileName,
			Detail:            detail,
			Path:              path,
			Bytes:             int64(len(record.Data)),
			Risk:              maintenance.RiskMedium,
			RequiresAdmin:     requiresAdmin,
			State:             stateDisabled,
			SelectedByDefault: false,
			Meta:              meta,
		},
		kind:            kindShortcut,
		hive:            maintenance.HiveCurrentUser,
		view:            0,
		filePath:        path,
		approved:        append([]byte{}, record.Approved...),
		approvedPresent: record.ApprovedPresent,
		backupID:        backup.ID,
		backupDir:       backup.Dir,
		backupItemFile:  item.File,
		restorable:      true,
	}
}

func backupTaskEntry(env *maintenance.Env, backup maintenance.Backup, index int, item maintenance.ManifestItem) scanEntry {
	id := taskID(item.Key, item.Value)
	if item.File == "" {
		return unknownBackupEntryWithID(env, backup, index, item, id, "备份记录缺少计划任务数据文件，无法启用")
	}
	data, err := env.Backups.LoadFile(backup.ID, item.File)
	if err != nil {
		return unknownBackupEntryWithID(env, backup, index, item, id, "计划任务备份数据缺失，无法启用")
	}
	var record taskRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return unknownBackupEntryWithID(env, backup, index, item, id, "计划任务备份记录损坏，无法启用")
	}
	if !taskRecordMatches(record, item) {
		return unknownBackupEntryWithID(env, backup, index, item, id, "计划任务备份记录与清单不一致，无法启用")
	}
	path := normalizeTaskPath(record.TaskPath)
	if _, _, err := taskTarget(path, record.TaskName); err != nil {
		return unknownBackupEntryWithID(env, backup, index, item, id, "计划任务备份记录包含无效目标，无法启用")
	}
	display := taskDisplayPath(path, record.TaskName)
	detail := fmt.Sprintf("由 TrashCleanup 于 %s 禁用；任务：%s；备份：%s", formatBackupTime(backup), display, backup.ID)
	if !record.WasEnabled {
		detail = fmt.Sprintf("由 TrashCleanup 于 %s 记录（原本已禁用）；任务：%s；备份：%s", formatBackupTime(backup), display, backup.ID)
	}
	meta := map[string]string{
		"source":     sourceTask,
		"taskPath":   path,
		"taskName":   record.TaskName,
		"command":    display,
		"scope":      scopeLabel(true),
		"wasEnabled": strconv.FormatBool(record.WasEnabled),
		"backupId":   backup.ID,
		"backupItem": strconv.Itoa(index),
	}
	return scanEntry{
		item: maintenance.Item{
			ID:                id,
			Name:              record.TaskName,
			Detail:            detail,
			Path:              display,
			Risk:              maintenance.RiskMedium,
			RequiresAdmin:     true,
			State:             stateDisabled,
			SelectedByDefault: false,
			Meta:              meta,
		},
		kind:           kindTask,
		key:            path,
		name:           record.TaskName,
		command:        display,
		backupID:       backup.ID,
		backupDir:      backup.Dir,
		backupItemFile: item.File,
		restorable:     true,
	}
}

func unknownBackupEntry(env *maintenance.Env, backup maintenance.Backup, index int, item maintenance.ManifestItem) scanEntry {
	return unknownBackupEntryWithID(env, backup, index, item, manifestItemID(item), "备份记录缺失或损坏，无法启用")
}

func unknownBackupEntryWithID(env *maintenance.Env, backup maintenance.Backup, index int, item maintenance.ManifestItem, id, reason string) scanEntry {
	entry := scanEntry{
		kind:           item.Kind,
		hive:           maintenance.Hive(item.Hive),
		view:           item.View,
		key:            item.Key,
		name:           item.Value,
		backupID:       backup.ID,
		backupDir:      backup.Dir,
		backupItemFile: item.File,
		restorable:     false,
	}
	meta := map[string]string{
		"backupId":   backup.ID,
		"backupItem": strconv.Itoa(index),
	}
	switch item.Kind {
	case kindValue:
		entry.item = maintenance.Item{
			ID:                id,
			Name:              item.Value,
			Detail:            fmt.Sprintf("%s；备份：%s", reason, backup.ID),
			Path:              fmt.Sprintf(`%s\%s\%s`, item.Hive, item.Key, item.Value),
			Risk:              maintenance.RiskMedium,
			RequiresAdmin:     requiresAdminForHive(maintenance.Hive(item.Hive)),
			State:             stateUnknown,
			SelectedByDefault: false,
		}
		meta["source"] = sourceForRunKey(item.Key)
		meta["hive"] = item.Hive
		meta["view"] = strconv.FormatUint(uint64(item.View), 10)
		meta["key"] = item.Key
		meta["value"] = item.Value
		meta["scope"] = scopeLabel(requiresAdminForHive(maintenance.Hive(item.Hive)))
	case kindShortcut:
		requiresAdmin := false
		if source, ok := allowedStartupFolder(env, item.Key); ok {
			requiresAdmin = source.RequiresAdmin
		}
		entry.item = maintenance.Item{
			ID:                id,
			Name:              filepath.Base(item.Value),
			Detail:            fmt.Sprintf("%s；备份：%s", reason, backup.ID),
			Path:              filepath.Join(item.Key, item.Value),
			Risk:              maintenance.RiskMedium,
			RequiresAdmin:     requiresAdmin,
			State:             stateUnknown,
			SelectedByDefault: false,
		}
		meta["source"] = sourceFolder
		meta["file"] = filepath.Join(item.Key, item.Value)
		meta["scope"] = scopeLabel(requiresAdmin)
	case kindTask:
		path := normalizeTaskPath(item.Key)
		display := taskDisplayPath(path, item.Value)
		entry.item = maintenance.Item{
			ID:                id,
			Name:              item.Value,
			Detail:            fmt.Sprintf("%s；备份：%s", reason, backup.ID),
			Path:              display,
			Risk:              maintenance.RiskMedium,
			RequiresAdmin:     true,
			State:             stateUnknown,
			SelectedByDefault: false,
		}
		meta["source"] = sourceTask
		meta["taskPath"] = path
		meta["taskName"] = item.Value
		meta["command"] = display
		meta["scope"] = scopeLabel(true)
	default:
		entry.item = maintenance.Item{ID: id, Name: item.Value, State: stateUnknown}
	}
	entry.item.Meta = meta
	return entry
}

func sourceForRunKey(key string) string {
	if strings.HasSuffix(strings.ToLower(strings.Trim(key, `\`)), `\runonce`) {
		return sourceRunOnce
	}
	return sourceRun
}

func formatBackupTime(backup maintenance.Backup) string {
	return backup.CreatedAt.Local().Format("2006-01-02 15:04")
}
