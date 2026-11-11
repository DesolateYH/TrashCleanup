// Package componentstore cleans the Windows component store (WinSxS) with the
// official DISM commands. It never deletes WinSxS contents directly; DISM only
// removes component versions that Windows considers reclaimable.
package componentstore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"trashcleanup/internal/maintenance"
)

const (
	moduleID    = "system.componentstore"
	actionClean = "clean"

	// optionResetBase enables DISM's /ResetBase switch. It defaults to false
	// because it makes every installed update permanently uninstallable.
	optionResetBase = "resetBase"

	dismExe = "dism.exe"

	// scanTimeout bounds /AnalyzeComponentStore. Analysis is read-only but can
	// take several minutes on a large component store.
	scanTimeout = 10 * time.Minute

	// executeTimeout bounds /StartComponentCleanup. The design allows DISM to
	// run for more than 20 minutes, so the module uses a 60 minute cap.
	executeTimeout = 60 * time.Minute

	// failureOutputLines is how many trailing output lines a failure message
	// keeps. DISM can emit hundreds of progress lines; the UI only needs the
	// end of the output where the actual error is.
	failureOutputLines = 8

	zeroFreedWarning = "DISM 不会报告精确释放的空间，本次未统计释放字节数；可重新扫描组件存储查看清理后的大小。"
	resetBaseWarning = "已使用 /ResetBase 重置组件存储基线，之后将无法卸载已安装的 Windows 更新。"
	rebootWarning    = "DISM 要求重启 Windows 后才能完成组件存储清理。"

	cleanupRestoreHint   = "组件存储清理无法撤销；已清理的组件如需恢复，请通过 Windows Update 重新安装。"
	resetBaseRestoreHint = "组件存储清理无法撤销；使用 /ResetBase 后，已安装的 Windows 更新将无法卸载。"
)

// DISM field labels from /AnalyzeComponentStore /English, lower-cased and
// whitespace-normalized for lookup.
const (
	fieldActualSize    = "actual size of component store"
	fieldShared        = "shared with windows"
	fieldBackups       = "backups and disabled features"
	fieldCache         = "cache and temporary data"
	fieldReclaimable   = "number of reclaimable packages"
	fieldCleanupAdvice = "component store cleanup recommended"
)

// module implements maintenance.Module for the Windows component store.
type module struct{}

// New returns the component store maintenance module.
func New() maintenance.Module {
	return module{}
}

// Meta implements maintenance.Module.
//
// Meta.Risk is static in the maintenance contract and the service has no
// per-option risk, so the module advertises medium risk. The high-risk
// consequence of /ResetBase is surfaced in Notice, the option's RiskNote,
// Preview and the execution report instead.
func (module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupSystem,
		Name:          "组件存储（WinSxS）",
		Description:   "使用系统自带的 DISM 分析 Windows 组件存储（WinSxS），并清理被新版本替代的组件备份以回收空间；不会直接删除 WinSxS 目录内容。",
		Risk:          maintenance.RiskMedium,
		RequiresAdmin: true,
		DefaultScan:   false,
		Actions: []maintenance.ActionSpec{
			{
				Name:  actionClean,
				Label: "清理组件存储",
				Options: []maintenance.OptionSpec{{
					Key:      optionResetBase,
					Label:    "重置组件存储基线（/ResetBase）",
					Type:     maintenance.OptionBool,
					Default:  "false",
					RiskNote: "重置组件存储基线后，已安装的 Windows 更新将无法卸载；该选项默认关闭且不可撤销。",
				}},
			},
		},
		SupportsBackup: false,
		Notice:         "组件存储清理无法撤销；启用 /ResetBase 后将无法卸载已安装的 Windows 更新。DISM 执行可能持续 20 分钟以上，期间请勿关闭应用。",
	}
}

// Scan runs DISM /AnalyzeComponentStore and reports one item with the actual
// component store size. A missing or malformed "Actual Size" field is returned
// as an error instead of a fabricated size.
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
		return result, errors.New("组件存储: Env 不能为空")
	}
	result.Available = true
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if env.Runner == nil {
		failure := errors.New("组件存储: 命令执行器未配置")
		result.Errors = append(result.Errors, failure.Error())
		return result, failure
	}

	emitIndeterminate(progress, "正在分析组件存储，DISM 可能持续数分钟…")
	out, err := env.Runner.Run(ctx, maintenance.Command{
		Exe:     dismExe,
		Args:    analyzeArgs(),
		Timeout: scanTimeout,
	})
	if err != nil {
		failure := commandFailure("分析组件存储失败", out, err)
		result.Errors = append(result.Errors, failure.Error())
		return result, failure
	}

	parsed, parseErr := parseAnalyzeOutput(out.Stdout)
	if parseErr != nil {
		failure := parseFailure(parseErr, out.Stdout)
		result.Errors = append(result.Errors, failure.Error())
		return result, failure
	}

	item := buildItem(parsed, env)
	result.Items = append(result.Items, item)
	result.Bytes = item.Bytes
	result.ItemCount = 1
	logResult(env, item.Path, "scanned", "")
	emitProgress(progress, item.Name, result.ItemCount, result.Bytes)
	return result, nil
}

// Execute runs DISM /StartComponentCleanup for the scanned component store
// item. /ResetBase is appended only when the caller explicitly passes
// Options["resetBase"]=="true". The module offers no additional cancellation:
// execution is bounded by executeTimeout and the service context.
func (m module) Execute(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest, progress func(maintenance.Progress)) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID:    moduleID,
		Action:      actionClean,
		Warnings:    []string{},
		Skipped:     []maintenance.SkippedItem{},
		Errors:      []string{},
		RestoreHint: cleanupRestoreHint,
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	if err := validateRequest(env, req); err != nil {
		return report, err
	}
	resetBase, err := parseOptions(req.Options)
	if err != nil {
		report.Errors = append(report.Errors, err.Error())
		return report, err
	}
	if !env.IsAdmin {
		report.Errors = append(report.Errors, "需要管理员权限")
		return report, errors.New("组件存储: 需要管理员权限")
	}
	if env.Runner == nil {
		report.Errors = append(report.Errors, "命令执行器未配置")
		return report, errors.New("组件存储: 命令执行器未配置")
	}

	matched, skipped := matchItems(req.ItemIDs)
	report.Skipped = append(report.Skipped, skipped...)
	if !matched {
		report.Errors = append(report.Errors, "未选择有效的组件存储条目")
		return report, errors.New("组件存储: 请求不包含本次扫描的条目")
	}

	path := itemPath(env)
	emitIndeterminate(progress, "正在清理组件存储，DISM 可能持续 20 分钟以上…")
	out, runErr := env.Runner.Run(ctx, maintenance.Command{
		Exe:     dismExe,
		Args:    cleanupArgs(resetBase),
		Timeout: executeTimeout,
	})
	if runErr != nil {
		// DISM uses 3010 (ERROR_SUCCESS_REBOOT_REQUIRED) to mean "completed,
		// reboot to finish". It is a success, not a cleanup failure.
		if out.ExitCode != 3010 {
			failure := commandFailure("清理组件存储失败", out, runErr)
			report.Errors = append(report.Errors, failure.Error())
			logResult(env, path, "failed", failure.Error())
			return report, failure
		}
		report.RebootRequired = true
		report.Warnings = append(report.Warnings, rebootWarning)
	}

	report.Affected = 1
	report.FreedBytes = 0
	report.Warnings = append(report.Warnings, zeroFreedWarning)
	if resetBase {
		report.Warnings = append(report.Warnings, resetBaseWarning)
		report.RestoreHint = resetBaseRestoreHint
	}
	logResult(env, path, "cleaned", "")
	emitProgress(progress, "组件存储（WinSxS）", 1, 0)
	return report, nil
}

// Preview shows the exact DISM command and the /ResetBase warning without
// running anything.
func (m module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if err := validateRequest(env, req); err != nil {
		return "", err
	}
	resetBase, err := parseOptions(req.Options)
	if err != nil {
		return "", err
	}
	matched, _ := matchItems(req.ItemIDs)
	if !matched {
		return "", errors.New("组件存储: 请求不包含本次扫描的条目")
	}

	lines := []string{
		"将执行以下 DISM 命令清理组件存储：",
		formatCommand(dismExe, cleanupArgs(resetBase)),
		"",
		"组件存储清理不可撤销，但不会删除整个 WinSxS 目录，系统运行所需的组件会被保留。",
	}
	if resetBase {
		lines = append(lines,
			"已启用 /ResetBase：清理后会重置组件存储基线，之后将无法卸载任何已安装的 Windows 更新。",
			"该选项不可撤销，请确认不再需要卸载现有更新。",
		)
	} else {
		lines = append(lines, "未启用 /ResetBase：已安装的 Windows 更新仍可卸载。")
	}
	lines = append(lines, "DISM 不报告精确释放的空间，执行后可能显示释放 0 字节；执行可能持续 20 分钟以上，期间请勿关闭应用。")
	return strings.Join(lines, "\n"), nil
}

// analyzeResult is the parsed subset of DISM /AnalyzeComponentStore output.
type analyzeResult struct {
	ActualText             string
	ActualBytes            int64
	SharedText             string
	BackupsText            string
	CacheText              string
	ReclaimablePackages    int
	HasReclaimablePackages bool
	CleanupRecommended     string
}

// parseAnalyzeOutput extracts the component store fields from English DISM
// output. Only the actual size is required; the remaining fields are optional
// so a slightly different DISM version does not fail the whole scan.
func parseAnalyzeOutput(stdout string) (analyzeResult, error) {
	fields := parseFields(stdout)

	actualText := fields[fieldActualSize]
	if actualText == "" {
		return analyzeResult{}, errors.New("未找到“Actual Size of Component Store”字段")
	}
	actualBytes, err := parseSize(actualText)
	if err != nil {
		return analyzeResult{}, fmt.Errorf("无法解析组件存储实际大小 %q: %w", actualText, err)
	}

	result := analyzeResult{
		ActualText:  actualText,
		ActualBytes: actualBytes,
		SharedText:  fields[fieldShared],
		BackupsText: fields[fieldBackups],
		CacheText:   fields[fieldCache],
	}
	if raw := fields[fieldReclaimable]; raw != "" {
		count, err := strconv.Atoi(strings.ReplaceAll(raw, ",", ""))
		if err != nil {
			return analyzeResult{}, fmt.Errorf("无法解析可回收包数量 %q: %w", raw, err)
		}
		result.ReclaimablePackages = count
		result.HasReclaimablePackages = true
	}
	if raw := fields[fieldCleanupAdvice]; raw != "" {
		result.CleanupRecommended = normalizeYesNo(raw)
	}
	return result, nil
}

// parseFields maps normalized labels to their values. The first occurrence of
// a label wins, matching DISM's summary-first output.
func parseFields(stdout string) map[string]string {
	fields := map[string]string{}
	for _, line := range strings.Split(stdout, "\n") {
		name, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		key := normalizeLabel(name)
		if key == "" {
			continue
		}
		if _, exists := fields[key]; exists {
			continue
		}
		fields[key] = strings.TrimSpace(value)
	}
	return fields
}

func normalizeLabel(name string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(name))), " ")
}

func normalizeYesNo(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yes":
		return "Yes"
	case "no":
		return "No"
	default:
		return strings.TrimSpace(raw)
	}
}

var sizePattern = regexp.MustCompile(`(?i)^([0-9][0-9,]*(?:\.[0-9]+)?)\s*(B|KB|MB|GB|TB|PB)$`)

// parseSize converts a DISM size such as "8.42 GB" to bytes. DISM /English
// always uses a decimal point and binary unit suffixes.
func parseSize(raw string) (int64, error) {
	match := sizePattern.FindStringSubmatch(strings.TrimSpace(raw))
	if match == nil {
		return 0, fmt.Errorf("无法识别的大小格式 %q", raw)
	}
	value, err := strconv.ParseFloat(strings.ReplaceAll(match[1], ",", ""), 64)
	if err != nil {
		return 0, fmt.Errorf("无法识别的大小格式 %q: %w", raw, err)
	}
	var multiplier float64
	switch strings.ToUpper(match[2]) {
	case "B":
		multiplier = 1
	case "KB":
		multiplier = 1024
	case "MB":
		multiplier = 1024 * 1024
	case "GB":
		multiplier = 1024 * 1024 * 1024
	case "TB":
		multiplier = 1024 * 1024 * 1024 * 1024
	case "PB":
		multiplier = 1024 * 1024 * 1024 * 1024 * 1024
	}
	return int64(math.Round(value * multiplier)), nil
}

// buildItem turns the analyzed component store into the single scan item.
func buildItem(parsed analyzeResult, env *maintenance.Env) maintenance.Item {
	parts := []string{"实际大小 " + parsed.ActualText}
	if parsed.SharedText != "" {
		parts = append(parts, "与 Windows 共享 "+parsed.SharedText)
	}
	if parsed.BackupsText != "" {
		parts = append(parts, "备份和禁用功能 "+parsed.BackupsText)
	}
	if parsed.CacheText != "" {
		parts = append(parts, "缓存和临时数据 "+parsed.CacheText)
	}
	if parsed.HasReclaimablePackages {
		parts = append(parts, fmt.Sprintf("可回收包 %d 个", parsed.ReclaimablePackages))
	}
	if parsed.CleanupRecommended != "" {
		parts = append(parts, "DISM 建议清理："+yesNoChinese(parsed.CleanupRecommended))
	}

	meta := map[string]string{
		"actualSize":  parsed.ActualText,
		"actualBytes": strconv.FormatInt(parsed.ActualBytes, 10),
	}
	if parsed.SharedText != "" {
		meta["sharedWithWindows"] = parsed.SharedText
	}
	if parsed.BackupsText != "" {
		meta["backupsAndDisabled"] = parsed.BackupsText
	}
	if parsed.CacheText != "" {
		meta["cacheAndTemporaryData"] = parsed.CacheText
	}
	if parsed.HasReclaimablePackages {
		meta["reclaimablePackages"] = strconv.Itoa(parsed.ReclaimablePackages)
	}
	if parsed.CleanupRecommended != "" {
		meta["cleanupRecommended"] = parsed.CleanupRecommended
	}

	return maintenance.Item{
		ID:                itemID(),
		Name:              "组件存储（WinSxS）",
		Detail:            "组件存储（WinSxS）：" + strings.Join(parts, "；") + "。DISM 只删除可回收的组件版本，不会删除整个 WinSxS 目录。",
		Path:              itemPath(env),
		Bytes:             parsed.ActualBytes,
		Risk:              maintenance.RiskMedium,
		RequiresAdmin:     true,
		State:             "ready",
		SelectedByDefault: false,
		Meta:              meta,
	}
}

func yesNoChinese(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yes":
		return "是"
	case "no":
		return "否"
	default:
		return raw
	}
}

// itemID is fixed: the component store is a single system object, so its ID
// must not depend on its measured size.
func itemID() string {
	return maintenance.StableID(moduleID, "componentstore")
}

func itemPath(env *maintenance.Env) string {
	if env != nil {
		if dir := strings.TrimSpace(env.Paths.WindowsDir); dir != "" {
			return filepath.Join(dir, "WinSxS")
		}
	}
	return `%SystemRoot%\WinSxS`
}

func analyzeArgs() []string {
	return []string{"/Online", "/Cleanup-Image", "/AnalyzeComponentStore", "/English"}
}

func cleanupArgs(resetBase bool) []string {
	args := []string{"/Online", "/Cleanup-Image", "/StartComponentCleanup", "/English"}
	if resetBase {
		args = append(args, "/ResetBase")
	}
	return args
}

// parseOptions accepts only the declared resetBase option. The brief defines
// that /ResetBase is appended only for the literal value "true"; other
// non-empty values are rejected rather than silently treated as false.
func parseOptions(options map[string]string) (bool, error) {
	for key := range options {
		if key != optionResetBase {
			return false, fmt.Errorf("组件存储: 不支持选项 %q", key)
		}
	}
	switch options[optionResetBase] {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, fmt.Errorf("组件存储: 选项 %q 必须是 true 或 false，实际 %q", optionResetBase, options[optionResetBase])
	}
}

func matchItems(ids []string) (bool, []maintenance.SkippedItem) {
	expected := itemID()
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

func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) error {
	if env == nil {
		return errors.New("组件存储: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return fmt.Errorf("组件存储: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionClean {
		return fmt.Errorf("组件存储: 不支持动作 %q", req.Action)
	}
	return nil
}

func formatCommand(exe string, args []string) string {
	parts := append([]string{exe}, args...)
	return strings.Join(parts, " ")
}

// tailLines keeps the last limit lines of text, normalizing line endings.
func tailLines(text string, limit int) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" || limit <= 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func commandFailure(prefix string, out maintenance.CommandOutput, err error) error {
	detail := strings.TrimSpace(out.Stderr)
	if detail == "" {
		detail = strings.TrimSpace(out.Stdout)
	}
	if detail == "" {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return fmt.Errorf("%s: %w（输出末尾：%s）", prefix, err, tailLines(detail, failureOutputLines))
}

func parseFailure(parseErr error, stdout string) error {
	message := fmt.Sprintf("组件存储: 无法解析 DISM 分析输出: %v；请确认 DISM 可用并以管理员身份运行。", parseErr)
	if detail := tailLines(stdout, failureOutputLines); detail != "" {
		message += " 输出末尾：" + detail
	}
	return errors.New(message)
}

func logResult(env *maintenance.Env, path, result, reason string) {
	if env != nil && env.Logger != nil {
		env.Logger.LogClean(moduleID, path, 0, result, reason)
	}
}

func emitIndeterminate(progress func(maintenance.Progress), message string) {
	if progress == nil {
		return
	}
	progress(maintenance.Progress{
		CurrentItem:   "组件存储（WinSxS）",
		Message:       message,
		Indeterminate: true,
	})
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
