package registryresidue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	winreg "golang.org/x/sys/windows/registry"

	"trashcleanup/internal/maintenance"
	modules "trashcleanup/internal/maintenance/modules"
	"trashcleanup/internal/maintenance/registrytest"
)

const (
	testUninstallKey    = `Software\Microsoft\Windows\CurrentVersion\Uninstall`
	testWOWUninstallKey = `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`
	testAppPathKey      = `Software\Microsoft\Windows\CurrentVersion\App Paths`
	testWOWAppPathKey   = `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\App Paths`
)

func newTestEnv(t *testing.T) (*maintenance.Env, *maintenance.FileBackupStore) {
	t.Helper()
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Registry = registrytest.NewFake()
	env.MsiProductState = func(string) (bool, error) { return true, nil }
	store, err := maintenance.NewFileBackupStore(filepath.Join(t.TempDir(), "backups"))
	if err != nil {
		t.Fatal(err)
	}
	env.Backups = store
	return env, store
}

func missingExe(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "missing", "uninstall.exe")
}

func existingExe(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.exe")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func uninstallKeyPath(root, name string) string {
	return root + `\` + name
}

func seedUninstall(t *testing.T, env *maintenance.Env, hive maintenance.Hive, root, name, display, uninstallString string) string {
	t.Helper()
	key := uninstallKeyPath(root, name)
	if err := env.Registry.CreateKey(hive, 0, key); err != nil {
		t.Fatal(err)
	}
	if display != "" {
		if err := env.Registry.SetString(hive, 0, key, "DisplayName", display); err != nil {
			t.Fatal(err)
		}
	}
	if uninstallString != "" {
		if err := env.Registry.SetString(hive, 0, key, "UninstallString", uninstallString); err != nil {
			t.Fatal(err)
		}
	}
	return key
}

func scanAll(t *testing.T, env *maintenance.Env) maintenance.ModuleResult {
	t.Helper()
	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func executeClean(t *testing.T, env *maintenance.Env, ids ...string) maintenance.Report {
	t.Helper()
	report, err := New().Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "registry.residue",
		ItemIDs:  ids,
		Action:   "clean",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func findItem(t *testing.T, items []maintenance.Item, name string) maintenance.Item {
	t.Helper()
	for _, item := range items {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("item %q not found in %+v", name, items)
	return maintenance.Item{}
}

func hasChildKey(t *testing.T, reg maintenance.RegistryAccess, hive maintenance.Hive, view uint32, parent, name string) bool {
	t.Helper()
	children, err := reg.SubKeys(hive, view, parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, child := range children {
		if strings.EqualFold(child, name) {
			return true
		}
	}
	return false
}

func TestRegistryResidueMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "registry.residue" {
		t.Fatalf("ID = %q", meta.ID)
	}
	if meta.Group != maintenance.GroupRegistry {
		t.Fatalf("Group = %q", meta.Group)
	}
	if meta.Risk != maintenance.RiskHigh {
		t.Fatalf("Risk = %q", meta.Risk)
	}
	if meta.RequiresAdmin {
		t.Fatal("module-level admin must be false; HKLM items are marked individually")
	}
	if meta.DefaultScan {
		t.Fatal("registry residue must not be part of the default scan")
	}
	if !meta.SupportsBackup {
		t.Fatal("registry residue must support backups")
	}
	if len(meta.Actions) != 1 || meta.Actions[0].Name != "clean" {
		t.Fatalf("unexpected actions: %+v", meta.Actions)
	}
}

func TestRegistryResidueCleanAndRestoreMissingUninstallTarget(t *testing.T) {
	env, _ := newTestEnv(t)
	key := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "Broken", "Broken App", "")
	missing := missingExe(t)
	uninstallString := fmt.Sprintf(`"%s" /S`, missing)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, key, "UninstallString", uninstallString); err != nil {
		t.Fatal(err)
	}

	result := scanAll(t, env)
	if len(result.Items) != 1 {
		t.Fatalf("expected one residue: %+v", result)
	}
	item := result.Items[0]
	if item.Name != "Broken App" {
		t.Fatalf("Name = %q", item.Name)
	}
	if item.Meta["kind"] != "uninstall" || item.Meta["hive"] != "HKCU" || item.Meta["key"] != key {
		t.Fatalf("unexpected meta: %+v", item.Meta)
	}
	if item.Meta["view"] != "0" || item.Meta["reason"] == "" || item.Meta["displayPath"] != item.Path {
		t.Fatalf("unexpected meta: %+v", item.Meta)
	}
	if item.RequiresAdmin || item.SelectedByDefault || item.Risk != maintenance.RiskHigh {
		t.Fatalf("unexpected item flags: %+v", item)
	}

	report := executeClean(t, env, item.ID)
	if report.BackupID == "" || report.Affected != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if hasChildKey(t, env.Registry, maintenance.HiveCurrentUser, 0, testUninstallKey, "Broken") {
		t.Fatal("broken uninstall key must be deleted")
	}

	backup, manifest, err := env.Backups.Load(report.BackupID)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ModuleID != "registry.residue" || len(manifest.Items) != 1 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	if manifest.Items[0].Kind != "registryKey" || manifest.Items[0].Key != key || manifest.Items[0].Hive != "HKCU" {
		t.Fatalf("unexpected manifest item: %+v", manifest.Items[0])
	}

	restoreReport, err := New().(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if restoreReport.Affected != 1 {
		t.Fatalf("unexpected restore report: %+v", restoreReport)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, key, "DisplayName"); err != nil || got != "Broken App" {
		t.Fatalf("restored DisplayName = %q, %v", got, err)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, key, "UninstallString"); err != nil || got != uninstallString {
		t.Fatalf("restored UninstallString = %q, %v", got, err)
	}
}

func TestRegistryResidueSkipsNonApplicationUninstallEntries(t *testing.T) {
	env, _ := newTestEnv(t)
	missing := missingExe(t)
	missingCommand := fmt.Sprintf(`"%s" /S`, missing)
	existing := existingExe(t)
	existingCommand := fmt.Sprintf(`"%s" /S`, existing)

	systemComponent := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "SystemComponent", "System Component", missingCommand)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, systemComponent, "SystemComponent", "1"); err != nil {
		t.Fatal(err)
	}

	parent := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "Parent", "Parent Patch", missingCommand)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, parent, "ParentKeyName", "Parent App"); err != nil {
		t.Fatal(err)
	}

	update := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "Update", "Update Patch", "")
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, update, "ReleaseType", "Update"); err != nil {
		t.Fatal(err)
	}

	seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "NoDisplayName", "", missingCommand)
	seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "Existing", "Existing App", existingCommand)
	withLocation := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "WithLocation", "Installed Elsewhere", missingCommand)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, withLocation, "InstallLocation", `C:\Somewhere`); err != nil {
		t.Fatal(err)
	}

	invalid := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "Invalid", "Invalid App", missingCommand)
	if invalid == "" {
		t.Fatal("invalid key must be seeded")
	}

	result := scanAll(t, env)
	if len(result.Items) != 1 || result.Items[0].Name != "Invalid App" {
		t.Fatalf("unexpected items: %+v", result.Items)
	}
	if result.Items[0].Meta["reason"] != "uninstall_target_missing" {
		t.Fatalf("reason = %q", result.Items[0].Meta["reason"])
	}
}

func TestRegistryResidueUsesMsiProductState(t *testing.T) {
	tests := []struct {
		name        string
		state       func(string) (bool, error)
		wantItems   int
		wantWarning bool
	}{
		{
			name:      "missing product is residue",
			state:     func(string) (bool, error) { return false, nil },
			wantItems: 1,
		},
		{
			name:      "installed product is not residue",
			state:     func(string) (bool, error) { return true, nil },
			wantItems: 0,
		},
		{
			name:        "state lookup error is skipped with a warning",
			state:       func(string) (bool, error) { return false, errors.New("msi unavailable") },
			wantItems:   0,
			wantWarning: true,
		},
		{
			name:        "missing hook is skipped with a warning",
			state:       nil,
			wantItems:   0,
			wantWarning: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := newTestEnv(t)
			key := uninstallKeyPath(testUninstallKey, "MSI")
			if err := env.Registry.CreateKey(maintenance.HiveCurrentUser, 0, key); err != nil {
				t.Fatal(err)
			}
			if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, key, "DisplayName", "MSI App"); err != nil {
				t.Fatal(err)
			}
			if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, key, "WindowsInstaller", "1"); err != nil {
				t.Fatal(err)
			}
			if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, key, "ProductCode", "{00000000-0000-0000-0000-000000000000}"); err != nil {
				t.Fatal(err)
			}
			env.MsiProductState = tc.state

			result := scanAll(t, env)
			if len(result.Items) != tc.wantItems {
				t.Fatalf("got %d items, want %d: %+v", len(result.Items), tc.wantItems, result.Items)
			}
			if tc.wantItems == 1 {
				if result.Items[0].Meta["reason"] != "msi_product_missing" {
					t.Fatalf("reason = %q", result.Items[0].Meta["reason"])
				}
				if result.Items[0].Meta["productCode"] != "{00000000-0000-0000-0000-000000000000}" {
					t.Fatalf("product code meta = %q", result.Items[0].Meta["productCode"])
				}
			}
			if tc.wantWarning && len(result.Warnings) == 0 {
				t.Fatal("expected a warning")
			}
			if !tc.wantWarning && len(result.Warnings) != 0 {
				t.Fatalf("unexpected warnings: %v", result.Warnings)
			}
		})
	}
}

func TestRegistryResidueFindsInvalidAppPaths(t *testing.T) {
	env, _ := newTestEnv(t)
	missing := missingExe(t)
	existing := existingExe(t)

	defaultKey := testAppPathKey + `\Broken.exe`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, defaultKey, "", missing); err != nil {
		t.Fatal(err)
	}
	pathKey := testAppPathKey + `\PathOnly.exe`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, pathKey, "Path", missing); err != nil {
		t.Fatal(err)
	}
	goodKey := testAppPathKey + `\Good.exe`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, goodKey, "", existing); err != nil {
		t.Fatal(err)
	}
	wowKey := testWOWAppPathKey + `\Legacy.exe`
	if err := env.Registry.SetString(maintenance.HiveLocalMachine, 0, wowKey, "", missing); err != nil {
		t.Fatal(err)
	}

	result := scanAll(t, env)
	if len(result.Items) != 3 {
		t.Fatalf("expected three app path residues: %+v", result.Items)
	}

	defaultItem := findItem(t, result.Items, "Broken.exe")
	if defaultItem.Meta["kind"] != "appPath" || defaultItem.Meta["key"] != defaultKey || defaultItem.Meta["value"] != "" {
		t.Fatalf("unexpected default-value item: %+v", defaultItem)
	}
	if defaultItem.Meta["reason"] != "app_path_default_missing" {
		t.Fatalf("reason = %q", defaultItem.Meta["reason"])
	}

	pathItem := findItem(t, result.Items, "PathOnly.exe")
	if pathItem.Meta["value"] != "Path" || pathItem.Meta["reason"] != "app_path_path_missing" {
		t.Fatalf("unexpected Path item: %+v", pathItem)
	}

	wowItem := findItem(t, result.Items, "Legacy.exe")
	if wowItem.Meta["key"] != wowKey || !wowItem.RequiresAdmin {
		t.Fatalf("unexpected WOW item: %+v", wowItem)
	}

	report := executeClean(t, env, defaultItem.ID, pathItem.ID)
	if report.Affected != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, defaultKey, ""); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("broken default value must be deleted, err = %v", err)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, pathKey, "Path"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("broken Path value must be deleted, err = %v", err)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, goodKey, ""); err != nil || got != existing {
		t.Fatalf("good app path must be untouched: %q %v", got, err)
	}
}

func TestRegistryResidueHandlesAppPathSearchPathLists(t *testing.T) {
	env, _ := newTestEnv(t)
	missing := missingExe(t)
	existingDir := t.TempDir()

	usable := testAppPathKey + `\Usable.exe`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, usable, "Path", missing+`;`+existingDir); err != nil {
		t.Fatal(err)
	}
	broken := testAppPathKey + `\BrokenList.exe`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, broken, "Path", missing+`;`+missing); err != nil {
		t.Fatal(err)
	}

	result := scanAll(t, env)
	if len(result.Items) != 1 || result.Items[0].Name != "BrokenList.exe" {
		t.Fatalf("unexpected items: %+v", result.Items)
	}
}

func TestRegistryResidueExpandsAppPathEnvironmentVariables(t *testing.T) {
	env, _ := newTestEnv(t)
	dir := t.TempDir()
	exe := filepath.Join(dir, "app.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRASHCLEANUP_APP_DIR", dir)

	goodKey := testAppPathKey + `\EnvGood.exe`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, goodKey, "", `%TRASHCLEANUP_APP_DIR%\app.exe`); err != nil {
		t.Fatal(err)
	}
	badKey := testAppPathKey + `\EnvBad.exe`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, badKey, "", `%TRASHCLEANUP_APP_DIR%\missing.exe`); err != nil {
		t.Fatal(err)
	}

	result := scanAll(t, env)
	if len(result.Items) != 1 || result.Items[0].Name != "EnvBad.exe" {
		t.Fatalf("unexpected items: %+v", result.Items)
	}
}

func TestRegistryResidueAppPathValueBackupAndRestore(t *testing.T) {
	env, _ := newTestEnv(t)
	key := testAppPathKey + `\ValueBackup.exe`
	missing := missingExe(t)
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, key, "", missing); err != nil {
		t.Fatal(err)
	}
	item := findItem(t, scanAll(t, env).Items, "ValueBackup.exe")
	report := executeClean(t, env, item.ID)
	if report.Affected != 1 || report.BackupID == "" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, key, ""); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("broken default value must be deleted, err = %v", err)
	}

	backup, manifest, err := env.Backups.Load(report.BackupID)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Items) != 1 || manifest.Items[0].Kind != "registryValue" || manifest.Items[0].Value != "" {
		t.Fatalf("unexpected manifest: %+v", manifest.Items)
	}
	data, err := env.Backups.LoadFile(backup.ID, manifest.Items[0].File)
	if err != nil {
		t.Fatal(err)
	}
	var record valueBackup
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.Name != "" || record.Type != winreg.SZ || record.StringValue != missing {
		t.Fatalf("unexpected value backup: %+v", record)
	}

	restoreReport, err := New().(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
	if err != nil || restoreReport.Affected != 1 {
		t.Fatalf("unexpected restore: %+v %v", restoreReport, err)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, key, ""); err != nil || got != missing {
		t.Fatalf("restored default value = %q, %v", got, err)
	}
}

func TestRegistryResidueRecursiveKeyBackupAndRestore(t *testing.T) {
	env, _ := newTestEnv(t)
	key := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "Nested", "Nested App", fmt.Sprintf(`"%s" /S`, missingExe(t)))
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, key, "Publisher", "Example"); err != nil {
		t.Fatal(err)
	}
	child := key + `\Capabilities`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, child, "ApplicationName", "Nested App"); err != nil {
		t.Fatal(err)
	}

	result := scanAll(t, env)
	if len(result.Items) != 1 {
		t.Fatalf("unexpected items: %+v", result.Items)
	}
	report := executeClean(t, env, result.Items[0].ID)
	if report.Affected != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if hasChildKey(t, env.Registry, maintenance.HiveCurrentUser, 0, testUninstallKey, "Nested") {
		t.Fatal("key and its children must be deleted")
	}

	backup, manifest, err := env.Backups.Load(report.BackupID)
	if err != nil {
		t.Fatal(err)
	}
	restoreReport, err := New().(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if restoreReport.Affected != 1 {
		t.Fatalf("unexpected restore report: %+v", restoreReport)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, child, "ApplicationName"); err != nil || got != "Nested App" {
		t.Fatalf("nested value not restored: %q %v", got, err)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, key, "Publisher"); err != nil || got != "Example" {
		t.Fatalf("parent value not restored: %q %v", got, err)
	}
}

type failingBackupStore struct {
	maintenance.BackupStore
	mu        sync.Mutex
	calls     int
	failFirst bool
	failAll   bool
}

func (s *failingBackupStore) Create(moduleID, description string, files map[string][]byte, items []maintenance.ManifestItem) (maintenance.Backup, error) {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.mu.Unlock()
	if s.failAll || (s.failFirst && call == 1) {
		return maintenance.Backup{}, errors.New("disk full")
	}
	return s.BackupStore.Create(moduleID, description, files, items)
}

func TestRegistryResidueBackupFailureSkipsItemAndContinues(t *testing.T) {
	env, store := newTestEnv(t)
	env.Backups = &failingBackupStore{BackupStore: store, failFirst: true}
	missing := missingExe(t)
	first := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "First", "First App", fmt.Sprintf(`"%s"`, missing))
	second := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "Second", "Second App", fmt.Sprintf(`"%s"`, missing))

	result := scanAll(t, env)
	if len(result.Items) != 2 {
		t.Fatalf("unexpected items: %+v", result.Items)
	}
	firstID := findItem(t, result.Items, "First App").ID
	secondID := findItem(t, result.Items, "Second App").ID

	report := executeClean(t, env, firstID, secondID)
	if report.Affected != 1 {
		t.Fatalf("only the successfully backed up item may be deleted: %+v", report)
	}
	if len(report.Errors) != 1 || !strings.Contains(report.Errors[0], "disk full") {
		t.Fatalf("backup failure must be reported: %+v", report.Errors)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Reason != "backup_failed" {
		t.Fatalf("backup failure must be skipped: %+v", report.Skipped)
	}
	if !hasChildKey(t, env.Registry, maintenance.HiveCurrentUser, 0, testUninstallKey, "First") {
		t.Fatalf("item %s must be kept after a backup failure", first)
	}
	if hasChildKey(t, env.Registry, maintenance.HiveCurrentUser, 0, testUninstallKey, "Second") {
		t.Fatalf("item %s should have been deleted", second)
	}
}

func TestRegistryResidueNonAdminSkipsHKLMItems(t *testing.T) {
	env, _ := newTestEnv(t)
	env.IsAdmin = false
	missing := fmt.Sprintf(`"%s"`, missingExe(t))
	seedUninstall(t, env, maintenance.HiveLocalMachine, testUninstallKey, "System", "System App", missing)
	seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "User", "User App", missing)

	result := scanAll(t, env)
	if len(result.Items) != 2 {
		t.Fatalf("unexpected items: %+v", result.Items)
	}
	systemItem := findItem(t, result.Items, "System App")
	userItem := findItem(t, result.Items, "User App")
	if !systemItem.RequiresAdmin || userItem.RequiresAdmin {
		t.Fatalf("unexpected admin flags: system=%v user=%v", systemItem.RequiresAdmin, userItem.RequiresAdmin)
	}

	report := executeClean(t, env, systemItem.ID, userItem.ID)
	if report.Affected != 1 {
		t.Fatalf("only HKCU item may be cleaned: %+v", report)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Reason != "requires_admin" {
		t.Fatalf("HKLM item must be skipped: %+v", report.Skipped)
	}
	if !hasChildKey(t, env.Registry, maintenance.HiveLocalMachine, 0, testUninstallKey, "System") {
		t.Fatal("HKLM item must remain without admin")
	}
	if hasChildKey(t, env.Registry, maintenance.HiveCurrentUser, 0, testUninstallKey, "User") {
		t.Fatal("HKCU item should have been deleted")
	}
}

func TestRegistryResidueSkipsUnknownAndDuplicateIDs(t *testing.T) {
	env, _ := newTestEnv(t)
	report := executeClean(t, env, "missing", "missing")
	if report.Affected != 0 {
		t.Fatalf("unknown IDs must not affect anything: %+v", report)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Reason != "unknown_item" {
		t.Fatalf("unknown IDs must be skipped once: %+v", report.Skipped)
	}
}

func TestRegistryResiduePreview(t *testing.T) {
	env, _ := newTestEnv(t)
	mod := New()

	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "registry.residue",
		Action:   "clean",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview, "未发现高置信度残留") {
		t.Fatalf("empty preview = %q", preview)
	}

	key := seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "Preview", "Preview App", fmt.Sprintf(`"%s"`, missingExe(t)))
	result := scanAll(t, env)
	if len(result.Items) != 1 {
		t.Fatalf("unexpected items: %+v", result.Items)
	}
	preview, err = mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "registry.residue",
		ItemIDs:  []string{result.Items[0].ID},
		Action:   "clean",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview, "Preview App") || !strings.Contains(preview, "HKCU\\"+key) {
		t.Fatalf("preview must identify the target: %q", preview)
	}
	if !strings.Contains(preview, "备份") {
		t.Fatalf("preview must mention the backup: %q", preview)
	}
	if !hasChildKey(t, env.Registry, maintenance.HiveCurrentUser, 0, testUninstallKey, "Preview") {
		t.Fatal("preview must not delete anything")
	}

	if _, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: "registry.residue",
		ItemIDs:  []string{"missing"},
		Action:   "clean",
	}); err == nil {
		t.Fatal("preview must reject an unknown item ID")
	}
}

func TestRegistryResidueRestoreRejectsOutOfScopeTarget(t *testing.T) {
	env, store := newTestEnv(t)
	data := []byte(`{"type":"string","data":"evil"}`)
	backup, err := store.Create("registry.residue", "tampered", map[string][]byte{"item-0001.json": data},
		[]maintenance.ManifestItem{{
			Kind: "registryValue", Hive: "HKCU", View: 0,
			Key: `Software\Microsoft\Windows\CurrentVersion\Run`, Value: "Evil",
			File: "item-0001.json", SHA256: maintenance.HashBytes(data),
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	report, err := New().(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
	if err == nil && report.Affected == 0 && len(report.Errors) == 0 {
		t.Fatal("out-of-scope restore must be rejected")
	}
	if report.Affected != 0 {
		t.Fatalf("out-of-scope restore must not affect anything: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, `Software\Microsoft\Windows\CurrentVersion\Run`, "Evil"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("out-of-scope value must not be written, err = %v", err)
	}
}

func TestRegistryResidueRestoreRejectsUnsupportedManifestKind(t *testing.T) {
	env, store := newTestEnv(t)
	data := []byte(`{"path":"C:\\evil.exe"}`)
	backup, err := store.Create("registry.residue", "unsupported", map[string][]byte{"item-0001.json": data},
		[]maintenance.ManifestItem{{
			Kind: "file", File: "item-0001.json", SHA256: maintenance.HashBytes(data),
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	report, err := New().(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
	if err == nil && len(report.Errors) == 0 {
		t.Fatal("unsupported manifest kind must be rejected")
	}
	if report.Affected != 0 {
		t.Fatalf("unsupported manifest kind must not affect anything: %+v", report)
	}
}

func TestRegistryResidueRestoreRejectsMismatchedBackupPayload(t *testing.T) {
	env, store := newTestEnv(t)
	payload := []byte(`{"kind":"registryValue","hive":"HKCU","view":0,"key":"Software\\Microsoft\\Windows\\CurrentVersion\\Run","name":"Evil","type":1,"stringValue":"evil"}`)
	allowedKey := testAppPathKey + `\Evil.exe`
	backup, err := store.Create("registry.residue", "mismatched", map[string][]byte{"item-0001.json": payload},
		[]maintenance.ManifestItem{{
			Kind: "registryValue", Hive: "HKCU", View: 0,
			Key: allowedKey, Value: "Path",
			File: "item-0001.json", SHA256: maintenance.HashBytes(payload),
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	report, err := New().(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
	if err == nil && len(report.Errors) == 0 {
		t.Fatal("a payload whose target does not match the manifest must be rejected")
	}
	if report.Affected != 0 {
		t.Fatalf("mismatched payload must not affect anything: %+v", report)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, `Software\Microsoft\Windows\CurrentVersion\Run`, "Evil"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("mismatched payload must not write outside the module scope, err = %v", err)
	}
}

func TestRegistryResidueRestoreRejectsNestedKeyOutsideParent(t *testing.T) {
	env, store := newTestEnv(t)
	topKey := testUninstallKey + `\Victim`
	siblingKey := testUninstallKey + `\Other`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, siblingKey, "DisplayName", "Keep"); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(keyBackup{
		Kind: "registryKey", Hive: "HKCU", View: 0, Key: topKey,
		Values: []valueData{{Name: "DisplayName", Type: winreg.SZ, StringValue: "Tampered"}},
		SubKeys: []keyBackup{{
			Kind: "registryKey", Hive: "HKCU", View: 0, Key: siblingKey,
			Values: []valueData{{Name: "DisplayName", Type: winreg.SZ, StringValue: "Evil"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("registry.residue", "nested tamper", map[string][]byte{"item-0001.json": payload},
		[]maintenance.ManifestItem{{
			Kind: "registryKey", Hive: "HKCU", View: 0, Key: topKey,
			File: "item-0001.json", SHA256: maintenance.HashBytes(payload),
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	report, err := New().(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
	if err == nil && len(report.Errors) == 0 {
		t.Fatal("a nested record outside its parent key must be rejected")
	}
	if report.Affected != 0 {
		t.Fatalf("rejected nested record must not affect anything: %+v", report)
	}
	if hasChildKey(t, env.Registry, maintenance.HiveCurrentUser, 0, testUninstallKey, "Victim") {
		t.Fatal("validation must reject the item before creating the top-level key")
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, siblingKey, "DisplayName"); err != nil || got != "Keep" {
		t.Fatalf("sibling key must be unchanged: %q %v", got, err)
	}
}

func TestRegistryResidueRestoreValidatesBeforeWritingUnsupportedValueType(t *testing.T) {
	env, store := newTestEnv(t)
	key := testUninstallKey + `\Preexisting`
	if err := env.Registry.SetString(maintenance.HiveCurrentUser, 0, key, "DisplayName", "Original"); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(keyBackup{
		Kind: "registryKey", Hive: "HKCU", View: 0, Key: key,
		Values: []valueData{
			{Name: "DisplayName", Type: winreg.SZ, StringValue: "Changed"},
			{Name: "BadType", Type: winreg.LINK},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("registry.residue", "unsupported value", map[string][]byte{"item-0001.json": payload},
		[]maintenance.ManifestItem{{
			Kind: "registryKey", Hive: "HKCU", View: 0, Key: key,
			File: "item-0001.json", SHA256: maintenance.HashBytes(payload),
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	report, err := New().(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
	if err == nil && len(report.Errors) == 0 {
		t.Fatal("an unsupported value type must be rejected")
	}
	if report.Affected != 0 {
		t.Fatalf("unsupported value type must not affect anything: %+v", report)
	}
	if got, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, key, "DisplayName"); err != nil || got != "Original" {
		t.Fatalf("validation must run before any value write: %q %v", got, err)
	}
	if _, err := env.Registry.GetString(maintenance.HiveCurrentUser, 0, key, "BadType"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("unsupported value must not be written, err = %v", err)
	}
}

func TestRegistryResidueRestoreRequiresManifestSHA256(t *testing.T) {
	env, store := newTestEnv(t)
	key := testUninstallKey + `\NoHash`
	payload, err := json.Marshal(keyBackup{
		Kind: "registryKey", Hive: "HKCU", View: 0, Key: key,
		Values: []valueData{{Name: "DisplayName", Type: winreg.SZ, StringValue: "NoHash"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	backup, err := store.Create("registry.residue", "missing hash", map[string][]byte{"item-0001.json": payload},
		[]maintenance.ManifestItem{{
			Kind: "registryKey", Hive: "HKCU", View: 0, Key: key,
			File: "item-0001.json", SHA256: maintenance.HashBytes(payload),
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Items[0].SHA256 = ""
	report, err := New().(maintenance.BackupRestorer).Restore(context.Background(), env, backup, manifest)
	if err == nil && len(report.Errors) == 0 {
		t.Fatal("a manifest item without a SHA-256 must be rejected")
	}
	if report.Affected != 0 {
		t.Fatalf("missing SHA-256 must not affect anything: %+v", report)
	}
	if hasChildKey(t, env.Registry, maintenance.HiveCurrentUser, 0, testUninstallKey, "NoHash") {
		t.Fatal("missing SHA-256 must be rejected before any registry write")
	}
}

func TestRegistryResidueStableIDAcrossScans(t *testing.T) {
	env, _ := newTestEnv(t)
	seedUninstall(t, env, maintenance.HiveCurrentUser, testUninstallKey, "Stable", "Stable App", fmt.Sprintf(`"%s"`, missingExe(t)))
	first := scanAll(t, env)
	second := scanAll(t, env)
	if len(first.Items) != 1 || len(second.Items) != 1 {
		t.Fatalf("unexpected scans: %+v %+v", first.Items, second.Items)
	}
	if first.Items[0].ID != second.Items[0].ID {
		t.Fatalf("IDs must be stable: %q != %q", first.Items[0].ID, second.Items[0].ID)
	}
}
