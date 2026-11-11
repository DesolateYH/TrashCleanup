package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trashcleanup/internal/cleaner"
	"trashcleanup/internal/config"
	"trashcleanup/internal/maintenance"
	"trashcleanup/internal/safety"
	"trashcleanup/internal/winutil"
)

func TestNormalizeCustomRulesAssignsUniqueIDs(t *testing.T) {
	rules := normalizeCustomRules([]config.CustomRule{
		{Name: " 第一个 ", Paths: []string{"D:\\Cache"}},
		{Name: "第二个", Paths: []string{"D:\\Cache2"}},
		{ID: "user.1", Name: "保留", Paths: []string{"D:\\Cache3"}},
	})
	if len(rules) != 3 {
		t.Fatalf("got %d rules", len(rules))
	}
	if rules[0].Name != "第一个" || rules[1].Name != "第二个" {
		t.Fatalf("names not trimmed: %+v", rules)
	}
	if !strings.HasPrefix(rules[0].ID, "user.") || !strings.HasPrefix(rules[1].ID, "user.") {
		t.Fatalf("missing generated IDs: %+v", rules)
	}
	if rules[0].ID == rules[1].ID {
		t.Fatal("generated IDs must be unique")
	}
	if rules[2].ID != "user.1" {
		t.Fatalf("existing ID should be preserved, got %q", rules[2].ID)
	}
}

func TestBuildWarnings(t *testing.T) {
	rules := []cleaner.Rule{{ID: "admin", Name: "管理员项", RequiresAdmin: true, Enabled: true}}
	warnings := buildWarnings(false, rules, []string{"chrome.exe"})
	if len(warnings) != 2 {
		t.Fatalf("got %d warnings: %v", len(warnings), warnings)
	}
	joined := strings.Join(warnings, "|")
	if !strings.Contains(joined, "chrome.exe") || !strings.Contains(joined, "管理员") {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if got := buildWarnings(true, rules, nil); len(got) != 0 {
		t.Fatalf("admin should not get privilege warning: %v", got)
	}
}

func TestSessionAllowList(t *testing.T) {
	app := NewApp()
	path := `C:\Temp\movie.mp4`
	app.addSessionPaths([]string{path})
	if !app.sessionAllows(path, time.Now()) {
		t.Fatal("recently scanned file should be allowed")
	}
	if app.sessionAllows(path, time.Now().Add(2*time.Hour)) {
		t.Fatal("expired file should not be allowed")
	}
	if app.sessionAllows(`C:\Temp\other.mp4`, time.Now()) {
		t.Fatal("unknown file should not be allowed")
	}
}

func newDeleteTestApp(t *testing.T) *App {
	t.Helper()
	app := NewApp()
	app.ctx = context.Background()
	app.policy = safety.NewPolicy()
	app.cfg = config.Default()
	return app
}

func writeTestFile(t *testing.T, path string) int64 {
	t.Helper()
	data := []byte("test-data")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return int64(len(data))
}

func TestDeleteFilesDeletesScannedTempFile(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "scanned.tmp")
	size := writeTestFile(t, path)
	app.addSessionPaths([]string{path})

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 1 || report.FreedBytes != size {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("scanned file should be deleted, stat err = %v", err)
	}
}

func TestDeleteFilesDefaultsToRecycle(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "scanned.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	called := false
	app.recycleFn = func(paths []string) (winutil.RecycleResult, error) {
		called = true
		return winutil.RecycleResult{Recycled: len(paths)}, nil
	}
	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if !called || report.DeletedFiles != 1 {
		t.Fatalf("default delete must recycle: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("fake recycle must not remove the file")
	}
}

func TestDeleteFilesRecycleErrorKeepsFileAndSession(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "recycle-error.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	app.recycleFn = func(paths []string) (winutil.RecycleResult, error) {
		return winutil.RecycleResult{Skipped: paths, Errors: []string{"recycle failed"}},
			errors.New("recycle failed")
	}

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.FreedBytes != 0 {
		t.Fatalf("failed recycle must not count as deleted: %+v", report)
	}
	if report.SkippedCount != 1 || len(report.Skipped) != 1 {
		t.Fatalf("failed recycle must be reported as skipped: %+v", report)
	}
	if len(report.Errors) == 0 || !strings.Contains(strings.Join(report.Errors, "|"), "recycle failed") {
		t.Fatalf("failed recycle must be reported as an error: %+v", report.Errors)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file must be kept after a failed recycle: %v", err)
	}
	canonical, err := safety.CanonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if !app.sessionAllows(canonical, time.Now()) {
		t.Fatal("session entry must be kept after a failed recycle")
	}
}

// TestDeleteFilesRecycleRefusalKeepsFile covers a native recycle that reports
// failure through RecycleResult without returning an error.
func TestDeleteFilesRecycleRefusalKeepsFile(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "not-recyclable.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	app.recycleFn = func(paths []string) (winutil.RecycleResult, error) {
		return winutil.RecycleResult{Skipped: paths, Errors: []string{"shell cannot recycle"}}, nil
	}

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.SkippedCount != 1 {
		t.Fatalf("refused recycle must be skipped: %+v", report)
	}
	if len(report.Errors) == 0 {
		t.Fatalf("refused recycle must populate Errors: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file must be kept after a refused recycle: %v", err)
	}
}

func TestDeleteFilesPermanentBypassesRecycle(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "permanent.tmp")
	size := writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	app.recycleFn = func([]string) (winutil.RecycleResult, error) {
		t.Fatal("Permanent=true must not call the recycle operation")
		return winutil.RecycleResult{}, nil
	}

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 1 || report.FreedBytes != size {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("permanent delete must remove the file, stat err = %v", err)
	}
}

func TestDeleteFilesRejectsUnscannedFile(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "unscanned.tmp")
	writeTestFile(t, path)

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.SkippedCount == 0 {
		t.Fatalf("unscanned file must be skipped: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("unscanned file must remain: %v", err)
	}
}

func TestDeleteFilesRejectsExpiredSessionEntry(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "expired.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	canonical, err := safety.CanonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	app.mu.Lock()
	app.fileSession[canonical] = time.Now().Add(-2 * time.Hour)
	app.mu.Unlock()

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.SkippedCount == 0 {
		t.Fatalf("expired session entry must be skipped: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expired file must remain: %v", err)
	}
}

func TestDeleteFilesRejectsExcludedFile(t *testing.T) {
	app := newDeleteTestApp(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "excluded.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	// DeleteFiles compares against canonical paths; build the exclusion from
	// the canonical directory so a short-name temp root cannot mask the check.
	canonicalDir, err := safety.CanonicalPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	app.mu.Lock()
	app.cfg.Exclusions = []string{canonicalDir + string(filepath.Separator)}
	app.mu.Unlock()

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.SkippedCount == 0 {
		t.Fatalf("excluded file must be skipped: %+v", report)
	}
	if len(report.Skipped) == 0 || report.Skipped[0].Reason != "排除项" {
		t.Fatalf("exclusion should be reported as the reason: %+v", report.Skipped)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("excluded file must remain: %v", err)
	}
}

func TestDeleteFilesDeduplicatesInputPaths(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "duplicate-input.tmp")
	size := writeTestFile(t, path)
	app.addSessionPaths([]string{path})

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path, path, path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 1 || report.FreedBytes != size || report.SkippedCount != 0 {
		t.Fatalf("duplicate input must delete once: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file should be deleted, stat err = %v", err)
	}
}

func TestValidateCustomRulesLockedRejectsProtectedPath(t *testing.T) {
	app := newDeleteTestApp(t)
	protected := os.Getenv("WINDIR")
	if protected == "" {
		protected = `C:\Windows`
	}
	cfg := config.Default()
	cfg.CustomRules = []config.CustomRule{{
		ID: "user.1", Name: "系统目录", Paths: []string{protected},
		Include: []string{"**/*"}, DeleteMode: "contents", Risk: "medium", Enabled: true,
	}}
	if err := app.validateCustomRulesLocked(cfg); err == nil {
		t.Fatalf("custom rule rooted at protected path %q must be rejected", protected)
	}
}

type appMaintenanceModule struct {
	meta      maintenance.Meta
	scanFn    func(context.Context, func(maintenance.Progress)) (maintenance.ModuleResult, error)
	executeFn func(context.Context, maintenance.ExecuteRequest) (maintenance.Report, error)
	previewFn func(context.Context, maintenance.ExecuteRequest) (string, error)
}

func (m *appMaintenanceModule) Meta() maintenance.Meta { return m.meta }

func (m *appMaintenanceModule) Scan(ctx context.Context, _ *maintenance.Env, _ maintenance.ScanOptions, progress func(maintenance.Progress)) (maintenance.ModuleResult, error) {
	if m.scanFn == nil {
		return maintenance.ModuleResult{Available: true}, nil
	}
	return m.scanFn(ctx, progress)
}

func (m *appMaintenanceModule) Execute(ctx context.Context, _ *maintenance.Env, req maintenance.ExecuteRequest, _ func(maintenance.Progress)) (maintenance.Report, error) {
	if m.executeFn == nil {
		return maintenance.Report{}, nil
	}
	return m.executeFn(ctx, req)
}

func (m *appMaintenanceModule) Preview(ctx context.Context, _ *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if m.previewFn == nil {
		return "", nil
	}
	return m.previewFn(ctx, req)
}

func newMaintenanceTestApp(t *testing.T) *App {
	t.Helper()
	app := NewApp()
	app.ctx = context.Background()
	app.policy = safety.NewPolicy()
	app.cfg = config.Default()
	return app
}

func installTestMaintenanceService(t *testing.T, app *App, modules ...maintenance.Module) *maintenance.Service {
	t.Helper()
	env := maintenance.NewEnv(nil, nil, maintenance.NewExecRunner(), nil, maintenance.DefaultPaths(), false)
	svc, err := maintenance.NewService(env, modules...)
	if err != nil {
		t.Fatal(err)
	}
	app.maintenance = svc
	app.maintenanceEnv = env
	return svc
}

func TestAppInitMaintenanceWiresServiceAndBackups(t *testing.T) {
	app := newMaintenanceTestApp(t)
	dir := t.TempDir()
	app.initMaintenance(dir, true)

	if app.maintenance == nil || app.maintenanceEnv == nil {
		t.Fatal("maintenance service must be initialized")
	}
	if _, err := os.Stat(filepath.Join(dir, "backups")); err != nil {
		t.Fatalf("backup directory must be created: %v", err)
	}
	if app.maintenanceEnv.Backups == nil {
		t.Fatal("backup store must be wired into Env")
	}
	modules, err := app.GetMaintenanceModules()
	if err != nil {
		t.Fatal(err)
	}
	wantModules := []string{
		"system.deliveryoptimization",
		"system.storecache",
		"system.fontcache",
		"system.windowsold",
		"system.upgradeleftovers",
		"system.hibernation",
		"system.restorepoints",
		"system.componentstore",
		"startup.items",
		"registry.residue",
		"files.emptyfolders",
		"files.brokenshortcuts",
		"files.oldinstallers",
	}
	if len(modules) != len(wantModules) {
		t.Fatalf("unexpected module count: got %+v", modules)
	}
	for i, id := range wantModules {
		if modules[i].ID != id {
			t.Fatalf("module %d = %q, want %q", i, modules[i].ID, id)
		}
	}
	backups, err := app.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("fresh backup store must be empty, got %+v", backups)
	}
}

// TestAppSaveConfigUpdatesMaintenanceExclusions pins the link between saved
// configuration and the maintenance Env. The Env copies exclusions when it is
// built, so SaveConfig must refresh them or the next maintenance scan would
// keep using stale exclusions.
func TestAppSaveConfigUpdatesMaintenanceExclusions(t *testing.T) {
	// config.Save writes under os.UserConfigDir (AppData on Windows); redirect
	// it to a temporary directory so the test never touches real user config.
	t.Setenv("AppData", t.TempDir())
	app := newMaintenanceTestApp(t)
	app.initMaintenance(t.TempDir(), false)
	if app.maintenanceEnv == nil {
		t.Fatal("maintenance Env must be initialized")
	}
	app.maintenanceEnv.Exclusions = []string{`C:\Old\keep`}

	cfg := config.Default()
	cfg.Exclusions = []string{`C:\Temp\keep`}
	if _, err := app.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	if len(app.cfg.Exclusions) != 1 || app.cfg.Exclusions[0] != `C:\Temp\keep` {
		t.Fatalf("saved config exclusions = %v", app.cfg.Exclusions)
	}
	if len(app.maintenanceEnv.Exclusions) != 1 || app.maintenanceEnv.Exclusions[0] != `C:\Temp\keep` {
		t.Fatalf("maintenance env exclusions = %v, want the saved exclusion", app.maintenanceEnv.Exclusions)
	}

	// The Env must hold a copy: later caller mutations cannot change what the
	// next maintenance scan sees.
	cfg.Exclusions[0] = `C:\Changed\keep`
	if app.maintenanceEnv.Exclusions[0] != `C:\Temp\keep` {
		t.Fatalf("maintenance env aliases the saved slice: %v", app.maintenanceEnv.Exclusions)
	}
}

func TestAppDeleteBackupDelegatesToService(t *testing.T) {
	app := newMaintenanceTestApp(t)
	app.initMaintenance(t.TempDir(), true)
	if app.maintenanceEnv == nil || app.maintenanceEnv.Backups == nil {
		t.Fatal("backup store must be wired")
	}
	backup, err := app.maintenanceEnv.Backups.Create("system.a", "test", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteBackup(backup.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(backup.Dir); !os.IsNotExist(err) {
		t.Fatalf("deleted backup directory must be gone, stat err = %v", err)
	}
	backups, err := app.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("backup list must be empty after delete, got %+v", backups)
	}
	if err := app.DeleteBackup("missing"); err == nil {
		t.Fatal("unknown backup ID must be rejected")
	}
}

func TestAppInitMaintenancePrunesExpiredBackups(t *testing.T) {
	app := newMaintenanceTestApp(t)
	dir := t.TempDir()
	store, err := maintenance.NewFileBackupStore(filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("system.a", "old", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Age the manifest so the startup prune with the default 30-day retention
	// must remove it.
	manifestPath := filepath.Join(backup.Dir, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest maintenance.Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.CreatedAt = time.Now().AddDate(0, 0, -60)
	data, err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	app.initMaintenance(dir, true)

	if _, err := os.Stat(backup.Dir); !os.IsNotExist(err) {
		t.Fatalf("expired backup must be pruned at startup, stat err = %v", err)
	}
	backups, err := app.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("expired backup still listed: %+v", backups)
	}
}

func TestAppMaintenanceScanPreviewExecute(t *testing.T) {
	app := newMaintenanceTestApp(t)
	mod := &appMaintenanceModule{
		meta: maintenance.Meta{
			ID: "system.a", Group: maintenance.GroupSystem, Name: "A", Risk: maintenance.RiskLow,
			Actions: []maintenance.ActionSpec{{Name: "clean", Label: "清理"}},
		},
		scanFn: func(_ context.Context, progress func(maintenance.Progress)) (maintenance.ModuleResult, error) {
			if progress != nil {
				progress(maintenance.Progress{ScannedItems: 1, ScannedBytes: 10})
			}
			return maintenance.ModuleResult{
				Available: true, Bytes: 10, ItemCount: 1,
				Items: []maintenance.Item{{ID: "i", Bytes: 10}},
			}, nil
		},
		previewFn: func(context.Context, maintenance.ExecuteRequest) (string, error) {
			return "将清理 1 个条目", nil
		},
		executeFn: func(context.Context, maintenance.ExecuteRequest) (maintenance.Report, error) {
			return maintenance.Report{Affected: 1, FreedBytes: 10}, nil
		},
	}
	installTestMaintenanceService(t, app, mod)
	var events []string
	app.emitEvent = func(_ context.Context, name string, _ ...interface{}) {
		events = append(events, name)
	}

	scan, err := app.ScanMaintenance(maintenance.MaintenanceScanRequest{Modules: []string{"system.a"}})
	if err != nil {
		t.Fatal(err)
	}
	if scan.TaskID == "" || len(scan.Modules) != 1 || scan.Modules[0].ItemCount != 1 {
		t.Fatalf("unexpected scan result: %+v", scan)
	}

	req := maintenance.ExecuteRequest{ModuleID: "system.a", ItemIDs: []string{"i"}, Action: "clean"}
	preview, err := app.PreviewMaintenance(req)
	if err != nil {
		t.Fatal(err)
	}
	if preview != "将清理 1 个条目" {
		t.Fatalf("unexpected preview: %q", preview)
	}

	report, err := app.ExecuteMaintenance(req)
	if err != nil {
		t.Fatal(err)
	}
	if report.TaskID == "" || report.Affected != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	joined := strings.Join(events, "|")
	if !strings.Contains(joined, "maintenance:progress") || !strings.Contains(joined, "maintenance:done") {
		t.Fatalf("maintenance events missing: %v", events)
	}
}

func TestAppCancelMaintenanceStopsScan(t *testing.T) {
	app := newMaintenanceTestApp(t)
	started := make(chan struct{})
	mod := &appMaintenanceModule{
		meta: maintenance.Meta{
			ID: "system.a", Group: maintenance.GroupSystem, Name: "A", Risk: maintenance.RiskLow,
			Actions: []maintenance.ActionSpec{{Name: "clean", Label: "清理"}},
		},
		scanFn: func(ctx context.Context, _ func(maintenance.Progress)) (maintenance.ModuleResult, error) {
			close(started)
			<-ctx.Done()
			return maintenance.ModuleResult{}, ctx.Err()
		},
	}
	installTestMaintenanceService(t, app, mod)
	app.emitEvent = func(context.Context, string, ...interface{}) {}

	type scanOutcome struct {
		result maintenance.ScanResult
		err    error
	}
	outcome := make(chan scanOutcome, 1)
	go func() {
		result, err := app.ScanMaintenance(maintenance.MaintenanceScanRequest{Modules: []string{"system.a"}})
		outcome <- scanOutcome{result: result, err: err}
	}()
	<-started
	if err := app.CancelMaintenance(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-outcome:
		if got.err != nil {
			t.Fatalf("scan cancellation must not error: %v", got.err)
		}
		if !got.result.Canceled {
			t.Fatalf("scan must be marked canceled: %+v", got.result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CancelMaintenance did not stop the scan")
	}
}

func TestAppMaintenanceRequiresInitializedService(t *testing.T) {
	app := NewApp()
	if _, err := app.GetMaintenanceModules(); err == nil {
		t.Fatal("uninitialized service must fail")
	}
	if _, err := app.ScanMaintenance(maintenance.MaintenanceScanRequest{}); err == nil {
		t.Fatal("uninitialized service must fail")
	}
	if _, err := app.PreviewMaintenance(maintenance.ExecuteRequest{}); err == nil {
		t.Fatal("uninitialized service must fail")
	}
	if _, err := app.ExecuteMaintenance(maintenance.ExecuteRequest{}); err == nil {
		t.Fatal("uninitialized service must fail")
	}
	if _, err := app.ListBackups(); err == nil {
		t.Fatal("uninitialized service must fail")
	}
	if _, err := app.RestoreBackup("missing"); err == nil {
		t.Fatal("uninitialized service must fail")
	}
	if err := app.DeleteBackup("missing"); err == nil {
		t.Fatal("uninitialized service must fail")
	}
	if err := app.CancelMaintenance(); err != nil {
		t.Fatalf("cancel without an active task must succeed: %v", err)
	}
}
