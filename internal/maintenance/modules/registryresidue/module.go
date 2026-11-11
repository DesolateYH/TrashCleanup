// Package registryresidue detects and removes two high-confidence kinds of
// registry residue: uninstall entries whose target application is gone and
// App Paths entries whose executable or search path no longer exists. Removal
// always writes a JSON backup first and restore only accepts targets that are
// still inside the module's own Uninstall or App Paths roots.
package registryresidue

import (
	"fmt"
	"strconv"
	"strings"

	winreg "golang.org/x/sys/windows/registry"

	"trashcleanup/internal/maintenance"
)

const (
	moduleID    = "registry.residue"
	actionClean = "clean"

	kindUninstall = "uninstall"
	kindAppPath   = "appPath"

	manifestKindKey   = "registryKey"
	manifestKindValue = "registryValue"

	reasonUninstallTargetMissing = "uninstall_target_missing"
	reasonMSIProductMissing      = "msi_product_missing"
	reasonAppPathDefaultMissing  = "app_path_default_missing"
	reasonAppPathPathMissing     = "app_path_path_missing"

	reasonUnknownItem   = "unknown_item"
	reasonRequiresAdmin = "requires_admin"
	reasonBackupFailed  = "backup_failed"
	reasonItemNotFound  = "item_not_found"
	reasonInternalError = "internal_error"

	stateReady = "ready"

	// maxKeyDepth bounds recursive backup/restore work so a malformed or
	// unexpectedly deep registry tree cannot exhaust the stack.
	maxKeyDepth = 64
)

const (
	uninstallKey    = `Software\Microsoft\Windows\CurrentVersion\Uninstall`
	wowUninstallKey = `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`
	appPathKey      = `Software\Microsoft\Windows\CurrentVersion\App Paths`
	wowAppPathKey   = `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\App Paths`
)

// registryRoot is one physical registry root scanned by the module. All roots
// use the default registry view and name WOW6432Node explicitly, matching the
// rest of the maintenance modules.
type registryRoot struct {
	Kind          string
	Hive          maintenance.Hive
	View          uint32
	Key           string
	RequiresAdmin bool
	Label         string
}

// registryRoots returns every allowed Uninstall and App Paths root.
func registryRoots() []registryRoot {
	return []registryRoot{
		{kindUninstall, maintenance.HiveCurrentUser, 0, uninstallKey, false, "HKCU 卸载项"},
		{kindUninstall, maintenance.HiveLocalMachine, 0, uninstallKey, true, "HKLM 卸载项"},
		{kindUninstall, maintenance.HiveLocalMachine, 0, wowUninstallKey, true, "HKLM 32 位卸载项"},
		{kindAppPath, maintenance.HiveCurrentUser, 0, appPathKey, false, "HKCU App Paths"},
		{kindAppPath, maintenance.HiveLocalMachine, 0, appPathKey, true, "HKLM App Paths"},
		{kindAppPath, maintenance.HiveLocalMachine, 0, wowAppPathKey, true, "HKLM 32 位 App Paths"},
	}
}

// module implements maintenance.Module for registry residue.
type module struct{}

// New returns the registry residue maintenance module.
func New() maintenance.Module {
	return module{}
}

// Meta implements maintenance.Module.
func (module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupRegistry,
		Name:          "注册表残留",
		Description:   "查找失效的软件卸载项和 App Paths 项，例如卸载程序已不存在或 App Paths 指向的文件已删除。删除前会为每一项写入可恢复的 JSON 备份。",
		Risk:          maintenance.RiskHigh,
		RequiresAdmin: false,
		DefaultScan:   false,
		Actions: []maintenance.ActionSpec{
			{Name: actionClean, Label: "备份并清理注册表残留"},
		},
		SupportsBackup: true,
		Notice:         "仅处理高置信度的失效卸载项和 App Paths；HKLM 条目需要管理员权限，HKCU 条目不需要。执行前会先写入备份，备份失败时该项不会删除。",
	}
}

// scanEntry carries the registry location needed for backup, deletion, and
// restore. Item.Meta only mirrors it for display.
type scanEntry struct {
	item        maintenance.Item
	kind        string
	hive        maintenance.Hive
	view        uint32
	key         string
	value       string
	deleteValue bool
	reason      string
	displayPath string
	requiresAdm bool
}

// itemID derives a stable ID from the category and exact registry target.
func itemID(kind string, hive maintenance.Hive, view uint32, key, value string) string {
	return maintenance.StableID(
		moduleID,
		kind,
		strings.ToLower(string(hive)),
		strconv.FormatUint(uint64(view), 10),
		strings.ToLower(strings.Trim(key, `\`)),
		strings.ToLower(value),
	)
}

// keyDisplayPath renders a physical registry path for display.
func keyDisplayPath(hive maintenance.Hive, key string) string {
	return string(hive) + `\` + strings.Trim(key, `\`)
}

// valueDisplayPath renders a value path, showing the default value explicitly.
func valueDisplayPath(hive maintenance.Hive, key, value string) string {
	path := keyDisplayPath(hive, key)
	if value == "" {
		return path + `\(Default)`
	}
	return path + `\` + value
}

// reasonDetail renders the user-facing explanation stored in Item.Detail.
func reasonDetail(reason, target string) string {
	switch reason {
	case reasonUninstallTargetMissing:
		return fmt.Sprintf("卸载程序不存在：%s", target)
	case reasonMSIProductMissing:
		return fmt.Sprintf("MSI 产品未安装：%s", target)
	case reasonAppPathDefaultMissing:
		return fmt.Sprintf("App Paths 默认值指向的程序不存在：%s", target)
	case reasonAppPathPathMissing:
		return fmt.Sprintf("App Paths 的 Path 指向的位置不存在：%s", target)
	default:
		return reason
	}
}

// classifyReason maps a machine-readable reason to an item name suffix.
func metaForEntry(entry scanEntry) map[string]string {
	meta := map[string]string{
		"kind":        entry.kind,
		"hive":        string(entry.hive),
		"view":        strconv.FormatUint(uint64(entry.view), 10),
		"key":         entry.key,
		"reason":      entry.reason,
		"displayPath": entry.displayPath,
		"scope":       scopeLabel(entry.requiresAdm),
	}
	if entry.kind == kindAppPath {
		meta["value"] = entry.value
	}
	return meta
}

func scopeLabel(requiresAdmin bool) string {
	if requiresAdmin {
		return "系统"
	}
	return "用户"
}

// isWritableValueType reports whether the module can restore a registry value
// type exactly through SetRegValue. Unsupported types make the key backup fail
// so the item is not deleted.
func isWritableValueType(valueType uint32) bool {
	switch valueType {
	case winreg.SZ, winreg.EXPAND_SZ, winreg.MULTI_SZ, winreg.DWORD, winreg.QWORD, winreg.BINARY:
		return true
	default:
		return false
	}
}

func logResult(env *maintenance.Env, path, result, reason string) {
	if env != nil && env.Logger != nil {
		env.Logger.LogClean(moduleID, path, 0, result, reason)
	}
}

func emitProgress(progress func(maintenance.Progress), name string, items int64, message string) {
	if progress == nil {
		return
	}
	progress(maintenance.Progress{
		ScannedItems: items,
		CurrentItem:  name,
		Message:      message,
	})
}

func setReportBackup(report *maintenance.Report, id string) {
	if report.BackupID == "" && id != "" {
		report.BackupID = id
	}
}
