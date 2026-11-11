package restorepoints

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"trashcleanup/internal/maintenance"
	modules "trashcleanup/internal/maintenance/modules"
)

const fixtureTwoRestorePointsJSON = `[
	{"SequenceNumber":12,"Description":"手动","CreationTime":"2026-11-01T10:00:00","RestorePointType":0},
	{"SequenceNumber":9,"Description":"Windows 更新","CreationTime":"2026-10-20T08:30:00","RestorePointType":1}
]`

const fixtureOneRestorePointJSON = `{"SequenceNumber":7,"Description":"安装驱动","CreationTime":"2026-10-05T09:15:00","RestorePointType":0}`

const fixtureOneRestorePointSequenceNineJSON = `[{"SequenceNumber":9,"Description":"Windows 更新","CreationTime":"2026-10-20T08:30:00","RestorePointType":1}]`

const fixtureWCFCreationTimeJSON = `[{"SequenceNumber":5,"Description":"驱动程序安装","CreationTime":"/Date(1741096376000)/","RestorePointType":0}]`

const fixtureRecycledSequenceJSON = `[
	{"SequenceNumber":12,"Description":"新建还原点","CreationTime":"2026-11-11T12:00:00","RestorePointType":0},
	{"SequenceNumber":9,"Description":"Windows 更新","CreationTime":"2026-10-20T08:30:00","RestorePointType":1}
]`

func newRestorePointsTestEnv(t *testing.T, stdout string) (*maintenance.Env, *modules.FakeRunner, *[]uint32) {
	t.Helper()
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: stdout}}
	env := modules.NewEnv(t, runner)
	removed := &[]uint32{}
	env.RemoveRestorePoint = func(sequence uint32) error {
		*removed = append(*removed, sequence)
		return nil
	}
	return env, runner, removed
}

func scanRestorePointsForTest(t *testing.T, mod maintenance.Module, env *maintenance.Env) maintenance.ModuleResult {
	t.Helper()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatalf("Scan 返回错误: %v", err)
	}
	return result
}

func TestRestorePointsMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "system.restorepoints" || meta.Group != maintenance.GroupSystem {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if meta.Risk != maintenance.RiskHigh || !meta.RequiresAdmin || meta.DefaultScan || meta.SupportsBackup {
		t.Fatalf("unexpected flags: %+v", meta)
	}
	if len(meta.Actions) != 1 || meta.Actions[0].Name != actionClean {
		t.Fatalf("unexpected actions: %+v", meta.Actions)
	}
	if strings.TrimSpace(meta.Notice) == "" {
		t.Fatal("notice must warn about irreversible deletion")
	}
}

func TestRestorePointsModuleParseAndRemove(t *testing.T) {
	env, runner, removed := newRestorePointsTestEnv(t, fixtureTwoRestorePointsJSON)
	mod := New()

	result := scanRestorePointsForTest(t, mod, env)
	if !result.Available || len(result.Items) != 2 || result.ItemCount != 2 {
		t.Fatalf("unexpected scan result: %+v", result)
	}
	if runner.Last.Exe != "powershell.exe" {
		t.Fatalf("scan must use powershell.exe: %+v", runner.Last)
	}
	args := strings.Join(runner.Last.Args, " ")
	for _, want := range []string{
		"-NoProfile",
		"-NonInteractive",
		"Get-CimInstance -Namespace root/default -ClassName SystemRestore",
		"-ErrorAction Stop",
		"ConvertTo-Json -Compress",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("scan command missing %q: %s", want, args)
		}
	}
	if strings.Contains(strings.ToLower(args), "vssadmin") {
		t.Fatalf("scan must not use vssadmin: %s", args)
	}

	bySequence := map[string]maintenance.Item{}
	for _, item := range result.Items {
		bySequence[item.Meta["sequence"]] = item
		if item.SelectedByDefault || !item.RequiresAdmin || item.Risk != maintenance.RiskHigh {
			t.Fatalf("unexpected item flags: %+v", item)
		}
		if item.State != "ready" {
			t.Fatalf("unexpected item state: %+v", item)
		}
	}
	item12, ok := bySequence["12"]
	if !ok {
		t.Fatalf("missing sequence 12 item: %+v", result.Items)
	}
	if !strings.Contains(item12.Name, "手动") || !strings.Contains(item12.Detail, "12") {
		t.Fatalf("item must expose sequence and description: %+v", item12)
	}
	if _, ok := bySequence["9"]; !ok {
		t.Fatalf("missing sequence 9 item: %+v", result.Items)
	}

	// IDs must be stable across repeated scans of the same restore point.
	again := scanRestorePointsForTest(t, mod, env)
	ids := map[string]string{}
	for _, item := range again.Items {
		ids[item.Meta["sequence"]] = item.ID
	}
	if ids["12"] != item12.ID {
		t.Fatalf("item ID must be stable: got %q, want %q", ids["12"], item12.ID)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints", ItemIDs: []string{item12.ID}, Action: "clean",
	}, nil)
	if err != nil {
		t.Fatalf("Execute 返回错误: %v", err)
	}
	if !reflect.DeepEqual(*removed, []uint32{12}) {
		t.Fatalf("removed = %v, want [12]", *removed)
	}
	if report.Affected != 1 || len(report.Errors) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if !strings.Contains(report.RestoreHint, "无法恢复") {
		t.Fatalf("report must explain irreversibility: %+v", report)
	}
}

func TestRestorePointsIDIncludesCreationTime(t *testing.T) {
	first := itemID(12, "2026-11-01T10:00:00")
	second := itemID(12, "2026-11-02T10:00:00")
	if first == second {
		t.Fatal("recycled sequence numbers with different creation times must produce different IDs")
	}
	if first != itemID(12, "2026-11-01T10:00:00") {
		t.Fatal("item ID must be stable for the same sequence and creation time")
	}
}

func TestRestorePointsExecuteSkipsRecycledSequence(t *testing.T) {
	env, runner, removed := newRestorePointsTestEnv(t, fixtureTwoRestorePointsJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)

	var oldTwelve, nine maintenance.Item
	for _, item := range result.Items {
		switch item.Meta["sequence"] {
		case "12":
			oldTwelve = item
		case "9":
			nine = item
		}
	}
	// Windows recycles sequence 12 for a different, newer restore point.
	runner.Output = maintenance.CommandOutput{Stdout: fixtureRecycledSequenceJSON}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints",
		ItemIDs:  []string{oldTwelve.ID, nine.ID},
		Action:   "clean",
	}, nil)
	if err != nil {
		t.Fatalf("Execute 返回错误: %v", err)
	}
	if !reflect.DeepEqual(*removed, []uint32{9}) {
		t.Fatalf("a recycled sequence must not be removed through a stale ID: %v", *removed)
	}
	skipped := false
	for _, item := range report.Skipped {
		if item.ID == oldTwelve.ID && item.Reason == "unknown_item" {
			skipped = true
		}
	}
	if !skipped {
		t.Fatalf("the stale ID must be skipped: %+v", report)
	}
}

func TestRestorePointsFormatsWCFCreationTime(t *testing.T) {
	env, _, _ := newRestorePointsTestEnv(t, fixtureWCFCreationTimeJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan result: %+v", result)
	}
	item := result.Items[0]
	want := time.UnixMilli(1741096376000).Local().Format("2006-01-02 15:04:05")
	if strings.Contains(item.Detail, "/Date(") {
		t.Fatalf("detail must not show a raw WCF date: %q", item.Detail)
	}
	if !strings.Contains(item.Detail, want) {
		t.Fatalf("detail must show %q: %q", want, item.Detail)
	}
	// The raw value is kept in metadata so the stable ID does not depend on
	// the display timezone.
	if item.Meta["creationTime"] != "/Date(1741096376000)/" {
		t.Fatalf("raw creation time must be preserved in meta: %+v", item.Meta)
	}

	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints", ItemIDs: []string{item.ID}, Action: "clean",
	})
	if err != nil {
		t.Fatalf("Preview 返回错误: %v", err)
	}
	if strings.Contains(preview, "/Date(") || !strings.Contains(preview, want) {
		t.Fatalf("preview must format the WCF date:\n%s", preview)
	}
}

func TestRestorePointsScanStderrOnZeroExit(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stderr: "Access is denied."}}
	env := modules.NewEnv(t, runner)
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err == nil {
		t.Fatal("non-empty stderr on a zero exit must not be reported as no restore points")
	}
	if len(result.Errors) == 0 {
		t.Fatalf("stderr failure must be recorded: %+v", result)
	}
	for _, warning := range result.Warnings {
		if strings.Contains(warning, "未发现系统还原点") {
			t.Fatalf("stderr failure must not become the no-points warning: %+v", result.Warnings)
		}
	}
}

func TestRestorePointsScanSingleObject(t *testing.T) {
	env, _, _ := newRestorePointsTestEnv(t, fixtureOneRestorePointJSON)
	result := scanRestorePointsForTest(t, New(), env)
	if len(result.Items) != 1 {
		t.Fatalf("single JSON object must produce one item: %+v", result)
	}
	item := result.Items[0]
	if item.Meta["sequence"] != "7" || !strings.Contains(item.Name, "安装驱动") {
		t.Fatalf("unexpected item: %+v", item)
	}
}

func TestRestorePointsScanNoRestorePoints(t *testing.T) {
	for _, stdout := range []string{"", " \r\n", "[]", "null"} {
		env, _, _ := newRestorePointsTestEnv(t, stdout)
		result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
		if err != nil {
			t.Fatalf("stdout %q must not fail the scan: %v", stdout, err)
		}
		if !result.Available {
			t.Fatalf("module must stay available without restore points: %+v", result)
		}
		if len(result.Items) != 0 || result.ItemCount != 0 || result.Bytes != 0 {
			t.Fatalf("stdout %q must produce no items: %+v", stdout, result)
		}
		if len(result.Warnings) == 0 {
			t.Fatalf("stdout %q must produce a warning: %+v", stdout, result)
		}
	}
}

func TestRestorePointsExecuteRemovesMultiple(t *testing.T) {
	env, _, removed := newRestorePointsTestEnv(t, fixtureTwoRestorePointsJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)

	ids := make([]string, 0, len(result.Items))
	for _, item := range result.Items {
		ids = append(ids, item.ID)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints", ItemIDs: ids, Action: "clean",
	}, nil)
	if err != nil {
		t.Fatalf("Execute 返回错误: %v", err)
	}
	if report.Affected != 2 {
		t.Fatalf("both restore points must be removed: %+v", report)
	}
	if !reflect.DeepEqual(*removed, []uint32{12, 9}) {
		t.Fatalf("removed = %v, want [12 9] (newest first)", *removed)
	}
}

func TestRestorePointsExecuteSkipsPointsGoneSinceScan(t *testing.T) {
	env, runner, removed := newRestorePointsTestEnv(t, fixtureTwoRestorePointsJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)

	selected := map[uint32]string{}
	for _, item := range result.Items {
		sequence, err := strconv.ParseUint(item.Meta["sequence"], 10, 32)
		if err != nil {
			t.Fatal(err)
		}
		selected[uint32(sequence)] = item.ID
	}
	// Sequence 12 disappears between the scan and execution.
	runner.Output = maintenance.CommandOutput{Stdout: fixtureOneRestorePointSequenceNineJSON}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints",
		ItemIDs:  []string{selected[12], selected[9]},
		Action:   "clean",
	}, nil)
	if err != nil {
		t.Fatalf("Execute 返回错误: %v", err)
	}
	if !reflect.DeepEqual(*removed, []uint32{9}) {
		t.Fatalf("only the still-existing restore point may be removed: %v", *removed)
	}
	if report.Affected != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	found := false
	for _, skipped := range report.Skipped {
		if skipped.ID == selected[12] && skipped.Reason == "unknown_item" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the disappeared restore point must be skipped: %+v", report)
	}
}

func TestRestorePointsExecuteSkipsUnknownIDs(t *testing.T) {
	env, _, removed := newRestorePointsTestEnv(t, fixtureTwoRestorePointsJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints",
		ItemIDs:  []string{result.Items[0].ID, "not-a-scanned-item"},
		Action:   "clean",
	}, nil)
	if err != nil {
		t.Fatalf("unknown IDs must be skipped, not fail: %v", err)
	}
	if report.Affected != 1 || len(*removed) != 1 {
		t.Fatalf("only the scanned item may be removed: %+v %v", report, *removed)
	}
	found := false
	for _, skipped := range report.Skipped {
		if skipped.ID == "not-a-scanned-item" && skipped.Reason == "unknown_item" {
			found = true
		}
	}
	if !found {
		t.Fatalf("unknown ID must be recorded as skipped: %+v", report)
	}
}

func TestRestorePointsExecuteRejectsNonAdmin(t *testing.T) {
	env, _, removed := newRestorePointsTestEnv(t, fixtureOneRestorePointJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)
	env.IsAdmin = false

	_, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "管理员") {
		t.Fatalf("non-admin execution must be rejected: %v", err)
	}
	if len(*removed) != 0 {
		t.Fatalf("nothing may be removed without admin: %v", *removed)
	}
}

func TestRestorePointsExecuteRemovalFailure(t *testing.T) {
	env, _, _ := newRestorePointsTestEnv(t, fixtureOneRestorePointJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)
	env.RemoveRestorePoint = func(uint32) error { return errors.New("拒绝访问") }

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
	}, nil)
	if err == nil {
		t.Fatal("removal failure must be reported")
	}
	if report.Affected != 0 || len(report.Errors) == 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if !strings.Contains(strings.Join(report.Errors, " "), "拒绝访问") {
		t.Fatalf("report must include the removal error: %+v", report.Errors)
	}
}

func TestRestorePointsExecuteWithoutRemoveHook(t *testing.T) {
	env, _, _ := newRestorePointsTestEnv(t, fixtureOneRestorePointJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)
	env.RemoveRestorePoint = nil

	if _, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
	}, nil); err == nil {
		t.Fatal("missing RemoveRestorePoint hook must be rejected")
	}
}

func TestRestorePointsScanFailure(t *testing.T) {
	env, runner, _ := newRestorePointsTestEnv(t, "")
	runner.Err = errors.New("powershell 失败")

	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err == nil {
		t.Fatal("command failure must be reported")
	}
	if len(result.Errors) == 0 {
		t.Fatalf("command failure must be recorded: %+v", result)
	}
}

func TestRestorePointsScanInvalidJSON(t *testing.T) {
	env, _, _ := newRestorePointsTestEnv(t, "not json")
	if _, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil); err == nil {
		t.Fatal("invalid JSON must be reported")
	}
}

func TestRestorePointsPreview(t *testing.T) {
	env, _, _ := newRestorePointsTestEnv(t, fixtureTwoRestorePointsJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)

	var item maintenance.Item
	for _, candidate := range result.Items {
		if candidate.Meta["sequence"] == "9" {
			item = candidate
		}
	}
	text, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints", ItemIDs: []string{item.ID}, Action: "clean",
	})
	if err != nil {
		t.Fatalf("Preview 返回错误: %v", err)
	}
	for _, want := range []string{"#9", "Windows 更新", "无法恢复"} {
		if !strings.Contains(text, want) {
			t.Fatalf("preview missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "手动") {
		t.Fatalf("preview must only list selected restore points:\n%s", text)
	}
}

func TestRestorePointsPreviewRejectsUnknownIDs(t *testing.T) {
	env, _, _ := newRestorePointsTestEnv(t, fixtureOneRestorePointJSON)
	if _, err := New().Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.restorepoints", ItemIDs: []string{"unknown"}, Action: "clean",
	}); err == nil {
		t.Fatal("preview without a scanned item must fail")
	}
}

func TestRestorePointsRequestValidation(t *testing.T) {
	env, _, _ := newRestorePointsTestEnv(t, fixtureOneRestorePointJSON)
	mod := New()
	result := scanRestorePointsForTest(t, mod, env)

	cases := []maintenance.ExecuteRequest{
		{ModuleID: "system.other", ItemIDs: []string{result.Items[0].ID}, Action: "clean"},
		{ModuleID: "system.restorepoints", ItemIDs: []string{result.Items[0].ID}, Action: "delete"},
	}
	for _, req := range cases {
		if _, err := mod.Execute(context.Background(), env, req, nil); err == nil {
			t.Fatalf("request %+v must be rejected", req)
		}
	}
}
