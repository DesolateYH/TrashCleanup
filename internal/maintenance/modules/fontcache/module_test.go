package fontcache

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

func createFontCache(t *testing.T, env *maintenance.Env) (string, int64) {
	t.Helper()
	root := fontCachePath(env)
	if root == "" {
		t.Fatal("font cache path not resolved")
	}
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "FontCache.dat"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "cache.tmp"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, 8
}

func TestFontCacheScanReportsSize(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root, want := createFontCache(t, env)

	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Available || result.Bytes != want || result.ItemCount != 1 || len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	item := result.Items[0]
	if item.Path != root || item.Bytes != want {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.Risk != maintenance.RiskMedium || !item.RequiresAdmin {
		t.Fatalf("unexpected item risk/admin: %+v", item)
	}
	if item.ID != maintenance.StableID(moduleID, "cache", strings.ToLower(filepath.Clean(root))) {
		t.Fatalf("unstable item ID: %q", item.ID)
	}
}

func TestFontCacheScanUnavailableWhenMissing(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Available || len(result.Items) != 0 || result.UnavailableReason == "" {
		t.Fatalf("missing font cache must be unavailable: %+v", result)
	}
}

func TestFontCacheScanUnavailableWithoutWindowsDir(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.WindowsDir = ""
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Available {
		t.Fatalf("missing WindowsDir must be unavailable: %+v", result)
	}
}

func TestFontCacheExecuteStopsDeletesAndStarts(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	root, want := createFontCache(t, env)
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(runner.Runs) != 2 {
		t.Fatalf("expected stop and start, got %+v", runner.Runs)
	}
	if runner.Runs[0].Exe != "sc.exe" || strings.Join(runner.Runs[0].Args, " ") != "stop FontCache" {
		t.Fatalf("unexpected stop command: %+v", runner.Runs[0])
	}
	if runner.Runs[1].Exe != "sc.exe" || strings.Join(runner.Runs[1].Args, " ") != "start FontCache" {
		t.Fatalf("unexpected start command: %+v", runner.Runs[1])
	}
	if report.Affected != 1 || report.FreedBytes != want {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, "FontCache.dat")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache file still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "nested")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nested cache directory still present: %v", err)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		t.Fatalf("font cache directory must be kept: %v", err)
	}
}

func TestFontCacheStopFailureAborts(t *testing.T) {
	runner := &modules.FakeRunner{
		Err:    errors.New("exit status 5"),
		Output: maintenance.CommandOutput{ExitCode: 5, Stderr: "Access is denied."},
	}
	env := modules.NewEnv(t, runner)
	root, _ := createFontCache(t, env)
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("stop failure must return an error")
	}
	if len(runner.Runs) != 1 || strings.Join(runner.Runs[0].Args, " ") != "stop FontCache" {
		t.Fatalf("stop failure must not run other commands: %+v", runner.Runs)
	}
	if report.Affected != 0 || len(report.Errors) == 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, "FontCache.dat")); err != nil {
		t.Fatalf("stop failure must keep cache files: %v", err)
	}
}

func TestFontCacheAlreadyStoppedServiceContinues(t *testing.T) {
	runner := &modules.FakeRunner{}
	runner.OnRun = func() {
		if len(runner.Runs) == 1 {
			// sc.exe returns ERROR_SERVICE_NOT_ACTIVE (1062) when FontCache is
			// demand-started and not currently running.
			runner.Output = maintenance.CommandOutput{
				ExitCode: 1062,
				Stderr:   "The service has not been started.",
			}
			runner.Err = errors.New("exit status 1062")
			return
		}
		runner.Output = maintenance.CommandOutput{}
		runner.Err = nil
	}
	env := modules.NewEnv(t, runner)
	root, want := createFontCache(t, env)
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err != nil {
		t.Fatalf("already-stopped service must not abort: %v", err)
	}
	if len(runner.Runs) != 2 {
		t.Fatalf("expected stop and start, got %+v", runner.Runs)
	}
	if strings.Join(runner.Runs[0].Args, " ") != "stop FontCache" || strings.Join(runner.Runs[1].Args, " ") != "start FontCache" {
		t.Fatalf("unexpected command order: %+v", runner.Runs)
	}
	if report.Affected != 1 || report.FreedBytes != want {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, "FontCache.dat")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache file should have been deleted: %v", err)
	}
}

func TestFontCacheStartFailureIsReportedAfterDelete(t *testing.T) {
	runner := &modules.FakeRunner{}
	runs := 0
	runner.OnRun = func() {
		runs++
		if runs == 2 {
			runner.Err = errors.New("start failed")
		}
	}
	env := modules.NewEnv(t, runner)
	root, want := createFontCache(t, env)
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("start failure must return an error")
	}
	if len(runner.Runs) != 2 {
		t.Fatalf("service must be started even after deletion work: %+v", runner.Runs)
	}
	if report.Affected != 0 || report.FreedBytes != want || len(report.Errors) == 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, "FontCache.dat")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache file should have been deleted: %v", err)
	}
}

func TestFontCacheRequiresAdministrator(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.IsAdmin = false
	createFontCache(t, env)
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("non-administrator execution must be rejected")
	}
	if report.Affected != 0 || len(runner.Runs) != 0 {
		t.Fatalf("unexpected execution: %+v %+v", report, runner.Runs)
	}
}

func TestFontCachePreviewDoesNotExecute(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	createFontCache(t, env)
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview, "sc.exe stop FontCache") || !strings.Contains(preview, "sc.exe start FontCache") {
		t.Fatalf("preview does not describe the commands: %q", preview)
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("preview executed commands: %+v", runner.Runs)
	}
}

func TestFontCacheRejectsUnknownItem(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	createFontCache(t, env)
	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{"bogus"}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("unknown item must be rejected")
	}
	if report.Affected != 0 || len(runner.Runs) != 0 {
		t.Fatalf("unexpected execution: %+v %+v", report, runner.Runs)
	}
}
