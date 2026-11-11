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
	env := modules.NewEnv(t, &modules.FakeRunner{})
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
	result, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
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
