package cleaner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"trashcleanup/internal/config"
	"trashcleanup/internal/safety"
)

func TestCleanDeletesContentsAndKeepsRoot(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "sub", "b.tmp"), 200)
	logger, err := config.NewLogger(t.TempDir(), 7)
	if err != nil {
		t.Fatal(err)
	}

	cleaner := NewCleaner(policy, logger)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 300 || report.DeletedFiles != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("rule root must be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.tmp")); !os.IsNotExist(err) {
		t.Fatal("target file should be deleted")
	}
	if _, err := os.Stat(filepath.Join(root, "sub")); !os.IsNotExist(err) {
		t.Fatal("empty subdirectory should be removed")
	}
}

func TestCleanRespectsGlobalExclusions(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	keepDir := filepath.Join(root, "keep")
	writeTestFile(t, filepath.Join(keepDir, "secret.tmp"), 500)

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{
		Exclusions: []string{keepDir},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 {
		t.Fatalf("excluded bytes were counted: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(keepDir, "secret.tmp")); err != nil {
		t.Fatalf("excluded file must remain: %v", err)
	}
}

func TestCleanFileModeHonorsInclude(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "b.txt"), 200)
	rule := directoryRule(root)
	rule.DeleteMode = DeleteFiles
	rule.Include = []string{"*.tmp"}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 {
		t.Fatalf("unexpected freed bytes: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); err != nil {
		t.Fatalf("non-matching file must remain: %v", err)
	}
}

func TestScanThenCleanIntegration(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "keep", "secret.tmp"), 500)
	rule := directoryRule(root)
	rule.Exclude = []string{"**/keep/**"}

	scanner := NewScanner(policy)
	scan, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if scan.TotalBytes != 100 {
		t.Fatalf("scan should ignore excluded content: %+v", scan)
	}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 {
		t.Fatalf("clean should delete only scanned content: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, "a.tmp")); !os.IsNotExist(err) {
		t.Fatal("target file should be deleted")
	}
	if _, err := os.Stat(filepath.Join(root, "keep", "secret.tmp")); err != nil {
		t.Fatalf("excluded file must remain: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("rule root must remain: %v", err)
	}
}

func TestCleanFileRootRule(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	path := filepath.Join(t.TempDir(), "MEMORY.DMP")
	writeTestFile(t, path, 100)
	rule := directoryRule(path)
	rule.DeleteMode = DeleteFiles
	rule.Include = []string{"**/*"}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 || report.DeletedFiles != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("exact file rule target should be deleted")
	}
}

func TestCleanSkipsLockedFile(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	locked := filepath.Join(root, "locked.tmp")
	writeTestFile(t, locked, 100)
	ptr, err := windows.UTF16PtrFromString(locked)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Skipf("cannot create exclusive handle: %v", err)
	}
	defer windows.CloseHandle(handle)

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.SkippedCount == 0 || len(report.Skipped) == 0 {
		t.Fatalf("locked file should be reported as skipped: %+v", report)
	}
	if _, err := os.Stat(locked); err != nil {
		t.Fatalf("locked file must remain: %v", err)
	}
}

func TestCleanSkipsJunction(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	outsideFile := filepath.Join(outside, "outside.tmp")
	writeTestFile(t, outsideFile, 900)
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 {
		t.Fatalf("outside content was counted: %+v", report)
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside file must remain: %v", err)
	}
}

func TestCleanRejectsAdminRuleWithoutPrivilege(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	target := filepath.Join(root, "a.tmp")
	writeTestFile(t, target, 100)
	rule := directoryRule(root)
	rule.RequiresAdmin = true

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{IsAdmin: false})
	if err == nil {
		t.Fatal("expected error when no rule is cleanable")
	}
	if len(report.Errors) == 0 {
		t.Fatal("expected admin permission error in report")
	}
	if _, statErr := os.Stat(target); statErr != nil {
		t.Fatalf("file must remain: %v", statErr)
	}
}

func TestCleanRecycleBinWithInjectedFakes(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	rule := Rule{
		ID: "system.recyclebin", Category: "system", Name: "回收站",
		Action: ActionEmptyRecycleBin, Risk: RiskLow, Enabled: true,
	}
	cleaner := NewCleaner(policy, nil)
	queryCalls := 0
	emptyCalled := false
	cleaner.recycleInfo = func() (RecycleBinInfo, error) {
		queryCalls++
		if queryCalls == 1 {
			return RecycleBinInfo{Bytes: 1000, Items: 2}, nil
		}
		return RecycleBinInfo{}, nil
	}
	cleaner.emptyRecycle = func() error {
		emptyCalled = true
		return nil
	}
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"system.recyclebin"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !emptyCalled || report.FreedBytes != 1000 || report.DeletedEntries != 1 {
		t.Fatalf("unexpected recycle report: %+v (called=%v)", report, emptyCalled)
	}
}

func TestCleanSkipsGloballyExcludedRuleRoot(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	target := filepath.Join(root, "a.tmp")
	writeTestFile(t, target, 100)

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{
		Exclusions: []string{root},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 0 || report.DeletedFiles != 0 {
		t.Fatalf("excluded rule root must not be cleaned: %+v", report)
	}
	if report.SkippedCount == 0 || len(report.Skipped) == 0 {
		t.Fatalf("excluded rule root should be reported: %+v", report)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("file under excluded root must remain: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("excluded rule root must remain: %v", err)
	}
}

func TestCleanSkipsGloballyExcludedRuleRootWithTrailingSeparator(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	target := filepath.Join(root, "a.tmp")
	writeTestFile(t, target, 100)

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{
		Exclusions: []string{root + string(filepath.Separator)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 0 || report.DeletedFiles != 0 {
		t.Fatalf("excluded rule root with trailing separator must not be cleaned: %+v", report)
	}
	if report.SkippedCount == 0 {
		t.Fatalf("excluded rule root should be reported: %+v", report)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("file under excluded root must remain: %v", err)
	}
}

func TestCleanSkipsRuleRootUnderExcludedAncestor(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "cache")
	target := filepath.Join(root, "a.tmp")
	writeTestFile(t, target, 100)

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{
		Exclusions: []string{parent + string(filepath.Separator)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 0 || report.DeletedFiles != 0 {
		t.Fatalf("rule root under excluded ancestor must not be cleaned: %+v", report)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("file under excluded ancestor must remain: %v", err)
	}
}

func TestCleanSkipsRuleExcludedRuleRoot(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	target := filepath.Join(root, "a.tmp")
	writeTestFile(t, target, 100)
	rule := directoryRule(root)
	rule.Exclude = []string{root}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 0 || report.DeletedFiles != 0 {
		t.Fatalf("rule-excluded root must not be cleaned: %+v", report)
	}
	if report.SkippedCount == 0 {
		t.Fatalf("rule-excluded root should be reported: %+v", report)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("file under rule-excluded root must remain: %v", err)
	}
}

func TestCleanSkipsGloballyExcludedFileRoot(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	path := filepath.Join(t.TempDir(), "MEMORY.DMP")
	writeTestFile(t, path, 100)
	rule := directoryRule(path)
	rule.DeleteMode = DeleteFiles
	rule.Include = []string{"**/*"}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{
		Exclusions: []string{path},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 0 || report.DeletedFiles != 0 {
		t.Fatalf("excluded exact-file target must not be cleaned: %+v", report)
	}
	if report.SkippedCount == 0 {
		t.Fatalf("excluded exact-file target should be reported: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("excluded exact-file target must remain: %v", err)
	}
}

func TestCleanFailsClosedOnReparseQueryError(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	inside := filepath.Join(sub, "inner.tmp")
	writeTestFile(t, inside, 100)
	writeTestFile(t, filepath.Join(root, "top.tmp"), 50)

	cleaner := NewCleaner(policy, nil)
	cleaner.isReparse = func(path string) (bool, error) {
		if path == sub {
			return false, errors.New("模拟属性查询失败")
		}
		return safety.IsReparsePoint(path)
	}
	report, err := cleaner.Clean(context.Background(), []Rule{directoryRule(root)}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 50 || report.DeletedFiles != 1 {
		t.Fatalf("unqueryable subdirectory must not be descended: %+v", report)
	}
	if report.SkippedCount == 0 {
		t.Fatalf("unqueryable subdirectory should be reported: %+v", report)
	}
	if _, err := os.Stat(inside); err != nil {
		t.Fatalf("content of unqueryable subdirectory must remain: %v", err)
	}
	if _, err := os.Stat(sub); err != nil {
		t.Fatalf("unqueryable subdirectory must remain: %v", err)
	}
}

func TestCleanIgnoresNonEmptyDirectoryRemoval(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	keepDir := filepath.Join(root, "keep")
	writeTestFile(t, filepath.Join(keepDir, "secret.tmp"), 500)
	rule := directoryRule(root)
	rule.Exclude = []string{"**/keep/**"}

	cleaner := NewCleaner(policy, nil)
	report, err := cleaner.Clean(context.Background(), []Rule{rule}, []string{"test.rule"}, CleanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.FreedBytes != 100 {
		t.Fatalf("unexpected freed bytes: %+v", report)
	}
	if report.SkippedCount != 0 {
		t.Fatalf("non-empty directory removal must not be reported as skipped: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(keepDir, "secret.tmp")); err != nil {
		t.Fatalf("excluded file must remain: %v", err)
	}
}
