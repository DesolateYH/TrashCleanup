package componentstore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"trashcleanup/internal/maintenance"
	modules "trashcleanup/internal/maintenance/modules"
)

// analyzeSample is a representative English DISM /AnalyzeComponentStore output.
const analyzeSample = `Deployment Image Servicing and Management tool
Version: 10.0.19041.844

Image Version: 10.0.19041.1

[==========================100.0%==========================]

Component Store (WinSxS) information:

Windows Explorer Reported Size of Component Store : 8.42 GB
Actual Size of Component Store : 8.42 GB
    Shared with Windows : 6.83 GB
    Backups and Disabled Features : 1.20 GB
    Cache and Temporary Data : 389.42 MB
Date of Last Component Store Cleanup : 2025-01-01 10:00:00
Number of Reclaimable Packages : 2
Component Store Cleanup Recommended : Yes

The operation completed successfully.
`

func TestComponentStoreMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "system.componentstore" {
		t.Fatalf("unexpected module ID: %q", meta.ID)
	}
	if meta.Group != maintenance.GroupSystem {
		t.Fatalf("unexpected group: %q", meta.Group)
	}
	if meta.Risk != maintenance.RiskMedium {
		t.Fatalf("unexpected risk: %q", meta.Risk)
	}
	if !meta.RequiresAdmin {
		t.Fatal("component store must require administrator rights")
	}
	if meta.DefaultScan {
		t.Fatal("component store must not be part of the quick scan")
	}
	if meta.SupportsBackup {
		t.Fatal("component store cannot be backed up")
	}
	if len(meta.Actions) != 1 || meta.Actions[0].Name != actionClean {
		t.Fatalf("unexpected actions: %+v", meta.Actions)
	}
	options := meta.Actions[0].Options
	if len(options) != 1 {
		t.Fatalf("expected exactly the resetBase option: %+v", options)
	}
	option := options[0]
	if option.Key != optionResetBase || option.Type != maintenance.OptionBool || option.Default != "false" {
		t.Fatalf("unexpected resetBase option: %+v", option)
	}
	if strings.TrimSpace(option.RiskNote) == "" {
		t.Fatal("resetBase must document its risk")
	}
	if !strings.Contains(meta.Notice, "/ResetBase") || !strings.Contains(meta.Notice, "无法卸载") {
		t.Fatalf("notice must warn about /ResetBase: %q", meta.Notice)
	}
}

func TestComponentStoreScanParsesAnalyzeOutput(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
	env := modules.NewEnv(t, runner)

	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Available || result.ItemCount != 1 || len(result.Items) != 1 {
		t.Fatalf("analyze output must produce one item: %+v", result)
	}
	if runner.Last.Exe != "dism.exe" {
		t.Fatalf("unexpected executable: %q", runner.Last.Exe)
	}
	if !argsEqual(runner.Last.Args, []string{"/Online", "/Cleanup-Image", "/AnalyzeComponentStore", "/English"}) {
		t.Fatalf("unexpected analyze arguments: %+v", runner.Last.Args)
	}
	if runner.Last.Timeout != 10*time.Minute {
		t.Fatalf("unexpected scan timeout: %s", runner.Last.Timeout)
	}

	item := result.Items[0]
	if item.Bytes < 8*1024*1024*1024 || item.Bytes > 9*1024*1024*1024 {
		t.Fatalf("actual size not parsed: %+v", item)
	}
	if item.Bytes != result.Bytes {
		t.Fatalf("module bytes must equal item bytes: %+v", result)
	}
	if item.Risk != maintenance.RiskMedium || !item.RequiresAdmin || item.SelectedByDefault {
		t.Fatalf("unexpected item flags: %+v", item)
	}
	if item.State != "ready" {
		t.Fatalf("unexpected item state: %+v", item)
	}
	for _, want := range []string{"8.42 GB", "6.83 GB", "1.20 GB", "389.42 MB", "可回收包 2 个", "建议清理：是"} {
		if !strings.Contains(item.Detail, want) {
			t.Fatalf("detail %q is missing %q", item.Detail, want)
		}
	}
	for key, want := range map[string]string{
		"actualSize":            "8.42 GB",
		"sharedWithWindows":     "6.83 GB",
		"backupsAndDisabled":    "1.20 GB",
		"cacheAndTemporaryData": "389.42 MB",
		"reclaimablePackages":   "2",
		"cleanupRecommended":    "Yes",
	} {
		if item.Meta[key] != want {
			t.Fatalf("meta[%q] = %q, want %q (meta: %+v)", key, item.Meta[key], want, item.Meta)
		}
	}
}

func TestComponentStoreScanUsesStableItemID(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
	env := modules.NewEnv(t, runner)
	mod := New()

	first, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(first.Items) != 1 {
		t.Fatalf("first scan failed: %+v %v", first, err)
	}
	runner.Output = maintenance.CommandOutput{Stdout: strings.Replace(analyzeSample, "Actual Size of Component Store : 8.42 GB", "Actual Size of Component Store : 9.00 GB", 1)}
	second, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(second.Items) != 1 {
		t.Fatalf("second scan failed: %+v %v", second, err)
	}
	if first.Items[0].ID != second.Items[0].ID {
		t.Fatalf("item ID changed with size: %q != %q", first.Items[0].ID, second.Items[0].ID)
	}
	if second.Items[0].Bytes == first.Items[0].Bytes {
		t.Fatalf("second scan did not use fresh size: %+v", second.Items[0])
	}
}

func TestComponentStoreScanRejectsUnparseableOutput(t *testing.T) {
	cases := map[string]string{
		"no component store information": "Deployment Image Servicing and Management tool\nError: 0x800f0805\nThe component store is not available.\n",
		"missing actual size":            strings.Replace(analyzeSample, "Actual Size of Component Store : 8.42 GB\n", "", 1),
		"malformed actual size":          strings.Replace(analyzeSample, "Actual Size of Component Store : 8.42 GB", "Actual Size of Component Store : several gigabytes", 1),
		"empty output":                   "",
	}
	for name, stdout := range cases {
		t.Run(name, func(t *testing.T) {
			runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: stdout}}
			env := modules.NewEnv(t, runner)
			result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
			if err == nil {
				t.Fatalf("parse failure must return an error: %+v", result)
			}
			if len(result.Items) != 0 || result.Bytes != 0 || result.ItemCount != 0 {
				t.Fatalf("parse failure must not fabricate an item: %+v", result)
			}
			if len(result.Errors) == 0 {
				t.Fatalf("parse failure must be recorded: %+v", result)
			}
			if !strings.Contains(err.Error(), "组件存储") {
				t.Fatalf("unreadable parse error: %v", err)
			}
		})
	}
}

func TestComponentStoreScanCommandFailureTruncatesOutput(t *testing.T) {
	var out strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&out, "scan-line-%02d\n", i)
	}
	runner := &modules.FakeRunner{
		Output: maintenance.CommandOutput{Stdout: out.String()},
		Err:    errors.New("exit status 1"),
	}
	env := modules.NewEnv(t, runner)
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err == nil {
		t.Fatalf("command failure must return an error: %+v", result)
	}
	if len(result.Items) != 0 || result.Bytes != 0 {
		t.Fatalf("command failure must not produce an item: %+v", result)
	}
	if !strings.Contains(err.Error(), "scan-line-29") {
		t.Fatalf("error does not keep the end of the output: %v", err)
	}
	if strings.Contains(err.Error(), "scan-line-00") {
		t.Fatalf("error was not truncated: %v", err)
	}
}

func TestComponentStoreScanRequiresRunner(t *testing.T) {
	env := modules.NewEnv(t, nil)
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err == nil {
		t.Fatalf("missing runner must fail: %+v", result)
	}
	if len(result.Errors) == 0 {
		t.Fatalf("missing runner must be reported: %+v", result)
	}
}

func TestComponentStoreExecuteWithoutResetBase(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
	env, item := scanForItem(t, runner)
	mod := New()

	var progress []maintenance.Progress
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{item.ID},
		Action:   actionClean,
	}, func(p maintenance.Progress) { progress = append(progress, p) })
	if err != nil {
		t.Fatal(err)
	}
	if !argsEqual(runner.Last.Args, []string{"/Online", "/Cleanup-Image", "/StartComponentCleanup", "/English"}) {
		t.Fatalf("unexpected cleanup arguments: %+v", runner.Last.Args)
	}
	if runner.Last.Timeout != 60*time.Minute {
		t.Fatalf("unexpected execute timeout: %s", runner.Last.Timeout)
	}
	if report.Affected != 1 {
		t.Fatalf("unexpected affected count: %+v", report)
	}
	if report.FreedBytes != 0 {
		t.Fatalf("DISM cannot report exact freed bytes: %+v", report)
	}
	if report.RebootRequired {
		t.Fatalf("reboot must not be required by default: %+v", report)
	}
	if !containsWarning(report.Warnings, "不会报告精确释放的空间") {
		t.Fatalf("missing zero-freed warning: %+v", report.Warnings)
	}
	if containsWarning(report.Warnings, "无法卸载已安装的 Windows 更新") {
		t.Fatalf("resetBase warning reported without the option: %+v", report.Warnings)
	}
	if strings.TrimSpace(report.RestoreHint) == "" {
		t.Fatal("missing restore hint")
	}
	if len(progress) == 0 || !progress[0].Indeterminate {
		t.Fatalf("DISM progress must be indeterminate: %+v", progress)
	}
}

func TestComponentStoreExecuteWithResetBase(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
	env, item := scanForItem(t, runner)
	mod := New()

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{item.ID},
		Action:   actionClean,
		Options:  map[string]string{optionResetBase: "true"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !argsEqual(runner.Last.Args, []string{"/Online", "/Cleanup-Image", "/StartComponentCleanup", "/English", "/ResetBase"}) {
		t.Fatalf("unexpected cleanup arguments: %+v", runner.Last.Args)
	}
	if report.Affected != 1 || report.FreedBytes != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if !containsWarning(report.Warnings, "无法卸载已安装的 Windows 更新") {
		t.Fatalf("missing /ResetBase warning: %+v", report.Warnings)
	}
	if !strings.Contains(report.RestoreHint, "无法卸载") {
		t.Fatalf("restore hint must mention /ResetBase: %q", report.RestoreHint)
	}
}

func TestComponentStoreExecuteTreatsRebootRequiredAsSuccess(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
	env, item := scanForItem(t, runner)

	runner.Output = maintenance.CommandOutput{ExitCode: 3010}
	runner.Err = errors.New("exit status 3010")
	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{item.ID},
		Action:   actionClean,
	}, nil)
	if err != nil {
		t.Fatalf("3010 means success with a pending reboot: %+v %v", report, err)
	}
	if report.Affected != 1 || !report.RebootRequired {
		t.Fatalf("reboot was not recorded: %+v", report)
	}
	if !containsWarning(report.Warnings, "重启") {
		t.Fatalf("missing reboot warning: %+v", report.Warnings)
	}
}

func TestComponentStorePreviewShowsCommand(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
	env, item := scanForItem(t, runner)
	mod := New()
	runsBeforePreview := len(runner.Runs)

	plain, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{item.ID},
		Action:   actionClean,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plain, "dism.exe /Online /Cleanup-Image /StartComponentCleanup /English") {
		t.Fatalf("preview does not show the full command: %q", plain)
	}
	if strings.Contains(plain, "StartComponentCleanup /English /ResetBase") {
		t.Fatalf("preview claims /ResetBase without the option: %q", plain)
	}
	if !strings.Contains(plain, "不可撤销") {
		t.Fatalf("preview must warn that cleanup is irreversible: %q", plain)
	}

	withReset, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{item.ID},
		Action:   actionClean,
		Options:  map[string]string{optionResetBase: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(withReset, "dism.exe /Online /Cleanup-Image /StartComponentCleanup /English /ResetBase") {
		t.Fatalf("preview does not show /ResetBase: %q", withReset)
	}
	if !strings.Contains(withReset, "无法卸载") {
		t.Fatalf("preview must warn about the irreversible /ResetBase: %q", withReset)
	}
	if len(runner.Runs) != runsBeforePreview {
		t.Fatalf("preview executed commands: %+v", runner.Runs)
	}
}

func TestComponentStoreExecuteRejectsInvalidOptions(t *testing.T) {
	cases := map[string]map[string]string{
		"unknown option": {"somethingElse": "true"},
		"non-boolean":    {optionResetBase: "yes"},
		"numeric bool":   {optionResetBase: "1"},
	}
	for name, options := range cases {
		t.Run(name, func(t *testing.T) {
			runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
			env, item := scanForItem(t, runner)
			runsBeforeExecute := len(runner.Runs)
			report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
				ModuleID: moduleID,
				ItemIDs:  []string{item.ID},
				Action:   actionClean,
				Options:  options,
			}, nil)
			if err == nil {
				t.Fatalf("invalid option must be rejected: %+v", report)
			}
			if len(runner.Runs) != runsBeforeExecute {
				t.Fatalf("invalid option reached DISM: %+v", runner.Runs)
			}
			if len(report.Errors) == 0 {
				t.Fatalf("invalid option must be reported: %+v", report)
			}
		})
	}
}

func TestComponentStoreExecuteRejectsUnknownItem(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
	env, _ := scanForItem(t, runner)
	runsBeforeExecute := len(runner.Runs)

	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{"bogus"},
		Action:   actionClean,
	}, nil)
	if err == nil {
		t.Fatalf("unknown item must be rejected: %+v", report)
	}
	if report.Affected != 0 || len(runner.Runs) != runsBeforeExecute {
		t.Fatalf("unknown item reached DISM: %+v %+v", report, runner.Runs)
	}
	if len(report.Skipped) == 0 || report.Skipped[0].Reason != "unknown_item" {
		t.Fatalf("unknown item was not skipped: %+v", report)
	}
}

func TestComponentStoreExecuteRequiresAdmin(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
	env, item := scanForItem(t, runner)
	env.IsAdmin = false
	runsBeforeExecute := len(runner.Runs)

	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{item.ID},
		Action:   actionClean,
	}, nil)
	if err == nil {
		t.Fatalf("non-admin execution must be rejected: %+v", report)
	}
	if len(runner.Runs) != runsBeforeExecute {
		t.Fatalf("non-admin execution reached DISM: %+v", runner.Runs)
	}
	if len(report.Errors) == 0 || report.Affected != 0 {
		t.Fatalf("non-admin execution must be reported: %+v", report)
	}
}

func TestComponentStoreExecuteFailureIsReported(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: analyzeSample}}
	env, item := scanForItem(t, runner)

	var out strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&out, "execute-line-%02d\n", i)
	}
	runner.Output = maintenance.CommandOutput{Stdout: out.String()}
	runner.Err = errors.New("exit status 1")
	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{item.ID},
		Action:   actionClean,
	}, nil)
	if err == nil {
		t.Fatalf("command failure must return an error: %+v", report)
	}
	if report.Affected != 0 || len(report.Errors) == 0 {
		t.Fatalf("command failure must be reported: %+v", report)
	}
	if !strings.Contains(err.Error(), "execute-line-29") || strings.Contains(err.Error(), "execute-line-00") {
		t.Fatalf("failure output was not truncated: %v", err)
	}
}

func TestComponentStoreParseSize(t *testing.T) {
	cases := map[string]int64{
		"12 B":      12,
		"1 KB":      1024,
		"389.42 MB": 389 * 1024 * 1024,
		"8.42 GB":   8 * 1024 * 1024 * 1024,
	}
	for raw, wantMinimum := range cases {
		got, err := parseSize(raw)
		if err != nil {
			t.Fatalf("parseSize(%q): %v", raw, err)
		}
		if got < wantMinimum {
			t.Fatalf("parseSize(%q) = %d, want at least %d", raw, got, wantMinimum)
		}
	}
	if _, err := parseSize("several gigabytes"); err == nil {
		t.Fatal("malformed size must fail")
	}
}

// scanForItem runs a successful scan and returns the environment plus the
// single item produced by the sample DISM output.
func scanForItem(t *testing.T, runner *modules.FakeRunner) (*maintenance.Env, maintenance.Item) {
	t.Helper()
	env := modules.NewEnv(t, runner)
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	return env, result.Items[0]
}

func argsEqual(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func containsWarning(warnings []string, want string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, want) {
			return true
		}
	}
	return false
}
