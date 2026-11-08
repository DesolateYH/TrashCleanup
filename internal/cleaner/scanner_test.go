package cleaner

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
)

func directoryRule(root string) Rule {
	return Rule{
		ID: "test.rule", Category: "system", Name: "测试", Description: "测试规则",
		Action: ActionDelete, Paths: []string{root}, Include: []string{"**/*"},
		Exclude: []string{}, DeleteMode: DeleteContents, Risk: RiskLow, Enabled: true,
	}
}

func TestScanAggregatesSizes(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "sub", "b.tmp"), 200)

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{directoryRule(root)}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 300 || result.TotalFiles != 2 {
		t.Fatalf("total = %d bytes / %d files, want 300 / 2", result.TotalBytes, result.TotalFiles)
	}
	if len(result.Categories) != 1 || result.Categories[0].ID != "system" {
		t.Fatalf("unexpected categories: %+v", result.Categories)
	}
	rr := result.Categories[0].Rules[0]
	if !rr.Available || rr.Bytes != 300 || rr.Files != 2 {
		t.Fatalf("unexpected rule result: %+v", rr)
	}
	if len(rr.Entries) != 1 || rr.Entries[0].Path != root {
		t.Fatalf("unexpected entries: %+v", rr.Entries)
	}
}

func TestScanAppliesRuleExclusions(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "keep", "secret.tmp"), 500)
	rule := directoryRule(root)
	rule.Exclude = []string{"**/keep/**"}

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 100 || result.TotalFiles != 1 {
		t.Fatalf("exclusions not applied: %d bytes / %d files", result.TotalBytes, result.TotalFiles)
	}
}

func TestScanSkipsGloballyExcludedRuleRootWithTrailingSeparator(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{directoryRule(root)}, ScanOptions{
		Exclusions: []string{root + string(filepath.Separator)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 0 || result.TotalFiles != 0 {
		t.Fatalf("excluded rule root must not be scanned: %+v", result)
	}
	rr := result.Categories[0].Rules[0]
	if rr.Skipped != 1 {
		t.Fatalf("excluded rule root should be counted as skipped: %+v", rr)
	}
}

func TestScanSkipsRuleRootUnderExcludedAncestor(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "cache")
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{directoryRule(root)}, ScanOptions{
		Exclusions: []string{parent + string(filepath.Separator)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 0 || result.TotalFiles != 0 {
		t.Fatalf("rule root under excluded ancestor must not be scanned: %+v", result)
	}
}

func TestScanSkipsRuleExcludedRuleRoot(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	rule := directoryRule(root)
	rule.Exclude = []string{root + string(filepath.Separator)}

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 0 || result.TotalFiles != 0 {
		t.Fatalf("rule-excluded root must not be scanned: %+v", result)
	}
	rr := result.Categories[0].Rules[0]
	if rr.Skipped != 1 {
		t.Fatalf("rule-excluded root should be counted as skipped: %+v", rr)
	}
}

func TestScanFileModeInclude(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(root, "b.txt"), 200)
	rule := directoryRule(root)
	rule.DeleteMode = DeleteFiles
	rule.Include = []string{"*.tmp"}

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 100 || result.TotalFiles != 1 {
		t.Fatalf("include filter not applied: %d bytes / %d files", result.TotalBytes, result.TotalFiles)
	}
}

func TestScanSkipsJunction(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	writeTestFile(t, filepath.Join(outside, "outside.tmp"), 900)
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{directoryRule(root)}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.TotalBytes != 100 {
		t.Fatalf("junction target was counted: %d bytes", result.TotalBytes)
	}
}

func TestScanMarksAdminRuleUnavailable(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	rule := directoryRule(t.TempDir())
	rule.RequiresAdmin = true

	scanner := NewScanner(policy)
	result, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{IsAdmin: false}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rr := result.Categories[0].Rules[0]
	if rr.Available || rr.UnavailableReason != "requires_admin" {
		t.Fatalf("admin rule should be unavailable: %+v", rr)
	}
}

func TestScanRecycleBinUsesInjectedQuery(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	rule := Rule{
		ID: "system.recyclebin", Category: "system", Name: "回收站",
		Action: ActionEmptyRecycleBin, Risk: RiskLow, Enabled: true,
	}
	scanner := NewScanner(policy)
	scanner.recycleInfo = func() (RecycleBinInfo, error) {
		return RecycleBinInfo{Bytes: 4096, Items: 3}, nil
	}
	result, err := scanner.Scan(context.Background(), []Rule{rule}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rr := result.Categories[0].Rules[0]
	if rr.Bytes != 4096 || rr.Files != 3 || len(rr.Entries) != 1 {
		t.Fatalf("unexpected recycle bin result: %+v", rr)
	}
}

func TestScanReportsCancellation(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	scanner := NewScanner(policy)
	result, err := scanner.Scan(ctx, []Rule{directoryRule(t.TempDir())}, ScanOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Canceled {
		t.Fatal("expected canceled result")
	}
}

func TestScanReportsProgress(t *testing.T) {
	policy := newCleanerTestPolicy(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.tmp"), 100)
	var got chan Progress = make(chan Progress, 10)
	scanner := NewScanner(policy)
	_, err := scanner.Scan(context.Background(), []Rule{directoryRule(root)}, ScanOptions{}, func(p Progress) {
		select {
		case got <- p:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-got:
		if p.RuleID != "test.rule" {
			t.Fatalf("unexpected progress: %+v", p)
		}
	default:
		t.Fatal("no progress callback")
	}
}
