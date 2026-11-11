package deliveryoptimization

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

func TestDeliveryOptimizationUsesOfficialCmdlet(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	mod := New()
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{IsAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("expected one item, got %+v", result)
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "system.deliveryoptimization", ItemIDs: []string{result.Items[0].ID}, Action: "clean",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if runner.Last.Exe != "powershell.exe" || !strings.Contains(strings.Join(runner.Last.Args, " "), "Delete-DeliveryOptimizationCache") {
		t.Fatalf("unexpected command: %+v", runner.Last)
	}
	if report.Affected != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestDeliveryOptimizationScanReportsCacheSize(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	cache := cachePath(env)
	if cache == "" {
		t.Fatal("cache path not resolved")
	}
	if err := os.MkdirAll(filepath.Join(cache, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "download.bin"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "nested", "log.txt"), []byte("abcd"), 0o644); err != nil {
		t.Fatal(err)
	}

	mod := New()
	first, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Available || first.Bytes != 9 || first.ItemCount != 1 {
		t.Fatalf("unexpected scan: %+v", first)
	}
	item := first.Items[0]
	if item.Path != cache || item.Bytes != 9 {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.Risk != maintenance.RiskLow || !item.RequiresAdmin {
		t.Fatalf("unexpected item risk/admin: %+v", item)
	}
	if item.ID != maintenance.StableID(moduleID, "cache", strings.ToLower(filepath.Clean(cache))) {
		t.Fatalf("unstable item ID: %q", item.ID)
	}

	second, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.Items[0].ID != item.ID {
		t.Fatalf("item ID changed between scans: %q != %q", second.Items[0].ID, item.ID)
	}
}

func TestDeliveryOptimizationPreviewDoesNotExecute(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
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
	if !strings.Contains(preview, "powershell.exe") || !strings.Contains(preview, "Delete-DeliveryOptimizationCache -Force") {
		t.Fatalf("preview does not describe the command: %q", preview)
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("preview executed commands: %+v", runner.Runs)
	}
}

func TestDeliveryOptimizationRejectsUnknownItem(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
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

func TestDeliveryOptimizationRequiresAdministrator(t *testing.T) {
	runner := &modules.FakeRunner{}
	env := modules.NewEnv(t, runner)
	env.IsAdmin = false
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("scan must still report the cache: %+v", result)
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

func TestDeliveryOptimizationCommandFailureIsReported(t *testing.T) {
	runner := &modules.FakeRunner{
		Err:    errors.New("exit status 1"),
		Output: maintenance.CommandOutput{ExitCode: 1, Stderr: "access denied"},
	}
	env := modules.NewEnv(t, runner)
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID, ItemIDs: []string{result.Items[0].ID}, Action: actionClean,
	}, nil)
	if err == nil {
		t.Fatal("command failure must return an error")
	}
	if report.Affected != 0 || len(report.Errors) == 0 {
		t.Fatalf("command failure not reported: %+v", report)
	}
	if !strings.Contains(report.Errors[0], "access denied") {
		t.Fatalf("command stderr missing from report: %+v", report.Errors)
	}
}
