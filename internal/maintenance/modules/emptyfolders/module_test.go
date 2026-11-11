package emptyfolders

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"trashcleanup/internal/maintenance"
	modules "trashcleanup/internal/maintenance/modules"
	"trashcleanup/internal/safety"
)

func makeDir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("创建目录 %q 失败: %v", path, err)
	}
	return path
}

func scanRoots(t *testing.T, mod maintenance.Module, env *maintenance.Env, opts maintenance.ScanOptions) maintenance.ModuleResult {
	t.Helper()
	result, err := mod.Scan(context.Background(), env, opts, nil)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	return result
}

func stableDirID(t *testing.T, path string) string {
	t.Helper()
	canonical, err := safety.CanonicalPath(path)
	if err != nil {
		t.Fatalf("规范化路径 %q 失败: %v", path, err)
	}
	return maintenance.StableID(moduleID, "dir", strings.ToLower(filepath.Clean(canonical)))
}

func TestEmptyFoldersFindsLeafDirsAndSkipsNonEmpty(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	empty := makeDir(t, filepath.Join(root, "empty"))
	nonEmpty := makeDir(t, filepath.Join(root, "nonempty"))
	if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 || result.Items[0].Path != empty {
		t.Fatalf("unexpected: %+v", result)
	}
	item := result.Items[0]
	if !result.Available || result.ItemCount != 1 || result.Bytes != 0 {
		t.Fatalf("unexpected result metadata: %+v", result)
	}
	if item.Bytes != 0 || item.SelectedByDefault || item.Risk != maintenance.RiskLow || item.RequiresAdmin {
		t.Fatalf("unexpected item metadata: %+v", item)
	}
	if item.ID != stableDirID(t, empty) {
		t.Fatalf("unstable item ID: %q", item.ID)
	}
	if item.State != "ready" || item.Name != "empty" {
		t.Fatalf("unexpected item display fields: %+v", item)
	}
}

func TestEmptyFoldersFindsNestedEmptyDirectories(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	nested := makeDir(t, filepath.Join(root, "parent", "child", "empty"))
	makeDir(t, filepath.Join(root, "another"))

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 2 {
		t.Fatalf("expected the two empty leaves, got %+v", result.Items)
	}
	got := map[string]bool{}
	for _, item := range result.Items {
		got[item.Path] = true
	}
	if !got[nested] || !got[filepath.Join(root, "another")] {
		t.Fatalf("unexpected paths: %+v", got)
	}
	if got[filepath.Join(root, "parent")] || got[filepath.Join(root, "parent", "child")] {
		t.Fatalf("non-empty ancestors must not be reported: %+v", got)
	}
}

func TestEmptyFoldersDoesNotReportScanRoot(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 0 || result.ItemCount != 0 {
		t.Fatalf("the scan root itself must never be reported: %+v", result)
	}
}

func TestEmptyFoldersDefaultRootsSkipAppData(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	desktop := makeDir(t, filepath.Join(env.Paths.UserProfile, "Desktop", "empty"))
	documents := makeDir(t, filepath.Join(env.Paths.UserProfile, "Documents", "nested", "empty"))
	appData := makeDir(t, filepath.Join(env.Paths.LocalAppData, "Leftover"))
	for _, name := range []string{"Downloads", "Pictures", "Videos", "Music"} {
		makeDir(t, filepath.Join(env.Paths.UserProfile, name))
	}

	result := scanRoots(t, New(), env, maintenance.ScanOptions{})
	got := map[string]bool{}
	for _, item := range result.Items {
		got[item.Path] = true
	}
	if !got[desktop] || !got[documents] {
		t.Fatalf("default roots must be scanned: %+v", got)
	}
	if got[appData] {
		t.Fatalf("AppData must not be scanned by default: %+v", got)
	}
}

func TestEmptyFoldersSkipsExclusions(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	excluded := filepath.Join(root, "excluded")
	makeDir(t, filepath.Join(excluded, "empty"))
	kept := makeDir(t, filepath.Join(root, "kept"))

	result := scanRoots(t, New(), env, maintenance.ScanOptions{
		Roots:      []string{root},
		Exclusions: []string{excluded},
	})
	if len(result.Items) != 1 || result.Items[0].Path != kept {
		t.Fatalf("excluded directories must be skipped: %+v", result.Items)
	}
}

func TestEmptyFoldersSkipsJunction(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}})
	for _, item := range result.Items {
		if item.Path == link {
			t.Fatalf("junction must not be reported as an empty folder: %+v", item)
		}
	}
	if len(result.Items) != 0 {
		t.Fatalf("junction target must not be scanned: %+v", result.Items)
	}
}

func TestEmptyFoldersSkipsRootBelowJunction(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	outside := t.TempDir()
	makeDir(t, filepath.Join(outside, "empty"))
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{filepath.Join(link, "empty")}})
	if len(result.Items) != 0 {
		t.Fatalf("a root below a junction must not be scanned: %+v", result.Items)
	}
	if !strings.Contains(strings.Join(result.Warnings, "|"), "重解析点") {
		t.Fatalf("junction ancestor must be reported: %+v", result.Warnings)
	}
}

func TestEmptyFoldersRejectsInvalidRoots(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	drive := filepath.VolumeName(t.TempDir())
	if drive == "" {
		drive = "C:"
	}
	driveRoot := drive + string(filepath.Separator)

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{`relative\dir`, driveRoot}})
	if len(result.Items) != 0 {
		t.Fatalf("invalid roots must not be scanned: %+v", result.Items)
	}
	joined := strings.Join(result.Warnings, "|")
	if !strings.Contains(joined, "必须是绝对路径") {
		t.Fatalf("relative root must be rejected: %+v", result.Warnings)
	}
	if !strings.Contains(joined, "驱动器根目录") {
		t.Fatalf("drive root must be rejected: %+v", result.Warnings)
	}
}

func TestEmptyFoldersExcludesScanRoot(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	makeDir(t, filepath.Join(root, "empty"))

	result := scanRoots(t, New(), env, maintenance.ScanOptions{
		Roots:      []string{root},
		Exclusions: []string{root},
	})
	if len(result.Items) != 0 {
		t.Fatalf("an excluded root must not be scanned: %+v", result.Items)
	}
	if !strings.Contains(strings.Join(result.Warnings, "|"), "排除项") {
		t.Fatalf("excluded root must be reported: %+v", result.Warnings)
	}
}

func TestEmptyFoldersNestedRootIsNotReported(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	nested := makeDir(t, filepath.Join(root, "parent", "nested"))

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root, nested}})
	if len(result.Items) != 0 {
		t.Fatalf("nested explicit roots must not be reported: %+v", result.Items)
	}
}

func TestEmptyFoldersScanEmitsProgressCounts(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	makeDir(t, filepath.Join(root, "one"))
	makeDir(t, filepath.Join(root, "two"))

	var counts []int64
	_, err := New().Scan(context.Background(), env, maintenance.ScanOptions{Roots: []string{root}}, func(p maintenance.Progress) {
		counts = append(counts, p.ScannedItems)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 2 || counts[0] != 1 || counts[1] != 2 {
		t.Fatalf("scan progress must carry item counts: %+v", counts)
	}
}

func TestEmptyFoldersMissingRootIsWarning(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	missing := filepath.Join(t.TempDir(), "missing")

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{missing}})
	if len(result.Items) != 0 {
		t.Fatalf("missing root must not yield items: %+v", result)
	}
	if !result.Available {
		t.Fatalf("explicit roots must keep the module available: %+v", result)
	}
	if len(result.Warnings) == 0 {
		t.Fatalf("missing root must be reported as a warning: %+v", result.Warnings)
	}
	joined := strings.Join(result.Warnings, "|")
	if !strings.Contains(joined, "不存在") || !strings.Contains(joined, "missing") {
		t.Fatalf("unexpected warning: %+v", result.Warnings)
	}
}

func TestEmptyFoldersExecuteRecyclesEmptyDirectories(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	empty := makeDir(t, filepath.Join(root, "empty"))
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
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
	if report.Affected != 1 || report.FreedBytes != 0 || len(report.Errors) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	calls := modules.RecycleCalls()
	if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != empty {
		t.Fatalf("unexpected recycle calls: %+v", calls)
	}
}

func TestEmptyFoldersExecuteSkipsDirectoryThatBecameNonEmpty(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	empty := makeDir(t, filepath.Join(root, "empty"))
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	if err := os.WriteFile(filepath.Join(empty, "later.txt"), []byte("x"), 0o644); err != nil {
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
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonNotEmpty {
		t.Fatalf("non-empty directory must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("non-empty directory must not be recycled: %+v", calls)
	}
	if _, statErr := os.Stat(empty); statErr != nil {
		t.Fatalf("directory must be kept: %v", statErr)
	}
}

func TestEmptyFoldersExecuteSkipsRedirectedParent(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	parent := makeDir(t, filepath.Join(root, "parent"))
	target := makeDir(t, filepath.Join(parent, "target"))
	outside := t.TempDir()
	makeDir(t, filepath.Join(outside, "target"))

	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 || result.Items[0].Path != target {
		t.Fatalf("unexpected scan: %+v", result)
	}

	// Replace the scanned parent with a junction to another volume/directory
	// that also contains an empty "target".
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
		t.Fatalf("a redirected parent must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("a redirected target must not be recycled: %+v", calls)
	}
}

func TestEmptyFoldersExecuteReappliesExclusions(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	empty := makeDir(t, filepath.Join(root, "empty"))

	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	env.Exclusions = []string{empty}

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
		t.Fatalf("excluded directory must not be recycled: %+v", calls)
	}
	if _, statErr := os.Stat(empty); statErr != nil {
		t.Fatalf("excluded directory must be kept: %v", statErr)
	}
}

func TestEmptyFoldersExecuteRecycleFailureKeepsDirectory(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Recycle = func([]string) (int, error) {
		return 0, errors.New("回收站不可用")
	}
	root := t.TempDir()
	empty := makeDir(t, filepath.Join(root, "empty"))
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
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
	if _, statErr := os.Stat(empty); statErr != nil {
		t.Fatalf("failed recycle must keep the directory: %v", statErr)
	}
}

func TestEmptyFoldersExecuteZeroRecycledIsFailure(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.Recycle = func([]string) (int, error) {
		return 0, nil
	}
	root := t.TempDir()
	makeDir(t, filepath.Join(root, "empty"))
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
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
	if report.Affected != 0 || len(report.Errors) == 0 || len(report.Skipped) != 1 {
		t.Fatalf("zero recycled must be reported as failure: %+v", report)
	}
}

func TestEmptyFoldersExecuteUnknownItemIsSkipped(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	mod := New()
	scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{t.TempDir()}})

	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{"unknown"},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != "unknown_item" {
		t.Fatalf("unknown item must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("unknown item must not be recycled: %+v", calls)
	}
}

func TestEmptyFoldersPreviewListsDirectories(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	empty := makeDir(t, filepath.Join(root, "empty"))
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})

	preview, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview, empty) || !strings.Contains(preview, "回收站") {
		t.Fatalf("preview must list the directory: %q", preview)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("preview must not recycle: %+v", calls)
	}
}

func TestEmptyFoldersPreviewRejectsUnknownItem(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	mod := New()
	scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{t.TempDir()}})

	if _, err := mod.Preview(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{"unknown"},
		Action:   actionRecycle,
	}); err == nil {
		t.Fatal("unknown item must be rejected")
	}
}

func TestEmptyFoldersDeduplicatesOverlappingRoots(t *testing.T) {
	env := modules.NewEnv(t, &modules.FakeRunner{})
	root := t.TempDir()
	empty := makeDir(t, filepath.Join(root, "parent", "empty"))

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root, filepath.Join(root, "parent")}})
	if len(result.Items) != 1 || result.Items[0].Path != empty || result.ItemCount != 1 {
		t.Fatalf("overlapping roots must not duplicate items: %+v", result)
	}
}

func TestEmptyFoldersMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "files.emptyfolders" || meta.Group != maintenance.GroupFiles {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	if meta.Risk != maintenance.RiskLow || meta.RequiresAdmin || meta.DefaultScan || meta.SupportsBackup {
		t.Fatalf("unexpected metadata flags: %+v", meta)
	}
	if len(meta.Actions) != 1 || meta.Actions[0].Name != "recycle" {
		t.Fatalf("unexpected actions: %+v", meta.Actions)
	}
}
