package brokenshortcuts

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

func testEnv(t *testing.T) *maintenance.Env {
	t.Helper()
	env := modules.NewEnv(t, &modules.FakeRunner{})
	env.ResolveShortcut = func(string) (string, error) {
		return "", errors.New("resolver not configured for this test")
	}
	return env
}

func writeShortcut(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录 %q 失败: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("lnk"), 0o644); err != nil {
		t.Fatalf("写入快捷方式 %q 失败: %v", path, err)
	}
}

func scanRoots(t *testing.T, mod maintenance.Module, env *maintenance.Env, opts maintenance.ScanOptions) maintenance.ModuleResult {
	t.Helper()
	result, err := mod.Scan(context.Background(), env, opts, nil)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	return result
}

func stableShortcutID(t *testing.T, path string) string {
	t.Helper()
	canonical, err := safety.CanonicalPath(path)
	if err != nil {
		t.Fatalf("规范化路径 %q 失败: %v", path, err)
	}
	return maintenance.StableID(moduleID, "shortcut", strings.ToLower(filepath.Clean(canonical)))
}

func TestBrokenShortcutsUsesResolver(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	good := filepath.Join(root, "good.lnk")
	broken := filepath.Join(root, "broken.lnk")
	writeShortcut(t, good)
	writeShortcut(t, broken)

	target := filepath.Join(t.TempDir(), "target.exe")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing.exe")
	env.ResolveShortcut = func(path string) (string, error) {
		if strings.Contains(path, "good") {
			return target, nil
		}
		return missing, nil
	}

	result, err := New().Scan(context.Background(), env, maintenance.ScanOptions{Roots: []string{root}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].Path != broken {
		t.Fatalf("unexpected scan result: %+v", result)
	}

	item := result.Items[0]
	if !result.Available || result.ItemCount != 1 || result.Bytes != 0 {
		t.Fatalf("unexpected result metadata: %+v", result)
	}
	if item.Bytes != 0 || item.SelectedByDefault || item.Risk != maintenance.RiskLow || item.RequiresAdmin {
		t.Fatalf("unexpected item metadata: %+v", item)
	}
	if item.State != "ready" || item.Name != "broken.lnk" {
		t.Fatalf("unexpected item display fields: %+v", item)
	}
	if item.ID != stableShortcutID(t, broken) {
		t.Fatalf("unstable item ID: %q", item.ID)
	}
	if item.Meta["target"] != missing {
		t.Fatalf("item must expose the missing target: %+v", item.Meta)
	}
}

func TestBrokenShortcutsUnknownResolverResultIsNotSelected(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	failed := filepath.Join(root, "failed.lnk")
	empty := filepath.Join(root, "empty.lnk")
	writeShortcut(t, failed)
	writeShortcut(t, empty)
	env.ResolveShortcut = func(path string) (string, error) {
		if strings.Contains(path, "failed") {
			return "", errors.New("损坏的快捷方式")
		}
		return "", nil
	}

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 2 {
		t.Fatalf("unknown shortcuts must be reported: %+v", result.Items)
	}
	for _, item := range result.Items {
		if item.State != "unknown" {
			t.Fatalf("unresolvable shortcut must be unknown: %+v", item)
		}
		if item.SelectedByDefault {
			t.Fatalf("unknown shortcut must not be selected by default: %+v", item)
		}
		if !strings.Contains(item.Detail, "无法解析") {
			t.Fatalf("unknown shortcut must explain the failure: %+v", item)
		}
	}
}

func TestBrokenShortcutsOnlyResolvesLnkFiles(t *testing.T) {
	env := testEnv(t)
	calls := 0
	env.ResolveShortcut = func(string) (string, error) {
		calls++
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "page.url"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	upper := filepath.Join(root, "UPPER.LNK")
	writeShortcut(t, upper)

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 || result.Items[0].Path != upper {
		t.Fatalf("only .lnk files must be scanned: %+v", result.Items)
	}
	if calls != 1 {
		t.Fatalf("resolver must only run for .lnk files, calls = %d", calls)
	}
}

func TestBrokenShortcutsDefaultRoots(t *testing.T) {
	env := testEnv(t)
	missing := filepath.Join(t.TempDir(), "missing.exe")
	env.ResolveShortcut = func(string) (string, error) { return missing, nil }

	userDesktop := filepath.Join(env.Paths.UserProfile, "Desktop", "desktop.lnk")
	userStart := filepath.Join(env.Paths.AppData, `Microsoft\Windows\Start Menu\Programs\start.lnk`)
	quickLaunch := filepath.Join(env.Paths.AppData, `Microsoft\Internet Explorer\Quick Launch\quick.lnk`)
	publicDesktop := filepath.Join(filepath.Dir(env.Paths.UserProfile), "Public", "Desktop", "public.lnk")
	commonStart := filepath.Join(env.Paths.ProgramData, `Microsoft\Windows\Start Menu\Programs\common.lnk`)
	for _, path := range []string{userDesktop, userStart, quickLaunch, publicDesktop, commonStart} {
		writeShortcut(t, path)
	}

	result := scanRoots(t, New(), env, maintenance.ScanOptions{})
	if len(result.Items) != 5 {
		t.Fatalf("default roots must all be scanned: %+v", result.Items)
	}
	got := map[string]maintenance.Item{}
	for _, item := range result.Items {
		got[item.Path] = item
	}
	for _, path := range []string{userDesktop, userStart, quickLaunch} {
		if _, ok := got[path]; !ok {
			t.Fatalf("missing user shortcut %q: %+v", path, got)
		}
		if got[path].RequiresAdmin {
			t.Fatalf("user shortcut must not require admin: %+v", got[path])
		}
	}
	for _, path := range []string{publicDesktop, commonStart} {
		if _, ok := got[path]; !ok {
			t.Fatalf("missing shared shortcut %q: %+v", path, got)
		}
		if !got[path].RequiresAdmin {
			t.Fatalf("shared shortcut must require admin: %+v", got[path])
		}
	}
}

func TestBrokenShortcutsExplicitMissingRootIsWarning(t *testing.T) {
	env := testEnv(t)
	missing := filepath.Join(t.TempDir(), "missing")

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{missing}})
	if len(result.Items) != 0 {
		t.Fatalf("missing root must not yield items: %+v", result)
	}
	if !result.Available {
		t.Fatalf("explicit roots must keep the module available: %+v", result)
	}
	joined := strings.Join(result.Warnings, "|")
	if !strings.Contains(joined, "不存在") || !strings.Contains(joined, "missing") {
		t.Fatalf("missing root must be reported: %+v", result.Warnings)
	}
}

func TestBrokenShortcutsRejectsInvalidRoots(t *testing.T) {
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

func TestBrokenShortcutsSkipsExclusions(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	excluded := filepath.Join(root, "excluded.lnk")
	kept := filepath.Join(root, "kept.lnk")
	writeShortcut(t, excluded)
	writeShortcut(t, kept)
	missing := filepath.Join(t.TempDir(), "missing.exe")
	env.ResolveShortcut = func(string) (string, error) { return missing, nil }

	result := scanRoots(t, New(), env, maintenance.ScanOptions{
		Roots:      []string{root},
		Exclusions: []string{excluded},
	})
	if len(result.Items) != 1 || result.Items[0].Path != kept {
		t.Fatalf("excluded shortcuts must be skipped: %+v", result.Items)
	}
}

func TestBrokenShortcutsSkipsJunction(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	outside := t.TempDir()
	writeShortcut(t, filepath.Join(outside, "broken.lnk"))
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}
	calls := 0
	env.ResolveShortcut = func(string) (string, error) {
		calls++
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}

	result := scanRoots(t, New(), env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 0 {
		t.Fatalf("junction targets must not be scanned: %+v", result.Items)
	}
	if calls != 0 {
		t.Fatalf("resolver must not run behind a junction, calls = %d", calls)
	}
}

func TestBrokenShortcutsScanRequiresResolver(t *testing.T) {
	env := testEnv(t)
	env.ResolveShortcut = nil
	if _, err := New().Scan(context.Background(), env, maintenance.ScanOptions{Roots: []string{t.TempDir()}}, nil); err == nil {
		t.Fatal("scan without a resolver must fail")
	}
}

func TestBrokenShortcutsScanEmitsProgressCounts(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	writeShortcut(t, filepath.Join(root, "one.lnk"))
	writeShortcut(t, filepath.Join(root, "two.lnk"))
	missing := filepath.Join(t.TempDir(), "missing.exe")
	env.ResolveShortcut = func(string) (string, error) { return missing, nil }

	var counts []int64
	if _, err := New().Scan(context.Background(), env, maintenance.ScanOptions{Roots: []string{root}}, func(p maintenance.Progress) {
		counts = append(counts, p.ScannedItems)
	}); err != nil {
		t.Fatal(err)
	}
	if len(counts) != 2 || counts[0] != 1 || counts[1] != 2 {
		t.Fatalf("scan progress must carry item counts: %+v", counts)
	}
}

func TestBrokenShortcutsExecuteRecyclesShortcut(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	broken := filepath.Join(root, "broken.lnk")
	writeShortcut(t, broken)
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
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
	if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != broken {
		t.Fatalf("unexpected recycle calls: %+v", calls)
	}
}

func TestBrokenShortcutsExecuteRecycleFailureKeepsFile(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	broken := filepath.Join(root, "broken.lnk")
	writeShortcut(t, broken)
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	env.Recycle = func([]string) (int, error) {
		return 0, errors.New("回收站不可用")
	}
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
	if _, statErr := os.Stat(broken); statErr != nil {
		t.Fatalf("failed recycle must keep the shortcut: %v", statErr)
	}
}

func TestBrokenShortcutsExecuteZeroRecycledIsFailure(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	writeShortcut(t, filepath.Join(root, "broken.lnk"))
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	env.Recycle = func([]string) (int, error) { return 0, nil }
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

func TestBrokenShortcutsExecuteRequiresRecycle(t *testing.T) {
	env := testEnv(t)
	mod := New()
	scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{t.TempDir()}})
	env.Recycle = nil
	if _, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{"unknown"},
		Action:   actionRecycle,
	}, nil); err == nil {
		t.Fatal("execute without a recycle operation must fail")
	}
}

func TestBrokenShortcutsExecuteUnknownItemIsSkipped(t *testing.T) {
	env := testEnv(t)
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
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonUnknownItem {
		t.Fatalf("unknown item must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("unknown item must not be recycled: %+v", calls)
	}
}

func TestBrokenShortcutsExecuteRejectsPathOutsideRoot(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.lnk")
	writeShortcut(t, outside)
	mod := New().(*module)
	mod.mu.Lock()
	mod.scanned = map[string]scannedShortcut{"outside": {path: outside, state: stateReady}}
	mod.roots = []scanRoot{{path: root}}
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

func TestBrokenShortcutsExecuteReappliesExclusions(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	broken := filepath.Join(root, "broken.lnk")
	writeShortcut(t, broken)
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	env.Exclusions = []string{broken}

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
		t.Fatalf("excluded shortcut must not be recycled: %+v", calls)
	}
}

func TestBrokenShortcutsExecuteSkipsRedirectedParent(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	broken := filepath.Join(parent, "broken.lnk")
	writeShortcut(t, broken)
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}

	outside := t.TempDir()
	writeShortcut(t, filepath.Join(outside, "broken.lnk"))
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
		t.Fatalf("redirected shortcut must not be recycled: %+v", calls)
	}
}

func TestBrokenShortcutsExecuteSharedShortcutRequiresAdmin(t *testing.T) {
	env := testEnv(t)
	publicDesktop := filepath.Join(filepath.Dir(env.Paths.UserProfile), "Public", "Desktop")
	broken := filepath.Join(publicDesktop, "public.lnk")
	writeShortcut(t, broken)
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{publicDesktop}})
	if len(result.Items) != 1 || !result.Items[0].RequiresAdmin {
		t.Fatalf("shared shortcut must require admin: %+v", result.Items)
	}

	env.IsAdmin = false
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonRequiresAdmin {
		t.Fatalf("shared shortcut without admin must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("shared shortcut must not be recycled without admin: %+v", calls)
	}
}

func TestBrokenShortcutsPreviewListsShortcuts(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	broken := filepath.Join(root, "broken.lnk")
	writeShortcut(t, broken)
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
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
	if !strings.Contains(preview, broken) || !strings.Contains(preview, "回收站") {
		t.Fatalf("preview must list the shortcut and Recycle Bin semantics: %q", preview)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("preview must not recycle: %+v", calls)
	}
}

func TestBrokenShortcutsPreviewRejectsUnknownItem(t *testing.T) {
	env := testEnv(t)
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

func TestBrokenShortcutsScanResetsStaleItems(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	writeShortcut(t, filepath.Join(root, "broken.lnk"))
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	staleID := result.Items[0].ID

	scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{t.TempDir()}})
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

func TestBrokenShortcutsExecuteSkipsRepairedTarget(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	broken := filepath.Join(root, "broken.lnk")
	writeShortcut(t, broken)
	target := filepath.Join(t.TempDir(), "missing.exe")
	env.ResolveShortcut = func(string) (string, error) { return target, nil }
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 || result.Items[0].State != stateReady {
		t.Fatalf("unexpected scan: %+v", result)
	}

	// Repair the shortcut's target after the scan.
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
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
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonTargetExists {
		t.Fatalf("a repaired shortcut must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("a repaired shortcut must not be recycled: %+v", calls)
	}
	if _, statErr := os.Stat(broken); statErr != nil {
		t.Fatalf("a repaired shortcut must be kept: %v", statErr)
	}
}

func TestBrokenShortcutsExecuteSkipsUnknownItem(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	unknown := filepath.Join(root, "unknown.lnk")
	writeShortcut(t, unknown)
	env.ResolveShortcut = func(string) (string, error) {
		return "", errors.New("损坏的快捷方式")
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 || result.Items[0].State != stateUnknown {
		t.Fatalf("unexpected scan: %+v", result)
	}

	// The resolver now reports a missing target, but the item was never
	// confirmed broken at scan time, so it must still be skipped.
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonUnverified {
		t.Fatalf("an unknown scan-time item must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("an unknown scan-time item must not be recycled: %+v", calls)
	}
}

func TestBrokenShortcutsExecuteResolverErrorSkips(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	broken := filepath.Join(root, "broken.lnk")
	writeShortcut(t, broken)
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}

	env.ResolveShortcut = func(string) (string, error) {
		return "", errors.New("COM 调用失败")
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{result.Items[0].ID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Affected != 0 || len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonUnverified {
		t.Fatalf("a resolver error at execute must be skipped: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("an unverified shortcut must not be recycled: %+v", calls)
	}
}

func TestBrokenShortcutsPreviewMarksRepairedTarget(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	broken := filepath.Join(root, "broken.lnk")
	writeShortcut(t, broken)
	target := filepath.Join(t.TempDir(), "missing.exe")
	env.ResolveShortcut = func(string) (string, error) { return target, nil }
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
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
		t.Fatalf("preview must not list a repaired shortcut for recycling: %q", preview)
	}
	if !strings.Contains(preview, broken) || !strings.Contains(preview, "已修复") {
		t.Fatalf("preview must mark the repaired shortcut as skipped: %q", preview)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("preview must not recycle: %+v", calls)
	}
}

func TestBrokenShortcutsPreviewMarksUnknownItem(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	unknown := filepath.Join(root, "unknown.lnk")
	writeShortcut(t, unknown)
	env.ResolveShortcut = func(string) (string, error) {
		return "", errors.New("损坏的快捷方式")
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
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
		t.Fatalf("preview must not list an unknown item for recycling: %q", preview)
	}
	if !strings.Contains(preview, unknown) || !strings.Contains(preview, "无法再次确认") {
		t.Fatalf("preview must mark the unknown item as skipped: %q", preview)
	}
}

func TestBrokenShortcutsFailedScanResetsStaleState(t *testing.T) {
	env := testEnv(t)
	root := t.TempDir()
	writeShortcut(t, filepath.Join(root, "broken.lnk"))
	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	mod := New()
	result := scanRoots(t, mod, env, maintenance.ScanOptions{Roots: []string{root}})
	if len(result.Items) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	staleID := result.Items[0].ID

	env.ResolveShortcut = nil
	if _, err := mod.Scan(context.Background(), env, maintenance.ScanOptions{Roots: []string{root}}, nil); err == nil {
		t.Fatal("scan without a resolver must fail")
	}

	env.ResolveShortcut = func(string) (string, error) {
		return filepath.Join(t.TempDir(), "missing.exe"), nil
	}
	report, err := mod.Execute(context.Background(), env, maintenance.ExecuteRequest{
		ModuleID: moduleID,
		ItemIDs:  []string{staleID},
		Action:   actionRecycle,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Reason != reasonUnknownItem {
		t.Fatalf("a failed scan must clear stale IDs: %+v", report)
	}
	if calls := modules.RecycleCalls(); len(calls) != 0 {
		t.Fatalf("stale items must not be recycled: %+v", calls)
	}
}

func TestBrokenShortcutsMeta(t *testing.T) {
	meta := New().Meta()
	if meta.ID != "files.brokenshortcuts" || meta.Group != maintenance.GroupFiles {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	if meta.Risk != maintenance.RiskLow || meta.RequiresAdmin || meta.DefaultScan || meta.SupportsBackup {
		t.Fatalf("unexpected metadata flags: %+v", meta)
	}
	if len(meta.Actions) != 1 || meta.Actions[0].Name != "recycle" {
		t.Fatalf("unexpected actions: %+v", meta)
	}
}
