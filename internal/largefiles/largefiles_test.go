package largefiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"trashcleanup/internal/safety"
)

func newLargeTestPolicy(t *testing.T) *safety.Policy {
	t.Helper()
	root := t.TempDir()
	t.Setenv("WINDIR", filepath.Join(root, "Windows"))
	t.Setenv("ProgramFiles", filepath.Join(root, "Program Files"))
	t.Setenv("ProgramFiles(x86)", filepath.Join(root, "Program Files (x86)"))
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))
	t.Setenv("APPDATA", filepath.Join(root, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "AppData", "Local"))
	t.Setenv("USERPROFILE", filepath.Join(root, "User"))
	return safety.NewPolicy()
}

func writeSizedFile(t *testing.T, path string, size int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}

func TestScanFindsFilesAboveThreshold(t *testing.T) {
	policy := newLargeTestPolicy(t)
	root := t.TempDir()
	big := filepath.Join(root, "big.bin")
	writeSizedFile(t, big, 2*1024*1024)
	writeSizedFile(t, filepath.Join(root, "small.bin"), 512*1024)
	writeSizedFile(t, filepath.Join(root, "tiny.txt"), 10)

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, ThresholdBytes: 1024 * 1024, MaxResults: 10,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != big {
		t.Fatalf("unexpected files: %+v", result.Files)
	}
	if result.TotalBytes != 2*1024*1024 || result.ScannedFiles != 3 {
		t.Fatalf("unexpected totals: %+v", result)
	}
}

func TestScanRespectsMaxResultsAndSorts(t *testing.T) {
	policy := newLargeTestPolicy(t)
	root := t.TempDir()
	writeSizedFile(t, filepath.Join(root, "a.bin"), 3*1024*1024)
	writeSizedFile(t, filepath.Join(root, "b.bin"), 2*1024*1024)
	writeSizedFile(t, filepath.Join(root, "c.bin"), 1*1024*1024)

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, ThresholdBytes: 512 * 1024, MaxResults: 2,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 2 || result.Files[0].Bytes != 3*1024*1024 || result.Files[1].Bytes != 2*1024*1024 {
		t.Fatalf("unexpected result: %+v", result.Files)
	}
}

func TestScanAppliesExclusions(t *testing.T) {
	policy := newLargeTestPolicy(t)
	root := t.TempDir()
	excluded := filepath.Join(root, "skip.bin")
	writeSizedFile(t, excluded, 2*1024*1024)
	writeSizedFile(t, filepath.Join(root, "keep.bin"), 2*1024*1024)

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, ThresholdBytes: 1024 * 1024, MaxResults: 10,
		Exclusions: []string{excluded},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != filepath.Join(root, "keep.bin") {
		t.Fatalf("exclusion not applied: %+v", result.Files)
	}
}

func TestScanReportsCancellation(t *testing.T) {
	policy := newLargeTestPolicy(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := Scan(ctx, policy, Options{Roots: []string{t.TempDir()}, ThresholdBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Canceled {
		t.Fatal("expected canceled result")
	}
}
