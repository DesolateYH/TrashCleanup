package upgradeleftovers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"trashcleanup/internal/maintenance"
	modules "trashcleanup/internal/maintenance/modules"
	"trashcleanup/internal/maintenance/modules/windowsold"
)

func TestUpgradeLeftoversScanKnownPaths(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	for _, path := range []string{
		filepath.Join(env.Paths.SystemDrive, "$Windows.~BT"),
		filepath.Join(env.Paths.WindowsDir, "Panther"),
	} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "x.log"), []byte("log"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 || result.Bytes != 6 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestUpgradeLeftoversScanAllFixedPaths(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	contents := map[string]string{
		filepath.Join(env.Paths.SystemDrive, "$Windows.~BT"): "123",
		filepath.Join(env.Paths.SystemDrive, "$Windows.~WS"): "12345",
		filepath.Join(env.Paths.WindowsDir, "Panther"):       "1234567",
		filepath.Join(env.Paths.WindowsDir, "Setup", "Logs"): "12",
	}
	for path, content := range contents {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "x.log"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Available || len(result.Items) != 4 || result.ItemCount != 4 || result.Bytes != 17 {
		t.Fatalf("unexpected result: %+v", result)
	}
	seen := map[string]bool{}
	for _, item := range result.Items {
		seen[item.Path] = true
		want := maintenance.StableID(moduleID, "folder", strings.ToLower(filepath.Clean(item.Path)))
		if item.ID != want {
			t.Fatalf("unstable item ID %q, want %q", item.ID, want)
		}
		if item.Risk != maintenance.RiskMedium || !item.RequiresAdmin {
			t.Fatalf("unexpected item metadata: %+v", item)
		}
		if item.SelectedByDefault {
			t.Fatalf("item must not be selected by default: %+v", item)
		}
		if item.State != "ready" {
			t.Fatalf("unexpected item state: %+v", item)
		}
	}
	for path := range contents {
		if !seen[path] {
			t.Fatalf("missing item for %q: %+v", path, result.Items)
		}
	}
}

func TestUpgradeLeftoversScanIgnoresOtherPaths(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	for _, path := range []string{
		filepath.Join(env.Paths.SystemDrive, "$Windows.~BT.bak"),
		filepath.Join(env.Paths.SystemDrive, "$Windows.~WS2"),
		filepath.Join(env.Paths.WindowsDir, "Panther.bak"),
		filepath.Join(env.Paths.WindowsDir, "Setup"),
	} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "x.log"), []byte("1234"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 || result.Bytes != 0 || result.ItemCount != 0 {
		t.Fatalf("only the four fixed paths may be scanned: %+v", result)
	}
	if !result.Available {
		t.Fatalf("module must stay available without leftovers: %+v", result)
	}
}

func TestUpgradeLeftoversScanUnavailableWithoutPaths(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = ""
	env.Paths.WindowsDir = ""
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatalf("missing paths must not fail the scan: %v", err)
	}
	if result.Available || result.UnavailableReason == "" {
		t.Fatalf("module must report itself unavailable: %+v", result)
	}
}

func TestUpgradeLeftoversExecuteFailureDoesNotDelete(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{Err: errors.New("cleanmgr failed")})
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "x.log"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.VolumeCaches = newStoreWithHandlers(t)
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("cleanmgr failure must return an error")
	}
	if report.Affected != 0 || len(report.Errors) == 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal("failed cleanup must keep the directory")
	}
}

func TestUpgradeLeftoversExecuteRunsCleanmgrHandlers(t *testing.T) {
	env := modules.NewEnv(t, nil)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	bt := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	panther := filepath.Join(env.Paths.WindowsDir, "Panther")
	for path, content := range map[string]string{bt: "1234", panther: "123456"} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "x.log"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	store := newStoreWithHandlers(t)
	if err := store.Set("Other Handler", 2); err != nil {
		t.Fatal(err)
	}
	during := map[string]uint32{}
	runner := &modules.FakeRunner{OnRun: func() {
		for _, key := range append(handlerNames(), "Other Handler") {
			value, _, _ := store.Get(key)
			during[key] = value
		}
		// cleanmgr is simulated: the handlers remove the leftovers.
		if err := os.RemoveAll(bt); err != nil {
			t.Errorf("remove simulated leftover: %v", err)
		}
		if err := os.RemoveAll(panther); err != nil {
			t.Errorf("remove simulated leftover: %v", err)
		}
	}}
	env.Runner = runner
	env.VolumeCaches = store

	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 2 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	ids := []string{result.Items[0].ID, result.Items[1].ID}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: ids, Action: actionClean,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if runner.Last.Exe != "cleanmgr.exe" {
		t.Fatalf("unexpected executable: %+v", runner.Last)
	}
	wantArg := fmt.Sprintf("/sagerun:%d", maintenance.DefaultCleanmgrSageset)
	if !strings.Contains(strings.Join(runner.Last.Args, " "), wantArg) {
		t.Fatalf("cleanmgr must run %s: %+v", wantArg, runner.Last)
	}
	for _, key := range handlerNames() {
		if during[key] != 2 {
			t.Fatalf("handler %q not selected during run: %d", key, during[key])
		}
		if value, _, _ := store.Get(key); value != 0 {
			t.Fatalf("handler %q not restored: %d", key, value)
		}
	}
	if during["Other Handler"] != 0 {
		t.Fatalf("unrelated handler must be cleared during run: %d", during["Other Handler"])
	}
	if value, _, _ := store.Get("Other Handler"); value != 2 {
		t.Fatalf("unrelated handler not restored: %d", value)
	}
	if report.Affected != 2 || report.FreedBytes != 10 || len(report.Errors) != 0 || report.RestoreHint != "" {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestUpgradeLeftoversPreviewDescribesCleanmgr(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = "将打开 Windows 磁盘清理处理器清理 Windows 升级残留"
	if !strings.Contains(preview, want) {
		t.Fatalf("preview does not describe the cleanmgr action: %q", preview)
	}
	for _, handler := range handlerNames() {
		if !strings.Contains(preview, handler) {
			t.Fatalf("preview does not list handler %q: %q", handler, preview)
		}
	}
	const scope = "处理器按类别清理，可能同时删除其他位置的相关升级残留文件。"
	if !strings.Contains(preview, scope) {
		t.Fatalf("preview does not warn about category-wide scope: %q", preview)
	}
	if !strings.Contains(preview, path) {
		t.Fatalf("preview does not list the selected path: %q", preview)
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("preview executed commands: %+v", runner.Runs)
	}
}

func TestUpgradeLeftoversExecuteRejectsUnknownItem(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{"not-a-scanned-item"}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("unknown item must be rejected")
	}
	if report.Affected != 0 || len(runner.Runs) != 0 {
		t.Fatalf("unexpected execution: %+v %+v", report, runner.Runs)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].ID != "not-a-scanned-item" {
		t.Fatalf("unknown item not reported: %+v", report.Skipped)
	}
}

func TestUpgradeLeftoversExecuteRequiresAdministrator(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	env.IsAdmin = false
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("non-administrator execution must be rejected")
	}
	if report.Affected != 0 || len(runner.Runs) != 0 {
		t.Fatalf("unexpected execution: %+v %+v", report, runner.Runs)
	}
}

func TestUpgradeLeftoversExecuteRequiresVolumeStore(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	env.VolumeCaches = nil
	path := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("missing VolumeCaches store must be rejected")
	}
	if report.Affected != 0 || len(runner.Runs) != 0 || len(report.Errors) == 0 {
		t.Fatalf("unexpected execution: %+v %+v", report, runner.Runs)
	}
}

func TestUpgradeLeftoversExecuteRejectsMissingHandler(t *testing.T) {
	store := modules.NewFakeVolumeStore()
	for _, key := range []string{string(maintenance.HandlerTemporarySetupFiles), string(maintenance.HandlerSetupLogFiles)} {
		if err := store.Set(key, 0); err != nil {
			t.Fatal(err)
		}
	}
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	env.VolumeCaches = store
	path := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "x.log"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("missing cleanmgr handler must be rejected")
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("cleanmgr must not run without every required handler: %+v", runner.Runs)
	}
	if report.Affected != 0 || report.RestoreHint != "" {
		t.Fatalf("failed preflight must not claim cleanup: %+v", report)
	}
	combined := strings.Join(report.Errors, "\n")
	if !strings.Contains(combined, string(maintenance.HandlerWindowsUpgradeLogFiles)) || !strings.Contains(combined, "磁盘清理") {
		t.Fatalf("missing handler guidance not reported: %+v", report.Errors)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal("preflight failure must keep the directory")
	}
}

func TestUpgradeLeftoversExecuteWarnsWhenPathRemains(t *testing.T) {
	store := newStoreWithHandlers(t)
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	env.VolumeCaches = store
	path := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "x.log"), []byte("1234"), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("a path that survived the run must not be reported as success")
	}
	if report.Affected != 0 || report.FreedBytes != 0 {
		t.Fatalf("unexpected counts: %+v", report)
	}
	const guidance = "cleanmgr 未删除所选升级残留，请打开 Windows 磁盘清理"
	if !strings.Contains(report.RestoreHint, guidance) {
		t.Fatalf("missing cleanup guidance: %+v", report.RestoreHint)
	}
	if len(report.Errors) == 0 {
		t.Fatalf("surviving path not reported: %+v", report)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Reason != "still_present" {
		t.Fatalf("surviving path not flagged as skipped: %+v", report.Skipped)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal("module must not delete the path itself")
	}
}

func TestUpgradeLeftoversExecuteSucceedsWithWarningWhenNothingFreed(t *testing.T) {
	store := newStoreWithHandlers(t)
	env := modules.NewEnv(t, nil)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	env.VolumeCaches = store
	path := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &modules.FakeRunner{OnRun: func() {
		if err := os.RemoveAll(path); err != nil {
			t.Errorf("remove simulated leftover: %v", err)
		}
	}}
	env.Runner = runner
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err != nil {
		t.Fatalf("an empty path that was removed must not fail: %v", err)
	}
	if report.Affected != 1 || report.FreedBytes != 0 {
		t.Fatalf("unexpected counts: %+v", report)
	}
	if len(report.Errors) != 0 {
		t.Fatalf("zero freed bytes must not be an error: %+v", report.Errors)
	}
	if len(report.Warnings) == 0 {
		t.Fatalf("zero freed bytes must add a warning: %+v", report)
	}
	if report.RestoreHint != "" {
		t.Fatalf("successful cleanup must not request a restore: %+v", report)
	}
}

func TestUpgradeLeftoversExecuteSkipsAlreadyGonePath(t *testing.T) {
	store := newStoreWithHandlers(t)
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	env.VolumeCaches = store
	path := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "x.log"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	// Another module (or the user) removed the path after the scan.
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err != nil {
		t.Fatalf("an already-gone path must not fail: %v", err)
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("cleanmgr must not run when nothing exists: %+v", runner.Runs)
	}
	if report.Affected != 0 || report.FreedBytes != 0 || len(report.Errors) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Reason != "already_gone" {
		t.Fatalf("already-gone path not flagged: %+v", report.Skipped)
	}
	if len(report.Warnings) == 0 {
		t.Fatalf("already-gone path must add a warning: %+v", report)
	}
}

func TestUpgradeLeftoversSkipsPathRemovedByWindowsOld(t *testing.T) {
	env := modules.NewEnv(t, nil)
	env.Paths.SystemDrive = t.TempDir()
	env.Paths.WindowsDir = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "$Windows.~BT")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "x.log"), []byte("1234"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := newStoreWithHandlers(t)
	if err := store.Set(string(maintenance.HandlerPreviousInstallations), 0); err != nil {
		t.Fatal(err)
	}
	runner := &modules.FakeRunner{OnRun: func() {
		if err := os.RemoveAll(path); err != nil {
			t.Errorf("remove simulated leftover: %v", err)
		}
	}}
	env.Runner = runner
	env.VolumeCaches = store

	upgrade := New()
	upgradeScan, err := upgrade.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(upgradeScan.Items) != 1 {
		t.Fatalf("upgrade scan failed: %+v %v", upgradeScan, err)
	}
	old := windowsold.New()
	oldScan, err := old.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(oldScan.Items) != 1 {
		t.Fatalf("windows.old scan failed: %+v %v", oldScan, err)
	}

	if _, err := old.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.windowsold", ItemIDs: []string{oldScan.Items[0].ID}, Action: actionClean,
	}, nil); err != nil {
		t.Fatalf("windows.old cleanup failed: %v", err)
	}
	if len(runner.Runs) != 1 {
		t.Fatalf("windows.old cleanup must run once: %+v", runner.Runs)
	}

	report, err := upgrade.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{upgradeScan.Items[0].ID}, Action: actionClean,
	}, nil)
	if err != nil {
		t.Fatalf("the second module must not fail on a shared path: %v", err)
	}
	if len(runner.Runs) != 1 {
		t.Fatalf("the second module must not run cleanmgr: %+v", runner.Runs)
	}
	if report.Affected != 0 || len(report.Errors) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Reason != "already_gone" {
		t.Fatalf("shared path not skipped as already gone: %+v", report.Skipped)
	}
	if len(report.Warnings) == 0 {
		t.Fatalf("shared path must add a warning: %+v", report)
	}
}

func TestUpgradeLeftoversMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "system.upgradeleftovers" || meta.Group != maintenance.GroupSystem {
		t.Fatalf("unexpected identity: %+v", meta)
	}
	if meta.Risk != maintenance.RiskMedium || !meta.RequiresAdmin {
		t.Fatalf("unexpected risk/admin: %+v", meta)
	}
	if !meta.DefaultScan || meta.SupportsBackup {
		t.Fatalf("upgrade leftovers must be scanned by default and not backed up: %+v", meta)
	}
	if len(meta.Actions) != 1 || meta.Actions[0].Name != actionClean || meta.Actions[0].Label == "" {
		t.Fatalf("unexpected actions: %+v", meta.Actions)
	}
}

// handlerNames returns the required cleanmgr handlers as strings.
func handlerNames() []string {
	names := make([]string, 0, len(cleanupHandlers))
	for _, handler := range cleanupHandlers {
		names = append(names, string(handler))
	}
	return names
}

// newStoreWithHandlers returns a fake store with every required handler.
func newStoreWithHandlers(t *testing.T) *modules.FakeVolumeStore {
	t.Helper()
	store := modules.NewFakeVolumeStore()
	for _, handler := range cleanupHandlers {
		if err := store.Set(string(handler), 0); err != nil {
			t.Fatal(err)
		}
	}
	return store
}
