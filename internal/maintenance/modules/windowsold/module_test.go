package windowsold

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"trashcleanup/internal/maintenance"
	modules "trashcleanup/internal/maintenance/modules"
)

func TestWindowsOldScanFindsKnownFolders(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = t.TempDir()
	for _, name := range []string{"Windows.old", "$Windows.~BT"} {
		if err := os.MkdirAll(filepath.Join(env.Paths.SystemDrive, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(env.Paths.SystemDrive, name, "x"), []byte("1234"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 || result.Bytes != 8 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if !result.Available || result.ItemCount != 2 {
		t.Fatalf("unexpected availability: %+v", result)
	}
	for _, item := range result.Items {
		want := maintenance.StableID(moduleID, "folder", strings.ToLower(filepath.Clean(item.Path)))
		if item.ID != want {
			t.Fatalf("unstable item ID %q, want %q", item.ID, want)
		}
		if item.Risk != maintenance.RiskHigh || !item.RequiresAdmin {
			t.Fatalf("unexpected item metadata: %+v", item)
		}
	}
}

func TestWindowsOldScanIgnoresOtherNames(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = t.TempDir()
	for _, name := range []string{"Windows.old.bak", "Windows.old2", "Windows"} {
		if err := os.MkdirAll(filepath.Join(env.Paths.SystemDrive, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(env.Paths.SystemDrive, name, "x"), []byte("1234"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 || result.Bytes != 0 || result.ItemCount != 0 {
		t.Fatalf("only the three fixed names may be scanned: %+v", result)
	}
	if !result.Available {
		t.Fatalf("module must stay available without leftovers: %+v", result)
	}
}

func TestWindowsOldExecuteFailureDoesNotDelete(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{Err: errors.New("cleanmgr failed")})
	env.Paths.SystemDrive = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "Windows.old")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "x"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.VolumeCaches = modules.NewFakeVolumeStore()
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.windowsold", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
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

func TestWindowsOldExecuteRunsCleanmgrHandlers(t *testing.T) {
	store := modules.NewFakeVolumeStore()
	handlers := []string{"Previous Installations", "Temporary Setup Files", "Setup Log Files"}
	for _, key := range append(append([]string{}, handlers...), "Other Handler") {
		if err := store.Set(key, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Set("Other Handler", 2); err != nil {
		t.Fatal(err)
	}

	during := map[string]uint32{}
	runner := &modules.FakeRunner{OnRun: func() {
		for _, key := range append(append([]string{}, handlers...), "Other Handler") {
			value, _, _ := store.Get(key)
			during[key] = value
		}
	}}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.VolumeCaches = store
	path := filepath.Join(env.Paths.SystemDrive, "Windows.old")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "x"), []byte("1234"), 0o644); err != nil {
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
	if err != nil {
		t.Fatal(err)
	}
	if runner.Last.Exe != "cleanmgr.exe" {
		t.Fatalf("unexpected executable: %+v", runner.Last)
	}
	if !strings.Contains(strings.Join(runner.Last.Args, " "), "/sagerun:") {
		t.Fatalf("cleanmgr must run a sagerun: %+v", runner.Last)
	}
	for _, key := range handlers {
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
	if report.Affected != 1 || len(report.Errors) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestWindowsOldPreviewDescribesCleanmgr(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "Windows.old")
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
	const want = "将打开 Windows 磁盘清理处理器清理以前的 Windows 安装/临时安装文件"
	if !strings.Contains(preview, want) {
		t.Fatalf("preview does not describe the cleanmgr action: %q", preview)
	}
	if !strings.Contains(preview, "Previous Installations") || !strings.Contains(preview, "Temporary Setup Files") || !strings.Contains(preview, "Setup Log Files") {
		t.Fatalf("preview does not list the handlers: %q", preview)
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("preview executed commands: %+v", runner.Runs)
	}
}

func TestWindowsOldExecuteRejectsUnknownItem(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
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

func TestWindowsOldExecuteRequiresAdministrator(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "Windows.old")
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

func TestWindowsOldExecuteRequiresVolumeStore(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.VolumeCaches = nil
	path := filepath.Join(env.Paths.SystemDrive, "Windows.old")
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

func TestWindowsOldMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "system.windowsold" || meta.Group != maintenance.GroupSystem {
		t.Fatalf("unexpected identity: %+v", meta)
	}
	if meta.Risk != maintenance.RiskHigh || !meta.RequiresAdmin {
		t.Fatalf("unexpected risk/admin: %+v", meta)
	}
	if meta.DefaultScan || meta.SupportsBackup {
		t.Fatalf("windows.old must be opt-in and not backed up: %+v", meta)
	}
	if len(meta.Actions) != 1 || meta.Actions[0].Name != actionClean || meta.Actions[0].Label == "" {
		t.Fatalf("unexpected actions: %+v", meta.Actions)
	}
}
