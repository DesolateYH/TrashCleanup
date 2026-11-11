package startup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	winreg "golang.org/x/sys/windows/registry"

	"trashcleanup/internal/maintenance"
	modules "trashcleanup/internal/maintenance/modules"
	"trashcleanup/internal/maintenance/registrytest"
)

const (
	testRunKey        = `Software\Microsoft\Windows\CurrentVersion\Run`
	testRunOnceKey    = `Software\Microsoft\Windows\CurrentVersion\RunOnce`
	testWOWRunKey     = `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`
	testApprovedRun   = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
	testApprovedRun32 = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run32`
	testApprovedFiles = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\StartupFolder`
)

func newTestEnv(t *testing.T) (*maintenance.Env, *maintenance.FileBackupStore) {
	t.Helper()
	return newTestEnvWithRunner(t, &modules.FakeRunner{})
}

func newTestEnvWithRunner(t *testing.T, runner *modules.FakeRunner) (*maintenance.Env, *maintenance.FileBackupStore) {
	t.Helper()
	return newTestEnvWithCommandRunner(t, runner)
}

func newTestEnvWithCommandRunner(t *testing.T, runner maintenance.CommandRunner) (*maintenance.Env, *maintenance.FileBackupStore) {
	t.Helper()
	env := modules.NewEnv(t, runner)
	env.Registry = registrytest.NewFake()
	store, err := maintenance.NewFileBackupStore(filepath.Join(t.TempDir(), "backups"))
	if err != nil {
		t.Fatal(err)
	}
	env.Backups = store
	return env, store
}

func testStartupDir(t *testing.T, env *maintenance.Env, common bool) string {
	t.Helper()
	root := env.Paths.AppData
	if common {
		root = env.Paths.ProgramData
	}
	dir := filepath.Join(root, "Microsoft", "Windows", "Start Menu", "Programs", "Startup")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeShortcut(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func scanResult(t *testing.T, mod maintenance.Module, env *maintenance.Env) maintenance.ModuleResult {
	t.Helper()
	return scanWithOptions(t, mod, env, maintenance.ScanOptions{})
}

func scanWithOptions(t *testing.T, mod maintenance.Module, env *maintenance.Env, opts maintenance.ScanOptions) maintenance.ModuleResult {
	t.Helper()
	result, err := mod.Scan(context.Background(), env, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func itemByName(t *testing.T, items []maintenance.Item, name string) maintenance.Item {
	t.Helper()
	for _, item := range items {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("item %q not found in %+v", name, items)
	return maintenance.Item{}
}

func executeAction(t *testing.T, mod maintenance.Module, env *maintenance.Env, id, action string) maintenance.Report {
	t.Helper()
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items",
		ItemIDs:  []string{id},
		Action:   action,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func setTypedValue(t *testing.T, reg maintenance.RegistryAccess, hive maintenance.Hive, view uint32, path string, value maintenance.RegValue) {
	t.Helper()
	setter, ok := reg.(interface {
		SetRegValue(maintenance.Hive, uint32, string, maintenance.RegValue) error
	})
	if !ok {
		t.Fatal("test registry does not support typed writes")
	}
	if err := setter.SetRegValue(hive, view, path, value); err != nil {
		t.Fatal(err)
	}
}

func commandScript(t *testing.T, runner *modules.FakeRunner) string {
	t.Helper()
	if runner.Last.Exe != "powershell.exe" || len(runner.Last.Args) != 4 || runner.Last.Args[2] != "-Command" {
		t.Fatalf("unexpected command: %+v", runner.Last)
	}
	return runner.Last.Args[3]
}

func ranCommand(runner *modules.FakeRunner, verb string) bool {
	for _, run := range runner.Runs {
		if strings.Contains(strings.Join(run.Args, " "), verb) {
			return true
		}
	}
	return false
}

func TestStartupMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "startup.items" {
		t.Fatalf("unexpected ID: %q", meta.ID)
	}
	if meta.Group != maintenance.GroupStartup {
		t.Fatalf("unexpected group: %q", meta.Group)
	}
	if meta.Risk != maintenance.RiskMedium {
		t.Fatalf("unexpected risk: %q", meta.Risk)
	}
	if meta.RequiresAdmin {
		t.Fatal("startup module must stay non-elevated; admin is decided per item")
	}
	if meta.DefaultScan {
		t.Fatal("startup module must not be part of the quick scan")
	}
	if !meta.SupportsBackup {
		t.Fatal("startup module must support backups")
	}
	actions := map[string]bool{}
	for _, action := range meta.Actions {
		actions[action.Name] = true
	}
	for _, want := range []string{"disable", "enable", "delete"} {
		if !actions[want] {
			t.Fatalf("missing action %q in %+v", want, meta.Actions)
		}
	}
}

func TestStartupDisableKeepsItemVisibleAndReenables(t *testing.T) {
	env, _ := newTestEnv(t)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example", `C:\Apps\example.exe`); err != nil {
		t.Fatal(err)
	}
	approved := []byte{2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if err := env.Registry.SetBinary(maintenance.HiveCurrentUser, 0, testApprovedRun, "Example", approved); err != nil {
		t.Fatal(err)
	}
	mod := New()

	result := scanResult(t, mod, env)
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	item := result.Items[0]
	if item.State != "enabled" {
		t.Fatalf("expected enabled state, got %+v", item)
	}

	report := executeAction(t, mod, env, item.ID, "disable")
	if report.BackupID == "" || report.Affected != 1 {
		t.Fatalf("unexpected disable report: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("Run value must be removed after disable, got %v", err)
	}

	result2 := scanResult(t, mod, env)
	if len(result2.Items) != 1 || result2.Items[0].State != "disabled" {
		t.Fatalf("disabled item must stay visible: %+v", result2)
	}
	if result2.Items[0].ID != item.ID {
		t.Fatalf("stable ID changed: %q -> %q", item.ID, result2.Items[0].ID)
	}
	if result2.Items[0].Meta["backupId"] != report.BackupID {
		t.Fatalf("backup id missing from item meta: %+v", result2.Items[0].Meta)
	}

	enableReport := executeAction(t, mod, env, result2.Items[0].ID, "enable")
	if enableReport.Affected != 1 {
		t.Fatalf("unexpected enable report: %+v", enableReport)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example"); err != nil || got != `C:\Apps\example.exe` {
		t.Fatalf("value not restored: %q %v", got, err)
	}
	if got, err := env.Registry.GetBinary(maintenance.HiveCurrentUser, 0, testApprovedRun, "Example"); err != nil || string(got) != string(approved) {
		t.Fatalf("StartupApproved not restored: %v %v", got, err)
	}
}

func TestStartupScanEnumeratesSourcesAndStates(t *testing.T) {
	env, _ := newTestEnv(t)

	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "UserApp", `C:\User\app.exe`); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunOnceKey, "OnceApp", `C:\Once\app.exe`); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetString(maintenance.HiveLocalMachine, 0, testRunKey, "SystemApp", `C:\System\app.exe`); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetString(maintenance.HiveLocalMachine, 0, testWOWRunKey, "LegacyApp", `C:\Legacy\app.exe`); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetBinary(maintenance.HiveCurrentUser, 0, testApprovedRun, "UserApp", []byte{2}); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetBinary(maintenance.HiveLocalMachine, 0, testApprovedRun, "SystemApp", []byte{3}); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetBinary(maintenance.HiveLocalMachine, 0, testApprovedRun32, "LegacyApp", []byte{2}); err != nil {
		t.Fatal(err)
	}

	userDir := testStartupDir(t, env, false)
	commonDir := testStartupDir(t, env, true)
	writeShortcut(t, userDir, "UserTool.lnk", []byte("user-shortcut"))
	writeShortcut(t, commonDir, "CommonTool.lnk", []byte("common-shortcut"))
	if err := env.Registry.SetBinary(maintenance.HiveCurrentUser, 0, testApprovedFiles, "UserTool.lnk", []byte{3}); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetBinary(maintenance.HiveLocalMachine, 0, testApprovedFiles, "CommonTool.lnk", []byte{6}); err != nil {
		t.Fatal(err)
	}

	result := scanResult(t, New(), env)
	if len(result.Items) != 6 {
		t.Fatalf("expected 6 items, got %+v", result.Items)
	}

	ids := map[string]bool{}
	for _, item := range result.Items {
		if ids[item.ID] {
			t.Fatalf("duplicate stable ID %q", item.ID)
		}
		ids[item.ID] = true
	}

	user := itemByName(t, result.Items, "UserApp")
	if user.State != "enabled" || user.RequiresAdmin || user.Meta["source"] != "run" || user.Meta["hive"] != "HKCU" {
		t.Fatalf("unexpected UserApp item: %+v", user)
	}
	if user.Path == "" {
		t.Fatalf("registry item must have a display path: %+v", user)
	}

	once := itemByName(t, result.Items, "OnceApp")
	if once.State != "enabled" || once.Meta["source"] != "runonce" {
		t.Fatalf("missing StartupApproved must mean enabled: %+v", once)
	}

	system := itemByName(t, result.Items, "SystemApp")
	if system.State != "disabled" || !system.RequiresAdmin || system.Meta["hive"] != "HKLM" {
		t.Fatalf("unexpected SystemApp item: %+v", system)
	}

	legacy := itemByName(t, result.Items, "LegacyApp")
	if legacy.State != "enabled" || !legacy.RequiresAdmin {
		t.Fatalf("unexpected LegacyApp item: %+v", legacy)
	}
	if !contains(legacy.Meta["key"], "WOW6432Node") {
		t.Fatalf("32-bit Run key not recorded: %+v", legacy.Meta)
	}

	userTool := itemByName(t, result.Items, "UserTool.lnk")
	if userTool.State != "disabled" || userTool.RequiresAdmin || userTool.Meta["source"] != "startupFolder" {
		t.Fatalf("unexpected UserTool item: %+v", userTool)
	}
	commonTool := itemByName(t, result.Items, "CommonTool.lnk")
	if commonTool.State != "enabled" || !commonTool.RequiresAdmin {
		t.Fatalf("unexpected CommonTool item: %+v", commonTool)
	}
}

func contains(value, part string) bool {
	return strings.Contains(value, part)
}

func TestStartupMissingApprovedValueIsEnabled(t *testing.T) {
	env, _ := newTestEnv(t)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "NoApproval", `C:\No\approval.exe`); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "EmptyApproval", `C:\Empty\approval.exe`); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetBinary(maintenance.HiveCurrentUser, 0, testApprovedRun, "EmptyApproval", []byte{}); err != nil {
		t.Fatal(err)
	}

	result := scanResult(t, New(), env)
	noApproval := itemByName(t, result.Items, "NoApproval")
	if noApproval.State != "enabled" {
		t.Fatalf("missing StartupApproved must mean enabled: %+v", noApproval)
	}
	emptyApproval := itemByName(t, result.Items, "EmptyApproval")
	if emptyApproval.State != "unknown" {
		t.Fatalf("empty StartupApproved must stay unknown: %+v", emptyApproval)
	}
}

func TestStartupWOW6432NodeUsesRun32Approval(t *testing.T) {
	env, _ := newTestEnv(t)
	if err := env.Registry.SetString(maintenance.HiveLocalMachine, 0, testWOWRunKey, "LegacyApp", `C:\Legacy\app.exe`); err != nil {
		t.Fatal(err)
	}
	approved := []byte{3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	conflicting := []byte{2, 0, 0, 0}
	if err := env.Registry.SetBinary(maintenance.HiveLocalMachine, 0, testApprovedRun32, "LegacyApp", approved); err != nil {
		t.Fatal(err)
	}
	// A conflicting Run value proves the module reads Run32 for WOW sources.
	if err := env.Registry.SetBinary(maintenance.HiveLocalMachine, 0, testApprovedRun, "LegacyApp", conflicting); err != nil {
		t.Fatal(err)
	}
	mod := New()

	result := scanResult(t, mod, env)
	legacy := itemByName(t, result.Items, "LegacyApp")
	if legacy.State != "disabled" {
		t.Fatalf("WOW item must read StartupApproved\\Run32: %+v", legacy)
	}
	if legacy.Meta["approvedKey"] != testApprovedRun32 {
		t.Fatalf("WOW item must record Run32: %+v", legacy.Meta)
	}

	executeAction(t, mod, env, legacy.ID, "disable")
	if _, err := env.Registry.GetString(maintenance.HiveLocalMachine, 0, testWOWRunKey, "LegacyApp"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("WOW Run value must be removed after disable, got %v", err)
	}
	disabled := itemByName(t, scanResult(t, mod, env).Items, "LegacyApp")
	if disabled.State != "disabled" || disabled.Meta["approvedKey"] != testApprovedRun32 {
		t.Fatalf("backup item must keep the Run32 approval key: %+v", disabled)
	}

	executeAction(t, mod, env, disabled.ID, "enable")
	if got, err := env.Registry.GetString(maintenance.HiveLocalMachine, 0, testWOWRunKey, "LegacyApp"); err != nil || got != `C:\Legacy\app.exe` {
		t.Fatalf("WOW Run value not restored: %q %v", got, err)
	}
	if got, err := env.Registry.GetBinary(maintenance.HiveLocalMachine, 0, testApprovedRun32, "LegacyApp"); err != nil || string(got) != string(approved) {
		t.Fatalf("Run32 approval not restored: %v %v", got, err)
	}
	if got, err := env.Registry.GetBinary(maintenance.HiveLocalMachine, 0, testApprovedRun, "LegacyApp"); err != nil || string(got) != string(conflicting) {
		t.Fatalf("native Run approval must not be touched: %v %v", got, err)
	}
}

func TestStartupUnsupportedValueTypeIsNotDisabled(t *testing.T) {
	env, store := newTestEnv(t)
	// REG_LINK (6) is a valid registry type but cannot be written back by
	// WindowsRegistry.SetRegValue, so the item must not be disabled.
	setTypedValue(t, env.Registry, maintenance.HiveCurrentUser, 0, testRunKey, maintenance.RegValue{
		Name:   "Odd",
		Type:   6,
		Binary: []byte{1, 2, 3},
	})
	mod := New()
	item := itemByName(t, scanResult(t, mod, env).Items, "Odd")

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "disable",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Errors) == 0 {
		t.Fatalf("unsupported type must be rejected before deletion: %+v", report)
	}
	values, err := env.Registry.Values(maintenance.HiveCurrentUser, 0, testRunKey)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, value := range values {
		if value.Name == "Odd" {
			found = true
		}
	}
	if !found {
		t.Fatalf("unsupported value must still exist: %+v", values)
	}
	backups, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("unsupported type must not create a backup: %+v", backups)
	}
}

func TestStartupFolderDisableAndEnableRestoresFile(t *testing.T) {
	env, _ := newTestEnv(t)
	userDir := testStartupDir(t, env, false)
	content := []byte("shortcut-bytes")
	path := writeShortcut(t, userDir, "Tool.lnk", content)
	approved := []byte{6, 0, 0, 0}
	if err := env.Registry.SetBinary(maintenance.HiveCurrentUser, 0, testApprovedFiles, "Tool.lnk", approved); err != nil {
		t.Fatal(err)
	}
	mod := New()

	result := scanResult(t, mod, env)
	item := itemByName(t, result.Items, "Tool.lnk")
	if item.State != "enabled" || item.Bytes != int64(len(content)) {
		t.Fatalf("unexpected folder item: %+v", item)
	}

	report := executeAction(t, mod, env, item.ID, "disable")
	if report.BackupID == "" {
		t.Fatalf("disable did not create a backup: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("shortcut must be removed after disable, stat err = %v", err)
	}

	disabled := itemByName(t, scanResult(t, mod, env).Items, "Tool.lnk")
	if disabled.State != "disabled" {
		t.Fatalf("disabled shortcut must stay visible: %+v", disabled)
	}

	executeAction(t, mod, env, disabled.ID, "enable")
	restored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("shortcut not restored: %v", err)
	}
	if string(restored) != string(content) {
		t.Fatalf("shortcut bytes changed: %q", restored)
	}
	if got, err := env.Registry.GetBinary(maintenance.HiveCurrentUser, 0, testApprovedFiles, "Tool.lnk"); err != nil || string(got) != string(approved) {
		t.Fatalf("StartupApproved not restored: %v %v", got, err)
	}
}

type failingBackupStore struct{ err error }

func (s failingBackupStore) Create(string, string, map[string][]byte, []maintenance.ManifestItem) (maintenance.Backup, error) {
	return maintenance.Backup{}, s.err
}
func (s failingBackupStore) List() ([]maintenance.Backup, error) { return nil, nil }
func (s failingBackupStore) Load(string) (maintenance.Backup, maintenance.Manifest, error) {
	return maintenance.Backup{}, maintenance.Manifest{}, s.err
}
func (s failingBackupStore) LoadFile(string, string) ([]byte, error) { return nil, s.err }
func (s failingBackupStore) Remove(string) error                     { return s.err }
func (s failingBackupStore) Prune(time.Time, int) error              { return nil }

// failListAfterStore lets the initial scan list backups but fails the list used
// by delete, simulating a partial delete where the active item was disabled but
// its backup could not be removed.
type failListAfterStore struct {
	maintenance.BackupStore
	mu        sync.Mutex
	calls     int
	failAfter int
}

func (s *failListAfterStore) List() ([]maintenance.Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.calls > s.failAfter {
		return nil, errors.New("list failed")
	}
	return s.BackupStore.List()
}

func TestStartupDisableBackupFailureDoesNotMutate(t *testing.T) {
	env, _ := newTestEnv(t)
	env.Backups = failingBackupStore{err: errors.New("disk full")}
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example", `C:\Apps\example.exe`); err != nil {
		t.Fatal(err)
	}
	mod := New()
	item := scanResult(t, mod, env).Items[0]

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "disable",
	}, nil)
	if err != nil {
		t.Fatalf("per-item backup failure must be reported, not fatal: %v", err)
	}
	if len(report.Errors) == 0 || report.Affected != 0 {
		t.Fatalf("backup failure must be reported without affecting the item: %+v", report)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example"); err != nil || got != `C:\Apps\example.exe` {
		t.Fatalf("item must not be mutated when backup fails: %q %v", got, err)
	}
}

func TestStartupCorruptBackupIsUnknownAndNotEnableable(t *testing.T) {
	env, store := newTestEnv(t)
	data := []byte("not-json")
	backup, err := store.Create("startup.items", "corrupt", map[string][]byte{"value-0001.json": data},
		[]maintenance.ManifestItem{{
			Kind: "startupValue", Hive: "HKCU", View: 0, Key: testRunKey, Value: "Broken", File: "value-0001.json",
		}})
	if err != nil {
		t.Fatal(err)
	}
	mod := New()
	result := scanResult(t, mod, env)
	if len(result.Items) != 1 || result.Items[0].State != "unknown" {
		t.Fatalf("corrupt backup must be shown as unknown: %+v", result)
	}
	if result.Items[0].Meta["backupId"] != backup.ID {
		t.Fatalf("corrupt backup id missing: %+v", result.Items[0].Meta)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{result.Items[0].ID}, Action: "enable",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || (len(report.Skipped) == 0 && len(report.Errors) == 0) {
		t.Fatalf("corrupt backup must not be enableable: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, testRunKey, "Broken"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("corrupt backup must not write a value, got %v", err)
	}
}

func TestStartupMissingBackupPayloadIsUnknown(t *testing.T) {
	env, store := newTestEnv(t)
	record := map[string]any{
		"kind": "startupValue", "hive": "HKCU", "view": 0, "key": testRunKey,
		"name": "Missing", "type": 1, "stringValue": `C:\Missing\app.exe`,
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("startup.items", "missing", map[string][]byte{"value-0001.json": data},
		[]maintenance.ManifestItem{{
			Kind: "startupValue", Hive: "HKCU", View: 0, Key: testRunKey, Value: "Missing", File: "value-0001.json",
		}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(backup.Dir, "value-0001.json")); err != nil {
		t.Fatal(err)
	}

	result := scanResult(t, New(), env)
	if len(result.Items) != 1 || result.Items[0].State != "unknown" {
		t.Fatalf("missing payload must be shown as unknown: %+v", result)
	}
	if result.Items[0].Meta["backupId"] != backup.ID {
		t.Fatalf("missing payload backup id missing: %+v", result.Items[0].Meta)
	}
}

func TestStartupActiveItemWinsOverBackup(t *testing.T) {
	env, _ := newTestEnv(t)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example", `C:\Apps\example.exe`); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetBinary(maintenance.HiveCurrentUser, 0, testApprovedRun, "Example", []byte{2}); err != nil {
		t.Fatal(err)
	}
	mod := New()
	item := scanResult(t, mod, env).Items[0]
	executeAction(t, mod, env, item.ID, "disable")

	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example", `C:\Apps\example.exe`); err != nil {
		t.Fatal(err)
	}
	result := scanResult(t, mod, env)
	if len(result.Items) != 1 {
		t.Fatalf("active item must deduplicate the backup item: %+v", result)
	}
	if result.Items[0].State != "enabled" || result.Items[0].Meta["backupId"] != "" {
		t.Fatalf("active item must win over the backup item: %+v", result.Items[0])
	}
}

func TestStartupDeleteDisabledItemRemovesBackupPermanently(t *testing.T) {
	env, store := newTestEnv(t)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example", `C:\Apps\example.exe`); err != nil {
		t.Fatal(err)
	}
	mod := New()
	item := scanResult(t, mod, env).Items[0]
	executeAction(t, mod, env, item.ID, "disable")

	disabled := scanResult(t, mod, env).Items[0]
	report := executeAction(t, mod, env, disabled.ID, "delete")
	if report.Affected != 1 {
		t.Fatalf("unexpected delete report: %+v", report)
	}
	if result := scanResult(t, mod, env); len(result.Items) != 0 {
		t.Fatalf("deleted item must disappear: %+v", result)
	}
	backups, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("delete must remove the backup: %+v", backups)
	}
}

func TestStartupDeleteActiveItemDisablesAndDropsBackup(t *testing.T) {
	env, store := newTestEnv(t)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example", `C:\Apps\example.exe`); err != nil {
		t.Fatal(err)
	}
	mod := New()
	item := scanResult(t, mod, env).Items[0]
	report := executeAction(t, mod, env, item.ID, "delete")
	if report.Affected != 1 {
		t.Fatalf("unexpected delete report: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("active delete must remove the value, got %v", err)
	}
	backups, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("active delete must not keep a restorable backup: %+v", backups)
	}
	if result := scanResult(t, mod, env); len(result.Items) != 0 {
		t.Fatalf("deleted item must disappear: %+v", result)
	}
}

func TestStartupDeletePartialFailureStillCountsActiveItem(t *testing.T) {
	env, store := newTestEnv(t)
	env.Backups = &failListAfterStore{BackupStore: store, failAfter: 1}
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example", `C:\Apps\example.exe`); err != nil {
		t.Fatal(err)
	}
	mod := New()
	item := scanResult(t, mod, env).Items[0]

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "delete",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 1 || len(report.Errors) == 0 {
		t.Fatalf("active item disabled before backup removal failure must count as affected: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("active item must still be disabled: %v", err)
	}
	backups, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("failed backup removal must leave the backup in place: %+v", backups)
	}
}

func TestStartupPreviewDescribesActionsAndBackups(t *testing.T) {
	env, _ := newTestEnv(t)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "Example", `C:\Apps\example.exe`); err != nil {
		t.Fatal(err)
	}
	mod := New()
	item := scanResult(t, mod, env).Items[0]
	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "disable",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(preview, "禁用") || !contains(preview, "备份") {
		t.Fatalf("disable preview must describe backup: %q", preview)
	}
	deletePreview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "delete",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(deletePreview, "永久") || !contains(deletePreview, "不可恢复") {
		t.Fatalf("delete preview must describe permanence: %q", deletePreview)
	}

	executeAction(t, mod, env, item.ID, "disable")
	disabled := scanResult(t, mod, env).Items[0]
	enablePreview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{disabled.ID}, Action: "enable",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(enablePreview, "恢复") || !contains(enablePreview, "备份") {
		t.Fatalf("enable preview must describe restore and backup: %q", enablePreview)
	}
}

func TestStartupRestoreRejectsOutOfScopeValue(t *testing.T) {
	env, store := newTestEnv(t)
	record := map[string]any{
		"kind": "startupValue", "hive": "HKCU", "view": 0, "key": `Software\Evil`,
		"name": "Evil", "type": 1, "stringValue": `C:\Evil\app.exe`,
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("startup.items", "evil", map[string][]byte{"value-0001.json": data},
		[]maintenance.ManifestItem{{
			Kind: "startupValue", Hive: "HKCU", View: 0, Key: `Software\Evil`, Value: "Evil", File: "value-0001.json",
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	restorer, ok := New().(maintenance.BackupRestorer)
	if !ok {
		t.Fatal("startup module must implement BackupRestorer")
	}
	report, err := restorer.Restore(context.Background(), env, backup, manifest)
	if err == nil {
		t.Fatal("out-of-scope restore must fail")
	}
	if report.Affected != 0 {
		t.Fatalf("out-of-scope restore must not affect anything: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, `Software\Evil`, "Evil"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("out-of-scope value must not be written, got %v", err)
	}
}

func TestStartupRestoreRestoresValueAndApproval(t *testing.T) {
	env, store := newTestEnv(t)
	approved := []byte{2, 0, 0, 0}
	record := map[string]any{
		"kind": "startupValue", "hive": "HKCU", "view": 0, "key": testRunKey,
		"name": "Restored", "type": 1, "stringValue": `C:\Restored\app.exe`,
		"approved": approved, "approvedPresent": true,
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("startup.items", "restore", map[string][]byte{"value-0001.json": data},
		[]maintenance.ManifestItem{{
			Kind: "startupValue", Hive: "HKCU", View: 0, Key: testRunKey, Value: "Restored", File: "value-0001.json",
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	restorer := New().(maintenance.BackupRestorer)
	report, err := restorer.Restore(context.Background(), env, backup, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 1 {
		t.Fatalf("unexpected restore report: %+v", report)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, testRunKey, "Restored"); err != nil || got != `C:\Restored\app.exe` {
		t.Fatalf("value not restored: %q %v", got, err)
	}
	if got, err := env.Registry.GetBinary(maintenance.HiveCurrentUser, 0, testApprovedRun, "Restored"); err != nil || string(got) != string(approved) {
		t.Fatalf("approval not restored: %v %v", got, err)
	}
}

func TestStartupRestoreRejectsShortcutOutsideStartupFolder(t *testing.T) {
	env, store := newTestEnv(t)
	outside := filepath.Join(t.TempDir(), "Outside")
	record := map[string]any{
		"kind": "startupShortcut", "folder": outside, "fileName": "evil.lnk", "data": []byte("evil"),
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("startup.items", "evil-shortcut", map[string][]byte{"shortcut-0001.json": data},
		[]maintenance.ManifestItem{{
			Kind: "startupShortcut", Key: outside, Value: "evil.lnk", File: "shortcut-0001.json",
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	restorer := New().(maintenance.BackupRestorer)
	report, err := restorer.Restore(context.Background(), env, backup, manifest)
	if err == nil {
		t.Fatal("out-of-scope shortcut restore must fail")
	}
	if report.Affected != 0 {
		t.Fatalf("out-of-scope shortcut restore must not affect anything: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(outside, "evil.lnk")); !os.IsNotExist(err) {
		t.Fatalf("shortcut must not be written outside the startup folder, stat err = %v", err)
	}
}

func TestStartupSystemItemRequiresAdmin(t *testing.T) {
	env, _ := newTestEnv(t)
	env.IsAdmin = false
	if err := env.Registry.SetString(maintenance.HiveLocalMachine, 0, testRunKey, "SystemApp", `C:\System\app.exe`); err != nil {
		t.Fatal(err)
	}
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, testRunKey, "UserApp", `C:\User\app.exe`); err != nil {
		t.Fatal(err)
	}
	mod := New()
	result := scanResult(t, mod, env)
	system := itemByName(t, result.Items, "SystemApp")
	user := itemByName(t, result.Items, "UserApp")
	if !system.RequiresAdmin || user.RequiresAdmin {
		t.Fatalf("unexpected admin flags: system=%v user=%v", system.RequiresAdmin, user.RequiresAdmin)
	}
	if _, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{system.ID}, Action: "disable",
	}); err == nil {
		t.Fatal("preview must not offer an admin item when running non-elevated")
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{system.ID, user.ID}, Action: "disable",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].ID != system.ID || report.Skipped[0].Reason != "requires_admin" {
		t.Fatalf("system item must be skipped without admin: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveLocalMachine, 0, testRunKey, "SystemApp"); err != nil {
		t.Fatalf("system item must be untouched: %v", err)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, testRunKey, "UserApp"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("user item must be disabled: %v", err)
	}
}

func TestStartupIncludesLogonTasksAndFiltersMicrosoft(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Ready"},
      {"TaskName":"Defrag","TaskPath":"\\Microsoft\\Windows\\Defrag\\","State":"Ready"}
    ]`}}
	env, _ := newTestEnvWithRunner(t, runner)
	mod := New()

	result := scanWithOptions(t, mod, env, maintenance.ScanOptions{})
	if len(result.Items) != 1 || !strings.Contains(result.Items[0].Path, "AppUpdate") {
		t.Fatalf("Microsoft task must be filtered by default: %+v", result.Items)
	}
	item := result.Items[0]
	if item.Name != "AppUpdate" || item.State != "enabled" || !item.RequiresAdmin || item.SelectedByDefault {
		t.Fatalf("unexpected task item: %+v", item)
	}
	if item.Meta["source"] != "task" || item.Meta["taskPath"] != `\Vendor\` || item.Meta["taskName"] != "AppUpdate" {
		t.Fatalf("task metadata incomplete: %+v", item.Meta)
	}

	rescan := scanResult(t, mod, env)
	if len(rescan.Items) != 1 || rescan.Items[0].ID != item.ID {
		t.Fatalf("task stable ID changed: %q -> %+v", item.ID, rescan.Items)
	}

	resultAll := scanWithOptions(t, mod, env, maintenance.ScanOptions{IncludeMicrosoftTasks: true})
	if len(resultAll.Items) != 2 {
		t.Fatalf("include Microsoft failed: %+v", resultAll)
	}
	defrag := itemByName(t, resultAll.Items, "Defrag")
	if !strings.Contains(defrag.Path, `\Microsoft\Windows\Defrag\`) {
		t.Fatalf("Microsoft task path missing: %+v", defrag)
	}
}

func TestStartupLogonTaskSingleObjectAndStatusMapping(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `{"TaskName":"Solo","TaskPath":"\\Vendor\\","State":1}`}}
	env, _ := newTestEnvWithRunner(t, runner)
	mod := New()

	result := scanResult(t, mod, env)
	if len(result.Items) != 1 || result.Items[0].State != "disabled" {
		t.Fatalf("single JSON object with numeric state must be parsed: %+v", result.Items)
	}
	firstID := result.Items[0].ID

	runner.Output = maintenance.CommandOutput{Stdout: `[
      {"TaskName":"Off","TaskPath":"\\Vendor\\","State":"Disabled"},
      {"TaskName":"Live","TaskPath":"\\Vendor\\","State":"Running"},
      {"TaskName":"Queued","TaskPath":"\\Vendor\\","State":"Queued"},
      {"TaskName":"NumericReady","TaskPath":"\\Vendor\\","State":4}
    ]`}
	result = scanResult(t, mod, env)
	if len(result.Items) != 4 {
		t.Fatalf("unexpected task count: %+v", result.Items)
	}
	states := map[string]string{}
	for _, item := range result.Items {
		states[item.Name] = item.State
	}
	if states["Off"] != "disabled" || states["Live"] != "enabled" || states["NumericReady"] != "enabled" || states["Queued"] != "unknown" {
		t.Fatalf("unexpected task states: %+v", states)
	}
	if firstID == "" || result.Items[0].ID == "" {
		t.Fatal("task IDs must not be empty")
	}
}

func TestStartupLogonTaskMalformedJSONIsWarning(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[{"TaskName":`}}
	env, _ := newTestEnvWithRunner(t, runner)

	result := scanResult(t, New(), env)
	if len(result.Items) != 0 {
		t.Fatalf("malformed JSON must not produce fake items: %+v", result.Items)
	}
	if len(result.Warnings) == 0 {
		t.Fatal("malformed JSON must be reported as a warning")
	}
}

func TestStartupDisableAndEnableLogonTask(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Ready"}
    ]`}}
	env, store := newTestEnvWithRunner(t, runner)
	mod := New()

	item := scanResult(t, mod, env).Items[0]
	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "disable",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview, "Disable-ScheduledTask") {
		t.Fatalf("disable preview must list the task action: %q", preview)
	}

	report := executeAction(t, mod, env, item.ID, "disable")
	if report.Affected != 1 || report.BackupID == "" {
		t.Fatalf("unexpected disable report: %+v", report)
	}
	wantDisable := `Disable-ScheduledTask -TaskPath '\Vendor\' -TaskName 'AppUpdate' -ErrorAction Stop`
	if got := commandScript(t, runner); got != wantDisable {
		t.Fatalf("unexpected disable command:\n got: %s\nwant: %s", got, wantDisable)
	}

	backup, manifest, err := store.Load(report.BackupID)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Items) != 1 {
		t.Fatalf("unexpected task backup manifest: %+v", manifest)
	}
	manifestItem := manifest.Items[0]
	if manifestItem.Kind != kindTask || manifestItem.Key != `\Vendor\` || manifestItem.Value != "AppUpdate" {
		t.Fatalf("task backup identity missing: %+v", manifestItem)
	}
	data, err := store.LoadFile(backup.ID, manifestItem.File)
	if err != nil {
		t.Fatal(err)
	}
	var record taskRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.TaskPath != `\Vendor\` || record.TaskName != "AppUpdate" || !record.WasEnabled {
		t.Fatalf("task backup must record the original enabled state: %+v", record)
	}

	runner.Output = maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Disabled"}
    ]`}
	disabled := scanResult(t, mod, env).Items
	if len(disabled) != 1 || disabled[0].State != "disabled" || disabled[0].ID != item.ID {
		t.Fatalf("disabled task must stay visible with a stable ID: %+v", disabled)
	}
	if disabled[0].Meta["backupId"] != report.BackupID {
		t.Fatalf("disabled task must reference its backup: %+v", disabled[0].Meta)
	}
	if !strings.Contains(disabled[0].Detail, "TrashCleanup") {
		t.Fatalf("disabled task must say it was disabled by TrashCleanup: %+v", disabled[0])
	}
	enablePreview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{disabled[0].ID}, Action: "enable",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(enablePreview, "Enable-ScheduledTask") {
		t.Fatalf("enable preview must list the task action: %q", enablePreview)
	}

	enableReport := executeAction(t, mod, env, disabled[0].ID, "enable")
	if enableReport.Affected != 1 {
		t.Fatalf("unexpected enable report: %+v", enableReport)
	}
	wantEnable := `Enable-ScheduledTask -TaskPath '\Vendor\' -TaskName 'AppUpdate' -ErrorAction Stop`
	if got := commandScript(t, runner); got != wantEnable {
		t.Fatalf("unexpected enable command:\n got: %s\nwant: %s", got, wantEnable)
	}

	runner.Output = maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Ready"}
    ]`}
	active := scanResult(t, mod, env).Items
	if len(active) != 1 || active[0].State != "enabled" || active[0].Meta["backupId"] != "" {
		t.Fatalf("an enabled task must win over its stale backup: %+v", active)
	}
}

func TestStartupTaskArgumentsEscapeSingleQuotes(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"App's Update","TaskPath":"\\Vendor's\\","State":"Ready"}
    ]`}}
	env, _ := newTestEnvWithRunner(t, runner)

	item := scanResult(t, New(), env).Items[0]
	executeAction(t, New(), env, item.ID, "disable")

	want := `Disable-ScheduledTask -TaskPath '\Vendor''s\' -TaskName 'App''s Update' -ErrorAction Stop`
	if got := commandScript(t, runner); got != want {
		t.Fatalf("task arguments must be single-quote escaped:\n got: %s\nwant: %s", got, want)
	}
}

func TestStartupUnknownTaskStateIsNotDisabled(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"Queued","TaskPath":"\\Vendor\\","State":"Queued"}
    ]`}}
	env, store := newTestEnvWithRunner(t, runner)
	mod := New()
	item := scanResult(t, mod, env).Items[0]

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "disable",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Errors) == 0 {
		t.Fatalf("unknown task state must not be disabled: %+v", report)
	}
	backups, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("unknown task state must not create a backup: %+v", backups)
	}
}

func TestStartupTaskDeleteRemovesBackupAfterUnregister(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Ready"}
    ]`}}
	env, store := newTestEnvWithRunner(t, runner)
	mod := New()
	item := scanResult(t, mod, env).Items[0]

	report := executeAction(t, mod, env, item.ID, "delete")
	if report.Affected != 1 || report.BackupID == "" {
		t.Fatalf("unexpected task delete report: %+v", report)
	}
	if got := commandScript(t, runner); !strings.Contains(got, "Unregister-ScheduledTask") {
		t.Fatalf("delete must unregister the task: %q", got)
	}
	backups, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("delete must remove the task backup: %+v", backups)
	}

	runner.Output = maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Disabled"}
    ]`}
	remaining := scanResult(t, mod, env).Items
	if len(remaining) != 1 || remaining[0].Meta["backupId"] != "" {
		t.Fatalf("deleted task must not resurface as a restorable row: %+v", remaining)
	}
}

func TestStartupTaskRestoreHonorsWasEnabled(t *testing.T) {
	runner := &modules.FakeRunner{}
	env, store := newTestEnvWithRunner(t, runner)
	restorer := New().(maintenance.BackupRestorer)

	createBackup := func(name string, wasEnabled bool) (maintenance.Backup, maintenance.Manifest) {
		t.Helper()
		record := taskRecord{Kind: kindTask, TaskPath: `\Vendor\`, TaskName: name, WasEnabled: wasEnabled}
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		backup, err := store.Create("startup.items", "task", map[string][]byte{"task-0001.json": data},
			[]maintenance.ManifestItem{{
				Kind: kindTask, Key: `\Vendor\`, Value: name, File: "task-0001.json",
			}})
		if err != nil {
			t.Fatal(err)
		}
		_, manifest, err := store.Load(backup.ID)
		if err != nil {
			t.Fatal(err)
		}
		return backup, manifest
	}

	enabled, enabledManifest := createBackup("WasEnabled", true)
	report, err := restorer.Restore(context.Background(), env, enabled, enabledManifest)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 1 {
		t.Fatalf("unexpected restore report: %+v", report)
	}
	if got := commandScript(t, runner); !strings.Contains(got, "Enable-ScheduledTask") {
		t.Fatalf("restore must re-enable the task: %q", got)
	}

	disabled, disabledManifest := createBackup("WasDisabled", false)
	runs := len(runner.Runs)
	report, err = restorer.Restore(context.Background(), env, disabled, disabledManifest)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 1 {
		t.Fatalf("restore of an originally disabled task must succeed: %+v", report)
	}
	if len(runner.Runs) != runs {
		t.Fatalf("restore of an originally disabled task must not run anything: %+v", runner.Runs[runs:])
	}
}

func TestStartupTaskRestoreRejectsInjection(t *testing.T) {
	runner := &modules.FakeRunner{}
	env, store := newTestEnvWithRunner(t, runner)
	restorer := New().(maintenance.BackupRestorer)

	record := taskRecord{Kind: kindTask, TaskPath: `\Vendor\`, TaskName: "Evil'\nInjected", WasEnabled: true}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("startup.items", "injection", map[string][]byte{"task-0001.json": data},
		[]maintenance.ManifestItem{{
			Kind: kindTask, Key: `\Vendor\`, Value: record.TaskName, File: "task-0001.json",
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}

	report, err := restorer.Restore(context.Background(), env, backup, manifest)
	if err == nil {
		t.Fatal("task restore must reject newline injection")
	}
	if report.Affected != 0 {
		t.Fatalf("injected task must not be restored: %+v", report)
	}
	if len(runner.Runs) != 0 {
		t.Fatalf("injected task must not run a command: %+v", runner.Runs)
	}
}

func TestStartupDisabledMicrosoftTaskStaysVisibleWithBackup(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"SysTask","TaskPath":"\\Microsoft\\Windows\\Vendor\\","State":"Ready"}
    ]`}}
	env, _ := newTestEnvWithRunner(t, runner)
	mod := New()

	all := scanWithOptions(t, mod, env, maintenance.ScanOptions{IncludeMicrosoftTasks: true})
	if len(all.Items) != 1 {
		t.Fatalf("Microsoft task must be visible when included: %+v", all.Items)
	}
	item := all.Items[0]
	report := executeAction(t, mod, env, item.ID, "disable")
	if report.Affected != 1 || report.BackupID == "" {
		t.Fatalf("unexpected Microsoft task disable report: %+v", report)
	}

	runner.Output = maintenance.CommandOutput{Stdout: `[
      {"TaskName":"SysTask","TaskPath":"\\Microsoft\\Windows\\Vendor\\","State":"Disabled"}
    ]`}
	result := scanWithOptions(t, mod, env, maintenance.ScanOptions{})
	if len(result.Items) != 1 {
		t.Fatalf("disabled Microsoft task backed up by TrashCleanup must stay visible: %+v", result.Items)
	}
	disabled := result.Items[0]
	if disabled.ID != item.ID || disabled.State != "disabled" || disabled.Meta["backupId"] != report.BackupID {
		t.Fatalf("disabled Microsoft task must be restorable and keep its ID: %+v", disabled)
	}
}

func TestStartupTaskDeleteUnregistersTask(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Ready"}
    ]`}}
	env, store := newTestEnvWithRunner(t, runner)
	mod := New()
	item := scanResult(t, mod, env).Items[0]

	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "delete",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview, "Unregister-ScheduledTask") {
		t.Fatalf("delete preview must describe task unregistration: %q", preview)
	}

	report := executeAction(t, mod, env, item.ID, "delete")
	if report.Affected != 1 || report.BackupID == "" {
		t.Fatalf("unexpected task delete report: %+v", report)
	}
	want := `Unregister-ScheduledTask -TaskPath '\Vendor\' -TaskName 'AppUpdate' -Confirm:$false -ErrorAction Stop`
	if got := commandScript(t, runner); got != want {
		t.Fatalf("delete must unregister the task:\n got: %s\nwant: %s", got, want)
	}
	backups, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("delete must remove the task backup after unregistration: %+v", backups)
	}
}

type unregisterFailingRunner struct {
	fake *modules.FakeRunner
}

func (r *unregisterFailingRunner) Run(ctx context.Context, cmd maintenance.Command) (maintenance.CommandOutput, error) {
	if strings.Contains(strings.Join(cmd.Args, " "), "Unregister-ScheduledTask") {
		r.fake.Last = cmd
		r.fake.Runs = append(r.fake.Runs, cmd)
		return maintenance.CommandOutput{Stderr: "access denied", ExitCode: 1}, errors.New("exit status 1")
	}
	return r.fake.Run(ctx, cmd)
}

func TestStartupTaskDeleteFailureKeepsBackup(t *testing.T) {
	fake := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Ready"}
    ]`}}
	env, store := newTestEnvWithCommandRunner(t, &unregisterFailingRunner{fake: fake})
	mod := New()
	item := scanResult(t, mod, env).Items[0]

	report := executeAction(t, mod, env, item.ID, "delete")
	if report.Affected != 0 || len(report.Errors) == 0 || report.BackupID == "" {
		t.Fatalf("failed unregistration must be reported without success: %+v", report)
	}
	if !ranCommand(fake, "Unregister-ScheduledTask") {
		t.Fatalf("delete must attempt to unregister the task: %+v", fake.Runs)
	}
	backups, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("failed unregistration must keep the backup: %+v", backups)
	}
}

func TestStartupLogonTaskScanSurvivesStderrWithValidJSON(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{
		Stdout: `[{"TaskName":"AppUpdate","TaskPath":"\\Vendor\\","State":"Ready"}]`,
		Stderr: "WARNING: some task triggers could not be read",
	}}
	env, _ := newTestEnvWithRunner(t, runner)

	result := scanResult(t, New(), env)
	if len(result.Items) != 1 || result.Items[0].Name != "AppUpdate" {
		t.Fatalf("valid task JSON must survive non-empty stderr: %+v", result.Items)
	}
	if len(result.Warnings) == 0 {
		t.Fatal("non-empty stderr must still be surfaced as a warning")
	}
}

func TestStartupLogonTaskEmptyAndNullOutput(t *testing.T) {
	for _, stdout := range []string{"", "null", "[]"} {
		runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: stdout}}
		env, _ := newTestEnvWithRunner(t, runner)
		result := scanResult(t, New(), env)
		if len(result.Items) != 0 || len(result.Errors) != 0 || len(result.Warnings) != 0 {
			t.Fatalf("stdout %q must be an empty task list: %+v", stdout, result)
		}
	}
}

func TestStartupDisabledTaskBackupRecordsWasDisabledAndRestoresNoop(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"AlreadyOff","TaskPath":"\\Vendor\\","State":"Disabled"}
    ]`}}
	env, store := newTestEnvWithRunner(t, runner)
	mod := New()

	item := scanResult(t, mod, env).Items[0]
	report := executeAction(t, mod, env, item.ID, "disable")
	if report.Affected != 1 || report.BackupID == "" {
		t.Fatalf("unexpected disable report: %+v", report)
	}
	_, manifest, err := store.Load(report.BackupID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.LoadFile(report.BackupID, manifest.Items[0].File)
	if err != nil {
		t.Fatal(err)
	}
	var record taskRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.WasEnabled {
		t.Fatalf("an already disabled task must record wasEnabled=false: %+v", record)
	}

	disabled := scanResult(t, mod, env).Items
	if len(disabled) != 1 || disabled[0].Meta["backupId"] != report.BackupID {
		t.Fatalf("disabled task backup row missing: %+v", disabled)
	}
	enableReport := executeAction(t, mod, env, disabled[0].ID, "enable")
	if enableReport.Affected != 1 {
		t.Fatalf("unexpected enable report: %+v", enableReport)
	}
	if ranCommand(runner, "Enable-ScheduledTask") {
		t.Fatalf("an originally disabled task must not run Enable-ScheduledTask: %+v", runner.Runs)
	}
}

func TestStartupCorruptTaskBackupIsVisibleWhenTaskDisabled(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"Corrupt","TaskPath":"\\Vendor\\","State":"Disabled"}
    ]`}}
	env, store := newTestEnvWithRunner(t, runner)
	backup, err := store.Create("startup.items", "corrupt-task", map[string][]byte{"task-0001.json": []byte("not-json")},
		[]maintenance.ManifestItem{{
			Kind: kindTask, Key: `\Vendor\`, Value: "Corrupt", File: "task-0001.json",
		}})
	if err != nil {
		t.Fatal(err)
	}

	result := scanResult(t, New(), env)
	if len(result.Items) != 1 || result.Items[0].State != "unknown" {
		t.Fatalf("corrupt task backup must stay visible as unknown: %+v", result.Items)
	}
	if result.Items[0].Meta["backupId"] != backup.ID {
		t.Fatalf("corrupt task backup must keep its backup ID: %+v", result.Items[0].Meta)
	}
}

func TestStartupPreviewExcludesUnknownTaskState(t *testing.T) {
	runner := &modules.FakeRunner{Output: maintenance.CommandOutput{Stdout: `[
      {"TaskName":"Queued","TaskPath":"\\Vendor\\","State":"Queued"}
    ]`}}
	env, _ := newTestEnvWithRunner(t, runner)
	mod := New()
	item := scanResult(t, mod, env).Items[0]
	if item.State != "unknown" {
		t.Fatalf("expected unknown task state: %+v", item)
	}

	if _, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "startup.items", ItemIDs: []string{item.ID}, Action: "disable",
	}); err == nil {
		t.Fatal("preview must not offer actions Execute refuses for an unknown task state")
	}
}
