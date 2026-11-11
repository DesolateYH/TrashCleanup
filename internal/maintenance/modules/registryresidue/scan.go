package registryresidue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	winreg "golang.org/x/sys/windows/registry"

	"trashcleanup/internal/maintenance"
)

// maxScanItems caps a single module result so a machine with an unusually
// damaged registry cannot flood the UI.
const maxScanItems = 2000

// Scan reports broken uninstall entries and broken App Paths entries.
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
		return result, errors.New("注册表残留: Env 不能为空")
	}
	if env.Registry == nil {
		return result, errors.New("注册表残留: 注册表访问未配置")
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	result.Available = true

	entries, warnings, errs, err := scanEntries(ctx, env)
	result.Warnings = append(result.Warnings, warnings...)
	result.Errors = append(result.Errors, errs...)
	if err != nil {
		return result, err
	}
	for _, entry := range entries {
		result.Items = append(result.Items, entry.item)
		result.ItemCount++
		result.Bytes += entry.item.Bytes
		logResult(env, entry.item.Path, "scanned", entry.reason)
		emitProgress(progress, entry.item.Name, result.ItemCount, "正在扫描注册表残留")
	}
	return result, nil
}

// scanEntries enumerates only the module's allowed roots. Read failures are
// warnings: one unreadable root must not hide results from the others.
func scanEntries(ctx context.Context, env *maintenance.Env) ([]scanEntry, []string, []string, error) {
	if env == nil {
		return nil, nil, nil, errors.New("注册表残留: Env 不能为空")
	}
	if env.Registry == nil {
		return nil, nil, nil, errors.New("注册表残留: 注册表访问未配置")
	}

	warnings := []string{}
	errs := []string{}
	entries := []scanEntry{}
	for _, root := range registryRoots() {
		if err := ctx.Err(); err != nil {
			return nil, warnings, errs, err
		}
		subkeys, err := env.Registry.SubKeys(root.Hive, root.View, root.Key)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("读取 %s 失败: %v", root.Label, err))
			continue
		}
		for _, name := range subkeys {
			if err := ctx.Err(); err != nil {
				return nil, warnings, errs, err
			}
			key := root.Key + `\` + name
			values, err := env.Registry.Values(root.Hive, root.View, key)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("读取 %s 下的 %q 失败: %v", root.Label, name, err))
				continue
			}
			switch root.Kind {
			case kindUninstall:
				entry, warning := scanUninstallEntry(env, root, key, values)
				if warning != "" {
					warnings = append(warnings, warning)
				}
				if entry != nil {
					entries = append(entries, *entry)
				}
			case kindAppPath:
				appEntries, appWarnings := scanAppPathEntries(root, name, key, values)
				warnings = append(warnings, appWarnings...)
				entries = append(entries, appEntries...)
			}
		}
	}

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].kind != entries[j].kind {
			return entries[i].kind < entries[j].kind
		}
		left := strings.ToLower(entries[i].item.Name)
		right := strings.ToLower(entries[j].item.Name)
		if left != right {
			return left < right
		}
		return entries[i].item.ID < entries[j].item.ID
	})
	if len(entries) > maxScanItems {
		entries = entries[:maxScanItems]
		warnings = append(warnings, fmt.Sprintf("扫描结果超过 %d 项，仅显示前 %d 项。", maxScanItems, maxScanItems))
	}
	return entries, warnings, errs, nil
}

// scanUninstallEntry evaluates a single Uninstall subkey. A nil entry with an
// empty warning means the entry is legitimate or intentionally ignored.
func scanUninstallEntry(env *maintenance.Env, root registryRoot, key string, values []maintenance.RegValue) (*scanEntry, string) {
	displayName := strings.TrimSpace(stringValue(values, "DisplayName"))
	if displayName == "" {
		return nil, ""
	}
	if flagIsOne(values, "SystemComponent") {
		return nil, ""
	}
	if strings.TrimSpace(stringValue(values, "ParentKeyName")) != "" {
		return nil, ""
	}
	if strings.EqualFold(strings.TrimSpace(stringValue(values, "ReleaseType")), "Update") && !hasIndependentUninstall(values) {
		return nil, ""
	}

	var reason, target string
	if flagIsOne(values, "WindowsInstaller") && strings.TrimSpace(stringValue(values, "ProductCode")) != "" {
		productCode := strings.TrimSpace(stringValue(values, "ProductCode"))
		if env.MsiProductState == nil {
			return nil, fmt.Sprintf("无法检查 MSI 产品 %s：MSI 产品状态接口未配置，已跳过。", productCode)
		}
		installed, err := env.MsiProductState(productCode)
		if err != nil {
			return nil, fmt.Sprintf("检查 MSI 产品 %s 失败，已跳过: %v", productCode, err)
		}
		if installed {
			return nil, ""
		}
		reason = reasonMSIProductMissing
		target = productCode
	} else {
		uninstallString := strings.TrimSpace(stringValue(values, "UninstallString"))
		if uninstallString == "" {
			return nil, ""
		}
		exe, err := parseUninstallExecutable(uninstallString)
		if err != nil {
			return nil, fmt.Sprintf("无法解析卸载项 %q 的卸载程序: %v", displayName, err)
		}
		exists, err := targetExists(exe)
		if err != nil {
			return nil, fmt.Sprintf("检查卸载程序 %q 失败，已跳过: %v", exe, err)
		}
		if exists {
			return nil, ""
		}
		if strings.TrimSpace(stringValue(values, "InstallLocation")) != "" {
			return nil, ""
		}
		reason = reasonUninstallTargetMissing
		target = exe
	}

	displayPath := keyDisplayPath(root.Hive, key)
	entry := &scanEntry{
		item: maintenance.Item{
			ID:                itemID(kindUninstall, root.Hive, root.View, key, ""),
			Name:              displayName,
			Detail:            reasonDetail(reason, target),
			Path:              displayPath,
			Risk:              maintenance.RiskHigh,
			RequiresAdmin:     root.RequiresAdmin,
			State:             stateReady,
			SelectedByDefault: false,
		},
		kind:        kindUninstall,
		hive:        root.Hive,
		view:        root.View,
		key:         key,
		reason:      reason,
		displayPath: displayPath,
		requiresAdm: root.RequiresAdmin,
	}
	entry.item.Meta = metaForEntry(*entry)
	entry.item.Meta["displayName"] = displayName
	entry.item.Meta["target"] = target
	if reason == reasonMSIProductMissing {
		entry.item.Meta["productCode"] = target
	}
	return entry, ""
}

// scanAppPathEntries evaluates the default value and Path value of one App
// Paths subkey. Each invalid value is a separate item so the module deletes
// exactly the value it scanned.
func scanAppPathEntries(root registryRoot, childName, key string, values []maintenance.RegValue) ([]scanEntry, []string) {
	warnings := []string{}
	entries := []scanEntry{}

	check := func(valueName, reason string) {
		value, ok := valueByName(values, valueName)
		if !ok {
			return
		}
		raw := strings.TrimSpace(stringValue([]maintenance.RegValue{value}, value.Name))
		if raw == "" {
			if value.Type != winreg.SZ && value.Type != winreg.EXPAND_SZ {
				warnings = append(warnings, fmt.Sprintf("App Paths 条目 %q 的值 %q 类型不受支持，已跳过。", childName, valueLabel(valueName)))
			}
			return
		}
		targets, err := expandAppPathTargets(valueName, raw)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("App Paths 条目 %q 的值 %q 无法展开，已跳过: %v", childName, valueLabel(valueName), err))
			return
		}
		// Path may contain a semicolon-separated search path. One existing
		// directory is enough to make the entry usable; only flag it when every
		// listed location is missing.
		anyExists := false
		for _, target := range targets {
			exists, err := targetExists(target)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("检查 App Paths 条目 %q 失败，已跳过: %v", childName, err))
				return
			}
			if exists {
				anyExists = true
			}
		}
		if anyExists {
			return
		}
		target := strings.Join(targets, "; ")
		displayPath := valueDisplayPath(root.Hive, key, valueName)
		entry := scanEntry{
			item: maintenance.Item{
				ID:                itemID(kindAppPath, root.Hive, root.View, key, valueName),
				Name:              childName,
				Detail:            reasonDetail(reason, target),
				Path:              displayPath,
				Risk:              maintenance.RiskHigh,
				RequiresAdmin:     root.RequiresAdmin,
				State:             stateReady,
				SelectedByDefault: false,
			},
			kind:        kindAppPath,
			hive:        root.Hive,
			view:        root.View,
			key:         key,
			value:       valueName,
			deleteValue: true,
			reason:      reason,
			displayPath: displayPath,
			requiresAdm: root.RequiresAdmin,
		}
		entry.item.Meta = metaForEntry(entry)
		entry.item.Meta["target"] = target
		entries = append(entries, entry)
	}

	check("", reasonAppPathDefaultMissing)
	check("Path", reasonAppPathPathMissing)
	return entries, warnings
}

func valueLabel(name string) string {
	if name == "" {
		return "(Default)"
	}
	return name
}

// valueByName finds a value by its case-insensitive name.
func valueByName(values []maintenance.RegValue, name string) (maintenance.RegValue, bool) {
	for _, value := range values {
		if strings.EqualFold(value.Name, name) {
			return value, true
		}
	}
	return maintenance.RegValue{}, false
}

// stringValue decodes a string-like value. Empty means absent or unsupported.
func stringValue(values []maintenance.RegValue, name string) string {
	value, ok := valueByName(values, name)
	if !ok {
		return ""
	}
	switch value.Type {
	case winreg.SZ, winreg.EXPAND_SZ:
		return value.String
	case winreg.MULTI_SZ:
		return strings.Join(value.MultiString, " ")
	default:
		return ""
	}
}

// flagIsOne accepts the DWORD and string forms Windows uses for boolean
// registry flags.
func flagIsOne(values []maintenance.RegValue, name string) bool {
	value, ok := valueByName(values, name)
	if !ok {
		return false
	}
	switch value.Type {
	case winreg.DWORD:
		return value.DWORD == 1
	case winreg.QWORD:
		return value.QWORD == 1
	case winreg.SZ, winreg.EXPAND_SZ:
		return strings.TrimSpace(value.String) == "1"
	default:
		return false
	}
}

// hasIndependentUninstall reports whether an update entry carries information
// that identifies its own uninstall target.
func hasIndependentUninstall(values []maintenance.RegValue) bool {
	if strings.TrimSpace(stringValue(values, "UninstallString")) != "" {
		return true
	}
	return flagIsOne(values, "WindowsInstaller") && strings.TrimSpace(stringValue(values, "ProductCode")) != ""
}

// parseUninstallExecutable extracts the absolute executable path from an
// UninstallString. Quoted commands are parsed to the closing quote; unquoted
// commands are cut at the first ".exe" so paths containing spaces still work.
func parseUninstallExecutable(command string) (string, error) {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return "", errors.New("命令为空")
	}

	var executable string
	if strings.HasPrefix(trimmed, `"`) {
		end := strings.IndexByte(trimmed[1:], '"')
		if end < 0 {
			return "", errors.New("引号未闭合")
		}
		executable = trimmed[1 : 1+end]
	} else {
		lower := strings.ToLower(trimmed)
		if idx := strings.Index(lower, ".exe"); idx >= 0 {
			executable = trimmed[:idx+len(".exe")]
		} else if idx := strings.IndexAny(trimmed, " \t"); idx >= 0 {
			executable = trimmed[:idx]
		} else {
			executable = trimmed
		}
	}

	executable = strings.Trim(strings.TrimSpace(executable), `"`)
	if executable == "" {
		return "", errors.New("命令中没有可执行文件")
	}
	if strings.Contains(executable, "%") {
		expanded, err := expandPath(executable)
		if err != nil {
			return "", err
		}
		executable = expanded
	}
	executable = filepath.Clean(executable)
	if !filepath.IsAbs(executable) && filepath.VolumeName(executable) == "" {
		return "", fmt.Errorf("不是绝对路径: %s", executable)
	}
	return executable, nil
}

// expandPath expands Windows %VAR% references. An unresolved reference is an
// error so the caller can skip the entry instead of guessing.
func expandPath(value string) (string, error) {
	expanded, err := winreg.ExpandString(value)
	if err != nil {
		return "", err
	}
	if strings.Contains(expanded, "%") {
		return "", fmt.Errorf("无法展开环境变量: %s", value)
	}
	expanded = strings.Trim(strings.TrimSpace(expanded), `"`)
	if expanded == "" {
		return "", errors.New("展开后路径为空")
	}
	return expanded, nil
}

// expandAppPathTargets expands one App Paths value. The Path value may contain
// a semicolon-separated search path, so each component is expanded separately.
func expandAppPathTargets(valueName, raw string) ([]string, error) {
	if valueName != "Path" || !strings.Contains(raw, ";") {
		expanded, err := expandPath(raw)
		if err != nil {
			return nil, err
		}
		return []string{expanded}, nil
	}
	parts := strings.Split(raw, ";")
	targets := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		expanded, err := expandPath(part)
		if err != nil {
			return nil, err
		}
		targets = append(targets, expanded)
	}
	if len(targets) == 0 {
		return nil, errors.New("Path 为空")
	}
	return targets, nil
}

// targetExists reports whether path exists. Errors other than "not found" are
// returned so a permission problem cannot become a false positive.
func targetExists(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
