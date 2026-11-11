// Package restorepoints deletes individual Windows system restore points. It
// only removes the restore points the user selected; the system restore
// configuration itself is left untouched.
package restorepoints

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"trashcleanup/internal/maintenance"
)

const (
	moduleID    = "system.restorepoints"
	actionClean = "clean"

	// scanTimeout bounds the CIM query; enumerating restore points is quick,
	// so a stuck PowerShell must not block the whole maintenance run.
	scanTimeout = 2 * time.Minute

	// scanScript reads the restore points through CIM. ConvertTo-Json emits a
	// single object for one restore point and an array for several.
	// -ErrorAction Stop turns CIM access/query failures into a non-zero exit so
	// they cannot be mistaken for "no restore points".
	scanScript = "Get-CimInstance -Namespace root/default -ClassName SystemRestore -ErrorAction Stop | Select-Object SequenceNumber,Description,CreationTime,RestorePointType | ConvertTo-Json -Compress"

	// restoreHint explains why the action cannot be undone.
	restoreHint = "系统还原点删除后无法恢复；如需继续保护系统，请重新启用系统保护并创建新的还原点。"
)

// restorePoint is one SystemRestore CIM instance as emitted by ConvertTo-Json.
type restorePoint struct {
	SequenceNumber   *uint32 `json:"SequenceNumber"`
	Description      string  `json:"Description"`
	CreationTime     string  `json:"CreationTime"`
	RestorePointType *uint32 `json:"RestorePointType"`
}

// module implements maintenance.Module for Windows system restore points.
type module struct{}

// New returns the system restore points maintenance module.
func New() maintenance.Module {
	return module{}
}

// Meta implements maintenance.Module.
func (module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupSystem,
		Name:          "系统还原点",
		Description:   "列出 Windows 系统中已有的系统还原点，并按需删除所选还原点以回收其占用的空间。删除还原点不会关闭系统保护，也不会影响其他还原点。",
		Risk:          maintenance.RiskHigh,
		RequiresAdmin: true,
		DefaultScan:   false,
		Actions: []maintenance.ActionSpec{
			{Name: actionClean, Label: "删除所选系统还原点"},
		},
		SupportsBackup: false,
		Notice:         "删除还原点后无法恢复，也无法再通过系统还原回滚到这些还原点对应的状态。",
	}
}

// Scan reports one item per existing system restore point.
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
		return result, errors.New("系统还原点: Env 不能为空")
	}
	result.Available = true
	if ctx.Err() != nil {
		return result, ctx.Err()
	}

	points, err := scanRestorePoints(ctx, env)
	if err != nil {
		result.Errors = append(result.Errors, err.Error())
		return result, err
	}
	for _, point := range points {
		item := buildItem(point)
		result.Items = append(result.Items, item)
		result.ItemCount++
		logResult(env, item.Path, "scanned", "")
		emitProgress(progress, item.Name, result.ItemCount, result.Bytes)
	}
	if len(result.Items) == 0 {
		// No restore points is a normal state, not an error.
		result.Warnings = append(result.Warnings, "未发现系统还原点（可能未启用系统保护，或还原点已被删除）。")
	}
	return result, nil
}

// Execute removes the selected restore points. Only IDs that match the current
// restore point list are removed; unknown IDs are skipped.
func (m module) Execute(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest, progress func(maintenance.Progress)) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID:    moduleID,
		Action:      actionClean,
		Warnings:    []string{},
		Skipped:     []maintenance.SkippedItem{},
		Errors:      []string{},
		RestoreHint: restoreHint,
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	if err := validateRequest(env, req); err != nil {
		return report, err
	}
	if !env.IsAdmin {
		report.Errors = append(report.Errors, "需要管理员权限")
		return report, errors.New("系统还原点: 需要管理员权限")
	}
	if env.Runner == nil {
		report.Errors = append(report.Errors, "命令执行器未配置")
		return report, errors.New("系统还原点: 命令执行器未配置")
	}
	if env.RemoveRestorePoint == nil {
		report.Errors = append(report.Errors, "还原点删除接口未配置")
		return report, errors.New("系统还原点: 还原点删除接口未配置")
	}

	points, err := scanRestorePoints(ctx, env)
	if err != nil {
		report.Errors = append(report.Errors, err.Error())
		return report, err
	}
	known := make(map[string]restorePoint, len(points))
	for _, point := range points {
		known[itemID(*point.SequenceNumber, point.CreationTime)] = point
	}

	selected := make([]restorePoint, 0, len(req.ItemIDs))
	seen := make(map[string]bool, len(req.ItemIDs))
	for _, id := range req.ItemIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		point, ok := known[id]
		if !ok {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: "unknown_item"})
			continue
		}
		selected = append(selected, point)
	}
	if len(selected) == 0 {
		report.Warnings = append(report.Warnings, "请求不包含本次扫描的系统还原点。")
		return report, errors.New("系统还原点: 请求不包含本次扫描的条目")
	}

	for _, point := range selected {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		sequence := *point.SequenceNumber
		item := buildItem(point)
		if removeErr := env.RemoveRestorePoint(sequence); removeErr != nil {
			failure := fmt.Errorf("删除系统还原点 #%d 失败: %w", sequence, removeErr)
			report.Errors = append(report.Errors, failure.Error())
			logResult(env, item.Path, "failed", failure.Error())
			continue
		}
		report.Affected++
		logResult(env, item.Path, "deleted", "")
		emitProgress(progress, item.Name, report.Affected, report.FreedBytes)
	}
	if len(report.Errors) > 0 {
		return report, fmt.Errorf("系统还原点: %s", strings.Join(report.Errors, "；"))
	}
	return report, nil
}

// Preview lists the selected restore points and warns that deletion is
// irreversible without running anything.
func (m module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if env == nil {
		return "", errors.New("系统还原点: Env 不能为空")
	}
	if err := validateRequest(env, req); err != nil {
		return "", err
	}
	points, err := scanRestorePoints(ctx, env)
	if err != nil {
		return "", err
	}
	known := make(map[string]restorePoint, len(points))
	for _, point := range points {
		known[itemID(*point.SequenceNumber, point.CreationTime)] = point
	}

	seen := make(map[string]bool, len(req.ItemIDs))
	lines := []string{"将永久删除以下系统还原点："}
	matched := false
	for _, id := range req.ItemIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		point, ok := known[id]
		if !ok {
			continue
		}
		matched = true
		lines = append(lines, "- "+describePoint(point))
	}
	if !matched {
		return "", errors.New("系统还原点: 请求不包含本次扫描的条目")
	}
	lines = append(lines,
		"删除后无法恢复，系统将无法再回滚到这些还原点对应的状态。",
		"此操作只删除所选还原点，不会关闭系统保护，也不会删除其他还原点。",
	)
	return strings.Join(lines, "\n"), nil
}

// scanRestorePoints runs the CIM query and parses its JSON output.
func scanRestorePoints(ctx context.Context, env *maintenance.Env) ([]restorePoint, error) {
	if env.Runner == nil {
		return nil, errors.New("系统还原点: 命令执行器未配置")
	}
	out, err := env.Runner.Run(ctx, maintenance.Command{
		Exe:     "powershell.exe",
		Args:    []string{"-NoProfile", "-NonInteractive", "-Command", scanScript},
		Timeout: scanTimeout,
	})
	if err != nil {
		return nil, commandFailure(out, err)
	}
	// PowerShell/CIM may report a non-terminating error on stderr while still
	// exiting zero. Treat it as a failure rather than as "no restore points".
	if stderr := strings.TrimSpace(out.Stderr); stderr != "" {
		return nil, fmt.Errorf("查询系统还原点失败: %s", stderr)
	}
	return parseRestorePoints(out.Stdout)
}

// parseRestorePoints accepts the empty output produced when no restore point
// exists, a single JSON object, or a JSON array.
func parseRestorePoints(stdout string) ([]restorePoint, error) {
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}

	var points []restorePoint
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &points); err != nil {
			return nil, fmt.Errorf("解析系统还原点列表失败: %w", err)
		}
	} else {
		var single restorePoint
		if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
			return nil, fmt.Errorf("解析系统还原点失败: %w", err)
		}
		points = []restorePoint{single}
	}

	valid := make([]restorePoint, 0, len(points))
	for _, point := range points {
		if point.SequenceNumber == nil {
			continue
		}
		valid = append(valid, point)
	}
	// Show the newest restore point first for a stable, predictable list.
	sort.SliceStable(valid, func(i, j int) bool {
		return *valid[i].SequenceNumber > *valid[j].SequenceNumber
	})
	return valid, nil
}

// buildItem converts a restore point into a maintenance item.
func buildItem(point restorePoint) maintenance.Item {
	sequence := *point.SequenceNumber
	description := strings.TrimSpace(point.Description)
	if description == "" {
		description = fmt.Sprintf("还原点 #%d", sequence)
	}
	meta := map[string]string{
		"sequence":     strconv.FormatUint(uint64(sequence), 10),
		"description":  point.Description,
		"creationTime": point.CreationTime,
	}
	if point.RestorePointType != nil {
		meta["restorePointType"] = strconv.FormatUint(uint64(*point.RestorePointType), 10)
	}
	return maintenance.Item{
		ID:                itemID(sequence, point.CreationTime),
		Name:              description,
		Detail:            describePoint(point),
		Path:              pathForSequence(sequence),
		Risk:              maintenance.RiskHigh,
		RequiresAdmin:     true,
		State:             "ready",
		SelectedByDefault: false,
		Meta:              meta,
	}
}

// describePoint is the human-readable sequence/description line shared by the
// item detail and the preview.
func describePoint(point restorePoint) string {
	sequence := *point.SequenceNumber
	description := strings.TrimSpace(point.Description)
	if description == "" {
		description = "无描述"
	}
	detail := fmt.Sprintf("#%d %s", sequence, description)
	if createdAt := formatCreationTime(point.CreationTime); createdAt != "" {
		detail += fmt.Sprintf("（创建于 %s）", createdAt)
	}
	return detail
}

// wcfDatePattern matches the WCF JSON date shape some PowerShell versions use
// for CIM DateTime values, e.g. /Date(1741096376000)/ or with a timezone
// suffix such as /Date(1741096376000+0800)/.
var wcfDatePattern = regexp.MustCompile(`^/Date\((-?\d+)([+-]\d{4})?\)/$`)

// formatCreationTime renders a restore point timestamp for humans. WCF JSON
// dates are converted to local time; ISO-8601 strings and unknown values are
// returned unchanged.
func formatCreationTime(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	match := wcfDatePattern.FindStringSubmatch(value)
	if match == nil {
		return value
	}
	millis, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil {
		return value
	}
	return time.UnixMilli(millis).Local().Format("2006-01-02 15:04:05")
}

// itemID derives the stable ID of a restore point from its sequence number and
// creation time. Sequence numbers can be recycled by Windows, so the creation
// time keeps a stale ID from resolving to a different newer restore point.
func itemID(sequence uint32, creationTime string) string {
	return maintenance.StableID(
		moduleID,
		"restorepoint",
		strconv.FormatUint(uint64(sequence), 10),
		strings.TrimSpace(creationTime),
	)
}

func pathForSequence(sequence uint32) string {
	return fmt.Sprintf("SystemRestore[SequenceNumber=%d]", sequence)
}

// validateRequest checks the module and action. It does not require admin so
// that Preview can run before elevation; Execute enforces it explicitly.
func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) error {
	if env == nil {
		return errors.New("系统还原点: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return fmt.Errorf("系统还原点: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionClean {
		return fmt.Errorf("系统还原点: 不支持动作 %q", req.Action)
	}
	return nil
}

func commandFailure(out maintenance.CommandOutput, err error) error {
	detail := strings.TrimSpace(out.Stderr)
	if detail == "" {
		detail = strings.TrimSpace(out.Stdout)
	}
	if detail != "" {
		return fmt.Errorf("查询系统还原点失败: %w（输出：%s）", err, detail)
	}
	return fmt.Errorf("查询系统还原点失败: %w", err)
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
