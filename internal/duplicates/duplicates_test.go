package duplicates

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"trashcleanup/internal/safety"
)

func newDuplicatesTestPolicy(t *testing.T) *safety.Policy {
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

func writeDuplicateFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanFindsDuplicateGroups(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	writeDuplicateFile(t, filepath.Join(root, "a.txt"), "hello")
	writeDuplicateFile(t, filepath.Join(root, "dir", "b.txt"), "hello")
	writeDuplicateFile(t, filepath.Join(root, "c.txt"), "world")
	writeDuplicateFile(t, filepath.Join(root, "d.txt"), "hello world")

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, MinSizeBytes: 1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 1 {
		t.Fatalf("got %d groups, want 1: %+v", len(result.Groups), result.Groups)
	}
	group := result.Groups[0]
	if group.Size != 5 || len(group.Files) != 2 || result.DuplicateBytes != 5 {
		t.Fatalf("unexpected group: %+v (duplicate bytes %d)", group, result.DuplicateBytes)
	}
}

func TestScanSameSizeDifferentContentNotGrouped(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	writeDuplicateFile(t, filepath.Join(root, "a.bin"), "aaaa")
	writeDuplicateFile(t, filepath.Join(root, "b.bin"), "bbbb")

	result, err := Scan(context.Background(), policy, Options{Roots: []string{root}, MinSizeBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 0 {
		t.Fatalf("different content was grouped: %+v", result.Groups)
	}
}

func TestScanRespectsMinSize(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	writeDuplicateFile(t, filepath.Join(root, "a.txt"), "small")
	writeDuplicateFile(t, filepath.Join(root, "b.txt"), "small")

	result, err := Scan(context.Background(), policy, Options{Roots: []string{root}, MinSizeBytes: 100}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 0 {
		t.Fatalf("small files should be ignored: %+v", result.Groups)
	}
}

func TestScanAppliesExclusions(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	dir := filepath.Join(root, "skip")
	writeDuplicateFile(t, filepath.Join(dir, "a.txt"), "hello")
	writeDuplicateFile(t, filepath.Join(dir, "b.txt"), "hello")

	result, err := Scan(context.Background(), policy, Options{
		Roots: []string{root}, MinSizeBytes: 1, Exclusions: []string{dir},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 0 {
		t.Fatalf("excluded directory was scanned: %+v", result.Groups)
	}
}

func TestScanReportsCancellation(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := Scan(ctx, policy, Options{Roots: []string{t.TempDir()}, MinSizeBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Canceled {
		t.Fatal("expected canceled result")
	}
}
