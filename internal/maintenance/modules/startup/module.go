// Package startup manages programs that start automatically at sign-in from
// the HKCU/HKLM Run and RunOnce registry keys, the per-user and common Startup
// folders, and logon-triggered scheduled tasks. Disabling always writes a
// verified backup first; enabling restores the original value, shortcut, or
// task state.
package startup

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	winreg "golang.org/x/sys/windows/registry"

	"trashcleanup/internal/maintenance"
)

const (
	moduleID = "startup.items"

	actionDisable = "disable"
	actionEnable  = "enable"
	actionDelete  = "delete"

	kindValue    = "startupValue"
	kindShortcut = "startupShortcut"
	kindTask     = "startupTask"

	sourceRun     = "run"
	sourceRunOnce = "runonce"
	sourceFolder  = "startupFolder"
	sourceTask    = "task"

	userStartupRel = `Microsoft\Windows\Start Menu\Programs\Startup`

	runKey        = `Software\Microsoft\Windows\CurrentVersion\Run`
	runOnceKey    = `Software\Microsoft\Windows\CurrentVersion\RunOnce`
	wowRunKey     = `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`
	wowRunOnceKey = `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\RunOnce`

	approvedRunKey    = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
	approvedRun32Key  = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run32`
	approvedFolderKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\StartupFolder`

	// Registry value types stored in a startup backup record.
	regTypeString       = 1
	regTypeExpandString = 2
	regTypeBinary       = 3
	regTypeDWORD        = 4
	regTypeMultiString  = 7
	regTypeQWORD        = 11

	stateEnabled  = "enabled"
	stateDisabled = "disabled"
	stateUnknown  = "unknown"

	reasonUnknownItem   = "unknown_item"
	reasonRequiresAdmin = "requires_admin"
	reasonNotActive     = "not_active"
	reasonNotBackup     = "backup_unavailable"
	reasonItemNotFound  = "item_not_found"
	reasonInternalError = "internal_error"
)

// errItemGone reports that an item disappeared between the scan and execution.
var errItemGone = errors.New("启动项已不存在")

// typedValueSetter is implemented by registry adapters that can write a value
// with its exact original type. SetString/SetBinary alone cannot preserve
// REG_EXPAND_SZ, REG_MULTI_SZ, REG_DWORD, REG_QWORD, or REG_BINARY.
type typedValueSetter interface {
	SetRegValue(hive maintenance.Hive, view uint32, path string, value maintenance.RegValue) error
}

// module implements maintenance.Module for startup items.
type module struct{}

// New returns the startup item maintenance module.
func New() maintenance.Module {
	return module{}
}

// Meta implements maintenance.Module.
func (module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupStartup,
		Name:          "启动项",
		Description:   "查看并管理登录 Windows 时自动启动的程序，来源包括 HKCU/HKLM 的 Run、RunOnce、用户和公共启动文件夹，以及登录触发的计划任务。禁用前会先写入可恢复的备份。",
		Risk:          maintenance.RiskMedium,
		RequiresAdmin: false,
		DefaultScan:   false,
		Actions: []maintenance.ActionSpec{
			{Name: actionDisable, Label: "禁用启动项"},
			{Name: actionEnable, Label: "启用启动项"},
			{Name: actionDelete, Label: "永久删除启动项"},
		},
		SupportsBackup: true,
		Notice:         "禁用会先备份再移除启动项；启用可从备份恢复。永久删除会移除备份且无法恢复。HKLM 条目、公共启动文件夹和计划任务需要管理员权限；计划任务默认不显示 Microsoft 内置任务。",
	}
}

// registrySource describes one Run/RunOnce key scanned by the module.
type registrySource struct {
	Source        string
	Label         string
	Hive          maintenance.Hive
	View          uint32
	Key           string
	ApprovedKey   string
	RequiresAdmin bool
}

// registrySources returns every registry location the module manages. Windows
// keeps 32-bit/WOW6432Node approvals under StartupApproved\Run32 rather than
// StartupApproved\Run, so the approval key is tracked per source.
func registrySources() []registrySource {
	return []registrySource{
		{sourceRun, "HKCU Run", maintenance.HiveCurrentUser, 0, runKey, approvedRunKey, false},
		{sourceRunOnce, "HKCU RunOnce", maintenance.HiveCurrentUser, 0, runOnceKey, approvedRunKey, false},
		{sourceRun, "HKLM Run", maintenance.HiveLocalMachine, 0, runKey, approvedRunKey, true},
		{sourceRunOnce, "HKLM RunOnce", maintenance.HiveLocalMachine, 0, runOnceKey, approvedRunKey, true},
		{sourceRun, "HKLM WOW6432Node Run", maintenance.HiveLocalMachine, 0, wowRunKey, approvedRun32Key, true},
		{sourceRunOnce, "HKLM WOW6432Node RunOnce", maintenance.HiveLocalMachine, 0, wowRunOnceKey, approvedRun32Key, true},
	}
}

// folderSource describes one Startup folder scanned by the module.
type folderSource struct {
	Source        string
	Label         string
	Dir           string
	Hive          maintenance.Hive
	RequiresAdmin bool
}

// folderSources returns the per-user and common Startup folders.
func folderSources(env *maintenance.Env) []folderSource {
	userDir := ""
	commonDir := ""
	if env != nil {
		if env.Paths.AppData != "" {
			userDir = filepath.Join(env.Paths.AppData, userStartupRel)
		}
		if env.Paths.ProgramData != "" {
			commonDir = filepath.Join(env.Paths.ProgramData, userStartupRel)
		}
	}
	return []folderSource{
		{sourceFolder, "用户启动文件夹", userDir, maintenance.HiveCurrentUser, false},
		{sourceFolder, "公共启动文件夹", commonDir, maintenance.HiveLocalMachine, true},
	}
}

// folderSourceForPath returns the Startup folder that directly contains path.
func folderSourceForPath(env *maintenance.Env, path string) (folderSource, bool) {
	clean := filepath.Clean(path)
	for _, source := range folderSources(env) {
		if source.Dir == "" {
			continue
		}
		if strings.EqualFold(filepath.Dir(clean), filepath.Clean(source.Dir)) {
			return source, true
		}
	}
	return folderSource{}, false
}

// allowedStartupFolder returns the configured Startup folder matching folder.
func allowedStartupFolder(env *maintenance.Env, folder string) (folderSource, bool) {
	clean := filepath.Clean(folder)
	for _, source := range folderSources(env) {
		if source.Dir == "" {
			continue
		}
		if strings.EqualFold(clean, filepath.Clean(source.Dir)) {
			return source, true
		}
	}
	return folderSource{}, false
}

// valueRecord is the JSON payload stored for a disabled Run/RunOnce value.
type valueRecord struct {
	Kind            string   `json:"kind"`
	Hive            string   `json:"hive"`
	View            uint32   `json:"view"`
	Key             string   `json:"key"`
	Name            string   `json:"name"`
	Type            uint32   `json:"type"`
	StringValue     string   `json:"stringValue,omitempty"`
	MultiString     []string `json:"multiString,omitempty"`
	DWORD           uint32   `json:"dword,omitempty"`
	QWORD           uint64   `json:"qword,omitempty"`
	Binary          []byte   `json:"binary,omitempty"`
	ApprovedKey     string   `json:"approvedKey,omitempty"`
	Approved        []byte   `json:"approved,omitempty"`
	ApprovedPresent bool     `json:"approvedPresent"`
}

func (r valueRecord) regValue() maintenance.RegValue {
	return maintenance.RegValue{
		Name:        r.Name,
		Type:        r.Type,
		String:      r.StringValue,
		MultiString: append([]string{}, r.MultiString...),
		DWORD:       r.DWORD,
		QWORD:       r.QWORD,
		Binary:      append([]byte{}, r.Binary...),
	}
}

// shortcutRecord is the JSON payload stored for a disabled Startup-folder
// shortcut. The .lnk bytes are base64-encoded so the whole item is covered by a
// single manifest checksum.
type shortcutRecord struct {
	Kind            string `json:"kind"`
	Folder          string `json:"folder"`
	FileName        string `json:"fileName"`
	Data            []byte `json:"data"`
	Approved        []byte `json:"approved,omitempty"`
	ApprovedPresent bool   `json:"approvedPresent"`
}

func valueRecordMatches(record valueRecord, item maintenance.ManifestItem) bool {
	return record.Kind == kindValue &&
		strings.EqualFold(record.Hive, item.Hive) &&
		record.View == item.View &&
		strings.EqualFold(record.Key, item.Key) &&
		strings.EqualFold(record.Name, item.Value)
}

func shortcutRecordMatches(record shortcutRecord, item maintenance.ManifestItem) bool {
	return record.Kind == kindShortcut &&
		strings.EqualFold(record.Folder, item.Key) &&
		strings.EqualFold(record.FileName, item.Value)
}

// taskRecord is the JSON payload stored for a disabled logon-triggered
// scheduled task. Scheduled tasks cannot be removed like Run values, so the
// backup records whether the task was enabled before TrashCleanup disabled it.
type taskRecord struct {
	Kind       string `json:"kind"`
	TaskPath   string `json:"taskPath"`
	TaskName   string `json:"taskName"`
	WasEnabled bool   `json:"wasEnabled"`
}

func taskRecordMatches(record taskRecord, item maintenance.ManifestItem) bool {
	return record.Kind == kindTask &&
		strings.EqualFold(normalizeTaskPath(record.TaskPath), normalizeTaskPath(item.Key)) &&
		strings.EqualFold(record.TaskName, item.Value)
}

// normalizeTaskPath makes a scheduled-task folder path comparable across
// scans: TaskPath is always rooted and ends with a backslash.
func normalizeTaskPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return `\`
	}
	if !strings.HasPrefix(trimmed, `\`) {
		trimmed = `\` + trimmed
	}
	if !strings.HasSuffix(trimmed, `\`) {
		trimmed += `\`
	}
	return trimmed
}

// taskDisplayPath renders a task path and name for Item.Path and Meta labels.
func taskDisplayPath(taskPath, taskName string) string {
	return normalizeTaskPath(taskPath) + taskName
}

// isMicrosoftTaskPath reports whether a task lives under \Microsoft\.
func isMicrosoftTaskPath(taskPath string) bool {
	return strings.HasPrefix(strings.ToLower(normalizeTaskPath(taskPath)), `\microsoft\`)
}

// taskStateFor maps a Get-ScheduledTask State value to an item state. Windows
// PowerShell may serialize the enum as a name or as its numeric value, so both
// forms are accepted. Queued and Unknown stay unknown.
func taskStateFor(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ready", "running", "3", "4":
		return stateEnabled
	case "disabled", "1":
		return stateDisabled
	default:
		return stateUnknown
	}
}

func valueID(hive maintenance.Hive, view uint32, key, name string) string {
	return maintenance.StableID(
		moduleID,
		kindValue,
		strings.ToLower(string(hive)),
		strconv.FormatUint(uint64(view), 10),
		strings.ToLower(strings.Trim(key, `\`)),
		strings.ToLower(name),
	)
}

func shortcutID(folder, fileName string) string {
	return maintenance.StableID(
		moduleID,
		kindShortcut,
		strings.ToLower(filepath.Clean(folder)),
		strings.ToLower(fileName),
	)
}

func taskID(taskPath, taskName string) string {
	return maintenance.StableID(
		moduleID,
		kindTask,
		strings.ToLower(normalizeTaskPath(taskPath)),
		strings.ToLower(taskName),
	)
}

func manifestItemID(item maintenance.ManifestItem) string {
	switch item.Kind {
	case kindValue:
		return valueID(maintenance.Hive(item.Hive), item.View, item.Key, item.Value)
	case kindShortcut:
		return shortcutID(item.Key, item.Value)
	case kindTask:
		return taskID(item.Key, item.Value)
	default:
		return ""
	}
}

func isOurKind(kind string) bool {
	return kind == kindValue || kind == kindShortcut || kind == kindTask
}

func classifyApproved(approved []byte, present bool) string {
	if !present {
		// Windows treats a missing StartupApproved value as enabled; only
		// present-but-unparseable bytes are unknown.
		return stateEnabled
	}
	if len(approved) == 0 {
		return stateUnknown
	}
	switch approved[0] {
	case 2, 6:
		return stateEnabled
	case 3:
		return stateDisabled
	default:
		return stateUnknown
	}
}

func stateLabel(state string) string {
	switch state {
	case stateEnabled:
		return "已启用"
	case stateDisabled:
		return "已禁用"
	default:
		return "未知"
	}
}

func commandOf(value maintenance.RegValue) string {
	switch value.Type {
	case regTypeString, regTypeExpandString:
		return value.String
	case regTypeMultiString:
		return strings.Join(value.MultiString, " ")
	case regTypeDWORD:
		return strconv.FormatUint(uint64(value.DWORD), 10)
	case regTypeQWORD:
		return strconv.FormatUint(value.QWORD, 10)
	case regTypeBinary:
		return fmt.Sprintf("<%d 字节二进制数据>", len(value.Binary))
	default:
		return value.String
	}
}

func requiresAdminForHive(hive maintenance.Hive) bool {
	return hive == maintenance.HiveLocalMachine
}

func allowedView(view uint32) bool {
	return view == 0 || view == 32 || view == 64
}

func isAllowedRunKey(hive maintenance.Hive, key string) bool {
	normalized := strings.ToLower(strings.Trim(key, `\`))
	var allowed []string
	switch hive {
	case maintenance.HiveCurrentUser:
		allowed = []string{runKey, runOnceKey}
	case maintenance.HiveLocalMachine:
		allowed = []string{runKey, runOnceKey, wowRunKey, wowRunOnceKey}
	default:
		return false
	}
	for _, candidate := range allowed {
		if normalized == strings.ToLower(strings.Trim(candidate, `\`)) {
			return true
		}
	}
	return false
}

func isWOWRunKey(key string) bool {
	normalized := strings.ToLower(strings.Trim(key, `\`))
	return normalized == strings.ToLower(strings.Trim(wowRunKey, `\`)) ||
		normalized == strings.ToLower(strings.Trim(wowRunOnceKey, `\`))
}

// expectedApprovedKey returns the StartupApproved key Windows uses for a Run
// key. 32-bit/WOW6432Node entries use Run32; native entries use Run.
func expectedApprovedKey(key string) string {
	if isWOWRunKey(key) {
		return approvedRun32Key
	}
	return approvedRunKey
}

func normalizeApprovedKey(key string) (string, bool) {
	trimmed := strings.Trim(key, `\`)
	if strings.EqualFold(trimmed, strings.Trim(approvedRunKey, `\`)) {
		return approvedRunKey, true
	}
	if strings.EqualFold(trimmed, strings.Trim(approvedRun32Key, `\`)) {
		return approvedRun32Key, true
	}
	return "", false
}

func isWritableValueType(valueType uint32) bool {
	switch valueType {
	case regTypeString, regTypeExpandString, regTypeBinary, regTypeDWORD, regTypeMultiString, regTypeQWORD:
		return true
	default:
		return false
	}
}

func isRegistryNotExist(err error) bool {
	return errors.Is(err, winreg.ErrNotExist)
}

func scopeLabel(requiresAdmin bool) string {
	if requiresAdmin {
		return "系统"
	}
	return "用户"
}

func logResult(env *maintenance.Env, path, result, reason string) {
	if env != nil && env.Logger != nil {
		env.Logger.LogClean(moduleID, path, 0, result, reason)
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

func setReportBackup(report *maintenance.Report, id string) {
	if report.BackupID == "" && id != "" {
		report.BackupID = id
	}
}
