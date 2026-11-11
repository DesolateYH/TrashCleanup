package oldinstallers

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trashcleanup/internal/maintenance"
	modules "trashcleanup/internal/maintenance/modules"
	"trashcleanup/internal/safety"
)

func testEnv(t *testing.T) *maintenance.Env {
	t.Helper()
	return modules.NewEnv(t, &modules.FakeRunner{})
}

func writeInstaller(t *testing.T, path string, ageDays int) int64 {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录 %q 失败: %v", filepath.Dir(path), err)
	}
	data := []byte("installer-data")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("写入文件 %q 失败: %v", path, err)
	}
	stamp := time.Now().AddDate(0, 0, -ageDays)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatalf("设置文件时间 %q 失败: %v", path, err)
	}
	return int64(len(data))
}

func scanRoots(t *testing.T, mod maintenance.Module, env *maintenance.Env, opts maintenance.ScanOptions) maintenance.ModuleResult {
	t.Helper()
	result, err := mod.Scan(context.Background(), env, opts, nil)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	return result
}

func stableFileID(t *testing.T, path string) string {
	t.Helper()
	canonical, err := safety.CanonicalPath(path)
	if err != nil {
		t.Fatalf("规范化路径 %q 失败: %v", path, err)
	}
	return maintenance.StableID(moduleID, "file", strings.ToLower(filepath.Clean(canonical)))
}

func TestOldInstallersFiltersByExtensionAndAge(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	old := filepath.Join(root, "setup.exe")
	recent := filepath.Join(root, "new.exe")
	other := filepath.Join(root, "notes.txt")
	writeInstaller(t, old, 200)
	writeInstaller(t, recent, 10)
	writeInstaller(t, other, 200)

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != 1 || result.Items[0].Path != old {
		t.Fatalf("unexpected: %+v", result)
	}
}

func TestOldInstallersItemMetadata(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	path := filepath.Join(root, "setup.exe")
	size := writeInstaller(t, path, 200)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if !result.Available || result.ItemCount != 1 || result.Bytes != size {
		t.Fatalf("unexpected result metadata: %+v", result)
	}
	item := result.Items[0]
	if item.Bytes != size || item.SelectedByDefault || item.Risk != maintenance.RiskMedium || item.RequiresAdmin {
		t.Fatalf("unexpected item metadata: %+v", item)
	}
	if item.State != "ready" || item.Name != "setup.exe" || item.Path != path {
		t.Fatalf("unexpected item display fields: %+v", item)
	}
	if item.ID != stableFileID(t, path) {
		t.Fatalf("unstable item ID: %q", item.ID)
	}
	if !strings.Contains(item.Detail, info.ModTime().Format(dateLayout)) {
		t.Fatalf("detail must include the modification time: %+v", item.Detail)
	}
}

func TestOldInstallersScansSupportedExtensionsCaseInsensitive(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	names := []string{
		"a.exe", "b.msi", "c.msix", "d.appx",
		"e.zip", "f.7z", "g.rar", "h.iso",
		"I.EXE", "J.ISO",
	}
	for _, name := range names {
		writeInstaller(t, filepath.Join(root, name), 200)
	}
	writeInstaller(t, filepath.Join(root, "notes.txt"), 200)

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != len(names) {
		t.Fatalf("all supported extensions must be reported, got %+v", result.Items)
	}
	got := map[string]bool{}
	for _, item := range result.Items {
		got[item.Name] = true
	}
	for _, name := range names {
		if !got[name] {
			t.Fatalf("missing %q in %+v", name, got)
		}
	}
	if got["notes.txt"] {
		t.Fatalf("unsupported extensions must be skipped: %+v", got)
	}
}

func TestOldInstallersDefaultRootIsDownloads(t *testing.T) {
	env := testEnv(t)
	download := filepath.Join(env.Paths.UserProfile, "Downloads", "setup.exe")
	writeInstaller(t, download, 200)
	writeInstaller(t, filepath.Join(env.Paths.UserProfile, "Desktop", "other.exe"), 200)

	result := scanRoots(t, New(), env, maintenance.ScanOptions{OlderThanDays: 90})
	if len(result.Items) != 1 || result.Items[0].Path != download {
		t.Fatalf("the default root must be the user's Downloads folder: %+v", result.Items)
	}
}

func TestOldInstallersDefaultOlderThanDays(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	old := filepath.Join(root, "old.exe")
	fresh := filepath.Join(root, "fresh.exe")
	writeInstaller(t, old, 120)
	writeInstaller(t, fresh, 30)

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 || result.Items[0].Path != old {
		t.Fatalf("default threshold must be 90 days: %+v", result.Items)
	}
}

func TestOldInstallersMissingRootIsWarning(t *testing.T) {
	env := testEnv(t)
	missing := filepath.Join(t.TempDir(), "missing")
	valid := t.TempDir()
	kept := filepath.Join(valid, "setup.exe")
	writeInstaller(t, kept, 200)

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{missing, valid}, OlderThanDays: 90})
	if len(result.Items) != 1 || result.Items[0].Path != kept {
		t.Fatalf("a missing root must not stop other roots: %+v", result.Items)
	}
	if !result.Available {
		t.Fatalf("one valid root must keep the module available: %+v", result)
	}
	joined := strings.Join(result.Warnings, "|")
	if !strings.Contains(joined, "不存在") || !strings.Contains(joined, "missing") {
		t.Fatalf("missing root must be reported: %+v", result.Warnings)
	}
}

func TestOldInstallersRejectsInvalidRoots(t *testing.T) {
	env := testEnv(t)
	drive := filepath.VolumeName(t.TempDir())
	if drive == "" {
		drive = "C:"
	}
	driveRoot := drive + string(filepath.Separator)

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{`relative\dir`, driveRoot}})
	if len(result.Items) != 0 {
		t.Fatalf("invalid roots must not be scanned: %+v", result.Items)
	}
	if result.Available {
		t.Fatalf("invalid-only roots must make the module unavailable: %+v", result)
	}
	joined := strings.Join(result.Warnings, "|")
	if !strings.Contains(joined, "必须是绝对路径") {
		t.Fatalf("relative root must be rejected: %+v", result.Warnings)
	}
	if !strings.Contains(joined, "驱动器根目录") {
		t.Fatalf("drive root must be rejected: %+v", result.Warnings)
	}
}

func TestOldInstallersSkipsExclusions(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	excluded := filepath.Join(root, "excluded.exe")
	kept := filepath.Join(root, "kept.msi")
	writeInstaller(t, excluded, 200)
	writeInstaller(t, kept, 200)

	result := scanRoots(t, New(), env, maintenance.ScanOptions{
		Roots:         []string{root},
		Exclusions:    []string{excluded},
		OlderThanDays: 90,
	})
	if len(result.Items) != 1 || result.Items[0].Path != kept {
		t.Fatalf("excluded files must be skipped: %+v", result.Items)
	}
}

func TestOldInstallersSkipsJunction(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	outside := t.TempDir()
	writeInstaller(t, filepath.Join(outside, "setup.exe"), 200)
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != 0 {
		t.Fatalf("junction targets must not be scanned: %+v", result.Items)
	}
}

func TestOldInstallersScanEmitsProgressCounts(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	writeInstaller(t, filepath.Join(root, "one.exe"), 200)
	writeInstaller(t, filepath.Join(root, "two.msi"), 200)

	var counts []int64
	if _, err := New().Scan(context.Background(), env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90}, func(p maintenance.Progress) {
		counts = append(counts, p.ScannedItems)
	}); err != nil {
		t.Fatal(err)
	}
	if len(counts) != 2 || counts[0] != 1 || counts[1] != 2 {
		t.Fatalf("scan progress must carry item counts: %+v", counts)
	}
}

func TestOldInstallersExecuteRecyclesInstaller(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	path := filepath.Join(root, "setup.exe")
	size := writeInstaller(t, path, 200)
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 1 || report.FreedBytes != size || len(report.Errors) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	calls := modules.RecycleCalls()
	if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != path {
		t.Fatalf("unexpected recycle calls: %+v", calls)
	}
}

func TestOldInstallersExecuteRecycleFailureKeepsFile(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	path := filepath.Join(root, "setup.exe")
	writeInstaller(t, path, 200)
	env.Recycle = func([]string) (int, error) {
		return 0, errors.New("回收站不可用")
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Errors) == 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonRecycleFailed {
		t.Fatalf("recycle failure must be reported: %+v", report)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("failed recycle must keep the file: %v", statErr)
	}
}

func TestOldInstallersExecuteZeroRecycledIsFailure(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	path := filepath.Join(root, "setup.exe")
	writeInstaller(t, path, 200)
	env.Recycle = func([]string) (int, error) { return 0, nil }
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Errors) == 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonRecycleFailed {
		t.Fatalf("zero recycled must be reported as failure: %+v", report)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("zero recycled must keep the file: %v", statErr)
	}
}

func TestOldInstallersExecuteRequiresRecycle(t *testing.T) {
	env := testEnv(t)
	mod := New()
	scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{t.TempDir()}, OlderThanDays: 90})
	env.Recycle = nil
	if _, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{"unknown"},
		Action:   actionRecycle,
	}, nil); err == nil {
		t.Fatal("execute without a recycle operation must fail")
	}
}

func TestOldInstallersExecuteUnknownItemIsSkipped(t *testing.T) {
	env := testEnv(t)
	mod := New()
	scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{t.TempDir()}, OlderThanDays: 90})

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{"unknown"},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonUnknownItem {
		t.Fatalf("unknown item must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("unknown item must not be recycled: %+v", calls)
	}
}

func TestOldInstallersExecuteRejectsPathOutsideRoot(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.exe")
	writeInstaller(t, outside, 200)
	mod := New().(*module)
	mod.mu.Lock()
	mod.scanned = map[string]scannedFile{"outside": {path: outside}}
	mod.roots = []string{root}
	mod.cutoff = time.Now().AddDate(0, 0, -90)
	mod.mu.Unlock()

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{"outside"},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonOutsideRoot {
		t.Fatalf("path outside the scan roots must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("outside path must not be recycled: %+v", calls)
	}
}

func TestOldInstallersExecuteRejectsNonInstaller(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	path := filepath.Join(root, "setup.txt")
	writeInstaller(t, path, 200)
	mod := New().(*module)
	mod.mu.Lock()
	mod.scanned = map[string]scannedFile{"txt": {path: path}}
	mod.roots = []string{root}
	mod.cutoff = time.Now().AddDate(0, 0, -90)
	mod.mu.Unlock()

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{"txt"},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonNotInstaller {
		t.Fatalf("non-installer files must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("non-installer must not be recycled: %+v", calls)
	}
}

func TestOldInstallersExecuteSkipsNewlyTouchedFile(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	path := filepath.Join(root, "setup.exe")
	writeInstaller(t, path, 200)
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonNotOldEnough {
		t.Fatalf("a freshly modified file must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("fresh file must not be recycled: %+v", calls)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("fresh file must be kept: %v", statErr)
	}
}

func TestOldInstallersExecuteReappliesExclusions(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	path := filepath.Join(root, "setup.exe")
	writeInstaller(t, path, 200)
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	env.Exclusions = []string{path}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonExcluded {
		t.Fatalf("execute must re-apply exclusions: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("excluded file must not be recycled: %+v", calls)
	}
}

func TestOldInstallersExecuteSkipsRedirectedParent(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	path := filepath.Join(parent, "setup.exe")
	writeInstaller(t, path, 200)
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}

	outside := t.TempDir()
	writeInstaller(t, filepath.Join(outside, "setup.exe"), 200)
	if err := os.Rename(parent, filepath.Join(root, "parent-real")); err != nil {
		t.Fatalf("rename parent: %v", err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", parent, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonReparsePoint {
		t.Fatalf("redirected parent must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("redirected file must not be recycled: %+v", calls)
	}
}

func TestOldInstallersPreviewListsSizeDateAndRecycleBin(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	path := filepath.Join(root, "setup.exe")
	writeInstaller(t, path, 200)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})

	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{path, formatSize(info.Size()), info.ModTime().Format(dateLayout), "回收站"} {
		if !strings.Contains(preview, want) {
			t.Fatalf("preview must contain %q: %q", want, preview)
		}
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("preview must not recycle: %+v", calls)
	}
}

func TestOldInstallersPreviewRejectsUnknownItem(t *testing.T) {
	env := testEnv(t)
	mod := New()
	scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{t.TempDir()}, OlderThanDays: 90})

	if _, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{"unknown"},
		Action:   actionRecycle,
	}); err == nil {
		t.Fatal("unknown item must be rejected")
	}
}

func TestOldInstallersPreviewMarksNewlyTouchedFile(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	path := filepath.Join(root, "setup.exe")
	writeInstaller(t, path, 200)
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}

	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(preview, "将把以下") {
		t.Fatalf("preview must not list a freshly modified file: %q", preview)
	}
	if !strings.Contains(preview, path) || !strings.Contains(preview, "不再早于") {
		t.Fatalf("preview must mark the file as skipped: %q", preview)
	}
}

func TestOldInstallersScanResetsStaleItems(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	writeInstaller(t, filepath.Join(root, "setup.exe"), 200)
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}, OlderThanDays: 90})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	staleID := result.Items[0].ID

	scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{t.TempDir()}, OlderThanDays: 90})
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{staleID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonUnknownItem {
		t.Fatalf("a new scan must discard stale IDs: %+v", report)
	}
}

func TestOldInstallersMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "files.oldinstallers" || meta.Group != maintenance.GroupFiles {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	if meta.Risk != maintenance.RiskMedium || meta.RequiresAdmin || meta.DefaultScan || meta.SupportsBackup {
		t.Fatalf("unexpected metadata flags: %+v", meta)
	}
	if len(meta.Actions) != 1 || meta.Actions[0].Name != "recycle" {
		t.Fatalf("unexpected actions: %+v", meta)
	}
}
