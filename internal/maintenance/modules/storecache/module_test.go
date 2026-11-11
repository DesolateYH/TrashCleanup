package storecache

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

func TestStoreCacheScanRequiresStorePackage(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	mod := New()

	missing, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if missing.Available || missing.ItemCount != 0 || len(missing.Items) != 0 {
		t.Fatalf("missing Store package must be unavailable: %+v", missing)
	}
	if missing.UnavailableReason == "" {
		t.Fatal("unavailable reason is empty")
	}

	path := storePath(env)
	if err := os.MkdirAll(filepath.Join(path, "LocalCache"), 0o755); err != nil {
		t.Fatal(err)
	}
	ready, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ready.Available || ready.ItemCount != 1 || len(ready.Items) != 1 {
		t.Fatalf("existing Store package must be available: %+v", ready)
	}
	if ready.Items[0].Path != path {
		t.Fatalf("unexpected item path: %+v", ready.Items[0])
	}
}

func TestStoreCacheRunsWsreset(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	if err := os.MkdirAll(storePath(env), 0o755); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	if result.Meta.RequiresAdmin {
		t.Fatal("Store cache must not require administrator rights")
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if runner.Last.Exe != "wsreset.exe" {
		t.Fatalf("unexpected command: %+v", runner.Last)
	}
	if report.Affected != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestStoreCacheScanUnavailableWithoutLocalAppData(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Paths.LocalAppData = ""
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Available {
		t.Fatalf("missing LocalAppData must be unavailable: %+v", result)
	}
}

func TestStoreCachePreviewDoesNotExecute(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	if err := os.MkdirAll(storePath(env), 0o755); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview, "wsreset.exe") {
		t.Fatalf("preview does not describe the command: %q", preview)
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("preview executed commands: %+v", runner.Runs)
	}
}

func TestStoreCacheRejectsUnknownItem(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	if err := os.MkdirAll(storePath(env), 0o755); err != nil {
		t.Fatal(err)
	}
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

func TestStoreCacheRevalidatesStorePackage(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	if err := os.MkdirAll(storePath(env), 0o755); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("scan failed: %+v %v", result, err)
	}
	if err := os.RemoveAll(storePath(env)); err != nil {
		t.Fatal(err)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("missing target must be rejected")
	}
	if report.Affected != 0 || len(runner.Runs) != 0 || len(report.Errors) == 0 {
		t.Fatalf("unexpected execution: %+v %+v", report, runner.Runs)
	}
}

func TestStoreCacheCommandFailureIsReported(t *testing.T) {
	runner := &modules.FakeRunner{Err: errors.New("wsreset failed")}
	env := modules.NewEnv(t, runner)
	if err := os.MkdirAll(storePath(env), 0o755); err != nil {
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
		t.Fatal("command failure must return an error")
	}
	if report.Affected != 0 || len(report.Errors) == 0 {
		t.Fatalf("command failure not reported: %+v", report)
	}
}
