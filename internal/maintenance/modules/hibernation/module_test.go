package hibernation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trashcleanup/internal/maintenance"
	modules "trashcleanup/internal/maintenance/modules"
)

func TestHibernationMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "system.hibernation" || meta.Group != maintenance.GroupSystem {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if meta.Risk != maintenance.RiskMedium || !meta.RequiresAdmin || !meta.DefaultScan || meta.SupportsBackup {
		t.Fatalf("unexpected flags: %+v", meta)
	}
	if len(meta.Actions) != 1 || meta.Actions[0].Name != actionClean {
		t.Fatalf("unexpected actions: %+v", meta.Actions)
	}
}

func TestHibernationScanAndExecute(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "hiberfil.sys")
	if err := os.WriteFile(path, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 || result.Bytes != 4096 {
		t.Fatalf("unexpected: %+v %v", result, err)
	}
	if result.Items[0].Path != path || result.Items[0].SelectedByDefault {
		t.Fatalf("unexpected item: %+v", result.Items[0])
	}
	if !result.Available {
		t.Fatalf("module must be available: %+v", result)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.hibernation", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if runner.Last.Exe != "powercfg.exe" || strings.Join(runner.Last.Args, " ") != "/hibernate off" {
		t.Fatalf("unexpected command: %+v", runner.Last)
	}
	if runner.Last.Timeout <= 0 || runner.Last.Timeout > time.Minute {
		t.Fatalf("unexpected timeout: %v", runner.Last.Timeout)
	}
	if report.Affected != 1 || !strings.Contains(report.RestoreHint, "powercfg /hibernate on") {
		t.Fatalf("unexpected report: %+v", report)
	}
	// The fake runner does not remove the file, so no space can be claimed.
	if report.FreedBytes != 0 {
		t.Fatalf("freed bytes must only be reported when the file is gone: %+v", report)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal("module must never delete hiberfil.sys itself")
	}
}

func TestHibernationScanWithoutFile(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = t.TempDir()
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 || result.Bytes != 0 || result.ItemCount != 0 {
		t.Fatalf("expected no items: %+v", result)
	}
	if !result.Available {
		t.Fatalf("module must stay available without hiberfil.sys: %+v", result)
	}
}

func TestHibernationScanIgnoresLookalikes(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = t.TempDir()
	for _, name := range []string{"hiberfil.sys.bak", "old-hiberfil.sys"} {
		if err := os.WriteFile(filepath.Join(env.Paths.SystemDrive, name), make([]byte, 8), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 {
		t.Fatalf("only hiberfil.sys may be scanned: %+v", result)
	}
}

func TestHibernationScanUnavailableWithoutSystemDrive(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = ""
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatalf("missing system drive must not fail the scan: %v", err)
	}
	if result.Available || result.UnavailableReason == "" {
		t.Fatalf("module must report itself unavailable: %+v", result)
	}
}

func TestHibernationExecuteFreedBytesWhenFileGone(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "hiberfil.sys")
	if err := os.WriteFile(path, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	runner.OnRun = func() {
		if err := os.Remove(path); err != nil {
			t.Fatalf("remove hiberfil.sys: %v", err)
		}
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
	if report.FreedBytes != 4096 || report.Affected != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(report.Warnings) != 0 || len(report.Errors) != 0 {
		t.Fatalf("unexpected warnings/errors: %+v", report)
	}
}

func TestHibernationExecuteRequiresAdmin(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	env.IsAdmin = false
	path := filepath.Join(env.Paths.SystemDrive, "hiberfil.sys")
	if err := os.WriteFile(path, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("non-admin execution must be rejected")
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("no command may run without admin rights: %+v", runner.Runs)
	}
	if len(report.Errors) == 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestHibernationExecuteSkipsUnknownItems(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{"unknown"}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("a request without known items must fail")
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("no command may run: %+v", runner.Runs)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].ID != "unknown" {
		t.Fatalf("unknown items must be skipped: %+v", report)
	}
}

func TestHibernationExecuteCommandFailure(t *testing.T) {
	runner := &modules.FakeRunner{Err: errors.New("powercfg failed")}
	env := modules.NewEnv(t, runner)
	env.Paths.SystemDrive = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "hiberfil.sys")
	if err := os.WriteFile(path, make([]byte, 4096), 0o644); err != nil {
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
		t.Fatal("command failure must return an error")
	}
	if report.Affected != 0 || report.FreedBytes != 0 || len(report.Errors) == 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal("failure must leave the file untouched")
	}
}

func TestHibernationPreviewMentionsSideEffects(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.SystemDrive = t.TempDir()
	path := filepath.Join(env.Paths.SystemDrive, "hiberfil.sys")
	if err := os.WriteFile(path, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"快速启动", "混合睡眠", "powercfg /hibernate on", path} {
		if !strings.Contains(preview, want) {
			t.Fatalf("preview missing %q: %s", want, preview)
		}
	}
}
