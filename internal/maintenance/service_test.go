package maintenance

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// recordingModule is a configurable Module used by the service tests.
type recordingModule struct {
	meta      Meta
	scanFn    func(context.Context, *Env, ScanOptions, func(Progress)) (ModuleResult, error)
	executeFn func(context.Context, *Env, ExecuteRequest, func(Progress)) (Report, error)
	previewFn func(context.Context, *Env, ExecuteRequest) (string, error)
}

func (m recordingModule) Meta() Meta { return m.meta }

func (m recordingModule) Scan(ctx context.Context, env *Env, opts ScanOptions, progress func(Progress)) (ModuleResult, error) {
	if m.scanFn == nil {
		return ModuleResult{}, nil
	}
	return m.scanFn(ctx, env, opts, progress)
}

func (m recordingModule) Execute(ctx context.Context, env *Env, req ExecuteRequest, progress func(Progress)) (Report, error) {
	if m.executeFn == nil {
		return Report{}, nil
	}
	return m.executeFn(ctx, env, req, progress)
}

func (m recordingModule) Preview(ctx context.Context, env *Env, req ExecuteRequest) (string, error) {
	if m.previewFn == nil {
		return "", nil
	}
	return m.previewFn(ctx, env, req)
}

// restoringModule adds BackupRestorer to recordingModule.
type restoringModule struct {
	recordingModule
	restoreFn func(context.Context, *Env, Backup, Manifest) (Report, error)
}

func (m restoringModule) Restore(ctx context.Context, env *Env, backup Backup, manifest Manifest) (Report, error) {
	if m.restoreFn == nil {
		return Report{}, errors.New("restore not configured")
	}
	return m.restoreFn(ctx, env, backup, manifest)
}

func TestServiceRejectsUnscannedExecution(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	svc, err := NewService(env, stubModule{meta: Meta{
		ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
		Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := svc.Execute(context.Background(), ExecuteRequest{ModuleID: "system.a", ItemIDs: []string{"missing"}, Action: "clean"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Errors) == 0 {
		t.Fatalf("unscanned ID must be skipped: %+v", report)
	}
}

func TestServiceRejectsAdminItemForNonAdmin(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	svc, _ := NewService(env, stubModule{meta: Meta{
		ID: "system.a", Group: GroupSystem, Name: "A", Risk: "high",
		Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
	}})
	svc.session.Put("system.a", []Item{{ID: "i", RequiresAdmin: true}})
	report, _ := svc.Execute(context.Background(), ExecuteRequest{ModuleID: "system.a", ItemIDs: []string{"i"}, Action: "clean"}, nil)
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != "requires_admin" {
		t.Fatalf("admin item must be skipped: %+v", report)
	}
}

func TestServiceRejectsAdminModuleForNonAdmin(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	svc, err := NewService(env, stubModule{meta: Meta{
		ID: "system.a", Group: GroupSystem, Name: "A", Risk: "high", RequiresAdmin: true,
		Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	svc.session.Put("system.a", []Item{{ID: "i"}})
	report, err := svc.Execute(context.Background(), ExecuteRequest{ModuleID: "system.a", ItemIDs: []string{"i"}, Action: "clean"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != "requires_admin" {
		t.Fatalf("module-level admin requirement must be enforced: %+v", report)
	}
}

func TestServiceScanUsesDefaultModulesAndScanOptions(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	env.Exclusions = []string{`C:\Keep`}

	var gotOpts []ScanOptions
	var scannedB bool
	modA := recordingModule{
		meta: Meta{
			ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low", DefaultScan: true,
			Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
		},
		scanFn: func(_ context.Context, _ *Env, opts ScanOptions, progress func(Progress)) (ModuleResult, error) {
			gotOpts = append(gotOpts, opts)
			if progress != nil {
				progress(Progress{ScannedItems: 1, ScannedBytes: 12})
			}
			return ModuleResult{
				Available: true, Bytes: 12, ItemCount: 1,
				Items: []Item{{ID: "i", Bytes: 12}},
			}, nil
		},
	}
	modB := recordingModule{
		meta: Meta{
			ID: "system.b", Group: GroupSystem, Name: "B", Risk: "low", DefaultScan: false,
			Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
		},
		scanFn: func(context.Context, *Env, ScanOptions, func(Progress)) (ModuleResult, error) {
			scannedB = true
			return ModuleResult{}, nil
		},
	}
	svc, err := NewService(env, modA, modB)
	if err != nil {
		t.Fatal(err)
	}

	var progress []Progress
	result, err := svc.Scan(context.Background(), MaintenanceScanRequest{
		Options: map[string]string{"olderThanDays": "30", "includeMicrosoftTasks": "true"},
	}, func(p Progress) { progress = append(progress, p) })
	if err != nil {
		t.Fatal(err)
	}
	if scannedB {
		t.Fatal("non-default module must not be scanned by a quick scan")
	}
	if len(result.Modules) != 1 || result.Modules[0].ModuleID != "system.a" {
		t.Fatalf("unexpected modules: %+v", result.Modules)
	}
	if result.Modules[0].Meta.ID != "system.a" {
		t.Fatalf("module meta not filled: %+v", result.Modules[0])
	}
	if result.TotalBytes != 12 || result.TotalItems != 1 {
		t.Fatalf("totals not aggregated: %+v", result)
	}
	if len(gotOpts) != 1 {
		t.Fatalf("scan called %d times", len(gotOpts))
	}
	opts := gotOpts[0]
	if opts.IsAdmin || opts.OlderThanDays != 30 || !opts.IncludeMicrosoftTasks {
		t.Fatalf("unexpected scan options: %+v", opts)
	}
	if len(opts.Exclusions) != 1 || opts.Exclusions[0] != `C:\Keep` {
		t.Fatalf("exclusions not propagated: %+v", opts.Exclusions)
	}
	if !svc.session.Allows("system.a", "i", env.Now()) {
		t.Fatal("scanned items must be written to the session")
	}
	if len(progress) != 1 || progress[0].ModuleID != "system.a" || progress[0].Phase != "scan" {
		t.Fatalf("progress not annotated: %+v", progress)
	}

	// An empty options map must fall back to the 90-day default.
	if _, err := svc.Scan(context.Background(), MaintenanceScanRequest{}, nil); err != nil {
		t.Fatal(err)
	}
	if len(gotOpts) != 2 || gotOpts[1].OlderThanDays != 90 || gotOpts[1].IncludeMicrosoftTasks {
		t.Fatalf("defaults not applied: %+v", gotOpts)
	}
}

func TestServiceScanRejectsInvalidOptions(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	svc, err := NewService(env)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Scan(context.Background(), MaintenanceScanRequest{
		Options: map[string]string{"olderThanDays": "many"},
	}, nil); err == nil {
		t.Fatal("invalid olderThanDays must be rejected")
	}
	if _, err := svc.Scan(context.Background(), MaintenanceScanRequest{Modules: []string{"system.missing"}}, nil); err == nil {
		t.Fatal("unknown module must be rejected")
	}
}

func TestServiceScanCanceledBeforeStart(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	called := false
	svc, err := NewService(env, recordingModule{
		meta: Meta{
			ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low", DefaultScan: true,
			Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
		},
		scanFn: func(context.Context, *Env, ScanOptions, func(Progress)) (ModuleResult, error) {
			called = true
			return ModuleResult{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := svc.Scan(ctx, MaintenanceScanRequest{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Canceled || called {
		t.Fatalf("pre-canceled scan must stop immediately: %+v", result)
	}
}

func TestServiceExecutePassesOnlySessionItems(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	var gotReq ExecuteRequest
	var progress []Progress
	mod := recordingModule{
		meta: Meta{
			ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
			Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
		},
		executeFn: func(_ context.Context, _ *Env, req ExecuteRequest, emit func(Progress)) (Report, error) {
			gotReq = req
			if emit != nil {
				emit(Progress{ScannedItems: 2})
			}
			return Report{Affected: 1, FreedBytes: 5}, nil
		},
	}
	svc, err := NewService(env, mod)
	if err != nil {
		t.Fatal(err)
	}
	svc.session.Put("system.a", []Item{{ID: "a"}, {ID: "b"}})

	report, err := svc.Execute(context.Background(), ExecuteRequest{
		ModuleID: "system.a",
		ItemIDs:  []string{"a", "missing", "b", "a"},
		Action:   "clean",
	}, func(p Progress) { progress = append(progress, p) })
	if err != nil {
		t.Fatal(err)
	}
	if len(gotReq.ItemIDs) != 2 || gotReq.ItemIDs[0] != "a" || gotReq.ItemIDs[1] != "b" {
		t.Fatalf("only session IDs must reach the module: %+v", gotReq)
	}
	if report.Affected != 1 || report.FreedBytes != 5 || report.ModuleID != "system.a" || report.Action != "clean" {
		t.Fatalf("report not preserved: %+v", report)
	}
	if len(report.Errors) != 1 || !strings.Contains(report.Errors[0], "missing") {
		t.Fatalf("unknown ID must be reported: %+v", report.Errors)
	}
	if len(progress) != 1 || progress[0].ModuleID != "system.a" || progress[0].Phase != "execute" {
		t.Fatalf("execute progress not annotated: %+v", progress)
	}
}

func TestServiceExecuteValidatesRequest(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	svc, err := NewService(env, stubModule{meta: Meta{
		ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
		Actions: []ActionSpec{{
			Name: "clean", Label: "清理",
			Options: []OptionSpec{{Key: "resetBase", Type: OptionBool}},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	cases := []ExecuteRequest{
		{ModuleID: "system.missing", Action: "clean"},
		{ModuleID: "system.a", Action: "delete"},
		{ModuleID: "system.a", Action: "clean", Options: map[string]string{"unknown": "1"}},
		{ModuleID: "system.a", Action: "clean", Options: map[string]string{"resetBase": "maybe"}},
	}
	for _, req := range cases {
		if _, err := svc.Execute(context.Background(), req, nil); err == nil {
			t.Fatalf("request %+v must be rejected", req)
		}
	}
}

func TestServicePreviewRequiresScannedItems(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	previewed := false
	mod := recordingModule{
		meta: Meta{
			ID: "system.a", Group: GroupSystem, Name: "A", Risk: "high",
			Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
		},
		previewFn: func(_ context.Context, _ *Env, req ExecuteRequest) (string, error) {
			previewed = true
			return "将执行: " + req.Action, nil
		},
	}
	svc, err := NewService(env, mod)
	if err != nil {
		t.Fatal(err)
	}
	req := ExecuteRequest{ModuleID: "system.a", ItemIDs: []string{"i"}, Action: "clean"}
	if _, err := svc.Preview(context.Background(), req); err == nil {
		t.Fatal("preview must reject unscanned items")
	}
	if previewed {
		t.Fatal("module preview must not run for unscanned items")
	}

	svc.session.Put("system.a", []Item{{ID: "i"}})
	text, err := svc.Preview(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if text != "将执行: clean" || !previewed {
		t.Fatalf("preview not delegated: %q", text)
	}
}

func TestServiceRestoreBackupDispatchesToModule(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileBackupStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("registry.residue", "test", map[string][]byte{"item-0001.json": []byte(`{}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}

	env := NewEnv(nil, nil, NewExecRunner(), store, DefaultPaths(), false)
	var restored Backup
	mod := restoringModule{
		recordingModule: recordingModule{meta: Meta{
			ID: "registry.residue", Group: GroupRegistry, Name: "残留", Risk: "high",
			Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
		}},
		restoreFn: func(_ context.Context, _ *Env, b Backup, manifest Manifest) (Report, error) {
			restored = b
			if manifest.ID != b.ID {
				t.Fatalf("manifest ID %q does not match backup %q", manifest.ID, b.ID)
			}
			return Report{Affected: 2}, nil
		},
	}
	svc, err := NewService(env, mod)
	if err != nil {
		t.Fatal(err)
	}
	backups, err := svc.Backups()
	if err != nil || len(backups) != 1 || backups[0].ID != backup.ID {
		t.Fatalf("unexpected backups: %+v %v", backups, err)
	}
	report, err := svc.RestoreBackup(context.Background(), backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 2 || report.ModuleID != "registry.residue" || report.BackupID != backup.ID {
		t.Fatalf("restore report not normalized: %+v", report)
	}
	if restored.ID != backup.ID {
		t.Fatalf("wrong backup dispatched: %+v", restored)
	}

	if _, err := svc.RestoreBackup(context.Background(), "missing"); err == nil {
		t.Fatal("unknown backup must be rejected")
	}
}

func TestServiceRestoreBackupRequiresRestorer(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileBackupStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("system.a", "test", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnv(nil, nil, NewExecRunner(), store, DefaultPaths(), false)
	svc, err := NewService(env, stubModule{meta: Meta{
		ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
		Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RestoreBackup(context.Background(), backup.ID); err == nil {
		t.Fatal("module without BackupRestorer must be rejected")
	}
}

func TestServiceDeleteBackupRemovesOnlyRequestedBackup(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.Create("system.a", "first", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Create("system.a", "second", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	env := NewEnv(nil, nil, NewExecRunner(), store, DefaultPaths(), false)
	svc, err := NewService(env, stubModule{meta: Meta{
		ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
		Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
	}})
	if err != nil {
		t.Fatal(err)
	}

	if err := svc.DeleteBackup(first.ID); err != nil {
		t.Fatal(err)
	}
	backups, err := svc.Backups()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 || backups[0].ID != second.ID {
		t.Fatalf("unexpected remaining backups: %+v", backups)
	}
	if err := svc.DeleteBackup("missing"); err == nil {
		t.Fatal("unknown backup must be rejected")
	}
	if _, err := os.Stat(first.Dir); !os.IsNotExist(err) {
		t.Fatalf("deleted backup directory must be gone, stat err = %v", err)
	}
	if _, err := os.Stat(second.Dir); err != nil {
		t.Fatalf("unrelated backup must remain: %v", err)
	}
}

func TestServiceDeleteBackupRequiresStore(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	svc, err := NewService(env, stubModule{meta: Meta{
		ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
		Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteBackup("any"); err == nil {
		t.Fatal("missing backup store must be rejected")
	}
}

func TestNewServiceRejectsNilEnvAndDuplicateModules(t *testing.T) {
	if _, err := NewService(nil); err == nil {
		t.Fatal("nil env must be rejected")
	}
	meta := Meta{
		ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
		Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
	}
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	if _, err := NewService(env, stubModule{meta: meta}, stubModule{meta: meta}); err == nil {
		t.Fatal("duplicate module IDs must be rejected")
	}
}

func TestServiceExecuteCanceledContextMarksReport(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	mod := recordingModule{
		meta: Meta{
			ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low",
			Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
		},
		executeFn: func(ctx context.Context, _ *Env, _ ExecuteRequest, _ func(Progress)) (Report, error) {
			return Report{Affected: 1}, ctx.Err()
		},
	}
	svc, err := NewService(env, mod)
	if err != nil {
		t.Fatal(err)
	}
	svc.session.Put("system.a", []Item{{ID: "i"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report, err := svc.Execute(ctx, ExecuteRequest{ModuleID: "system.a", ItemIDs: []string{"i"}, Action: "clean"}, nil)
	if err != nil {
		t.Fatalf("cancellation must be reported in the report, not as an error: %v", err)
	}
	if !report.Canceled || report.Affected != 1 {
		t.Fatalf("canceled report not marked: %+v", report)
	}
}

func TestServiceScanUsesRegistrationOrder(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	var order []string
	makeModule := func(id string) recordingModule {
		return recordingModule{
			meta: Meta{
				ID: id, Group: GroupSystem, Name: id, Risk: "low", DefaultScan: true,
				Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
			},
			scanFn: func(context.Context, *Env, ScanOptions, func(Progress)) (ModuleResult, error) {
				order = append(order, id)
				return ModuleResult{Available: true}, nil
			},
		}
	}
	svc, err := NewService(env, makeModule("system.b"), makeModule("system.a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Scan(context.Background(), MaintenanceScanRequest{Modules: []string{"system.a", "system.b"}}, nil); err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != "system.b" || order[1] != "system.a" {
		t.Fatalf("scan must follow registration order, got %v", order)
	}
}

func TestServiceModuleListPreservesRegistrationOrder(t *testing.T) {
	env := NewEnv(nil, nil, NewExecRunner(), nil, DefaultPaths(), false)
	svc, err := NewService(env,
		stubModule{meta: Meta{ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low", Actions: []ActionSpec{{Name: "clean", Label: "清理"}}}},
		stubModule{meta: Meta{ID: "files.b", Group: GroupFiles, Name: "B", Risk: "low", Actions: []ActionSpec{{Name: "recycle", Label: "回收"}}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	modules := svc.Modules()
	if len(modules) != 2 || modules[0].ID != "system.a" || modules[1].ID != "files.b" {
		t.Fatalf("unexpected module list: %+v", modules)
	}
	modules[0].ID = "mutated"
	if again := svc.Modules(); again[0].ID != "system.a" {
		t.Fatal("Modules must return a copy")
	}
}
