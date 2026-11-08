package duplicates

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestScanReportsDeadlineExceeded(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	result, err := Scan(ctx, policy, Options{Roots: []string{t.TempDir()}, MinSizeBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Canceled {
		t.Fatal("expected canceled result for an expired deadline")
	}
}

func TestScanDedupesOverlappingRoots(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	writeDuplicateFile(t, filepath.Join(root, "a.txt"), "hello")
	writeDuplicateFile(t, filepath.Join(dir, "b.txt"), "hello")

	orders := []struct {
		name  string
		roots []string
	}{
		{"parent first", []string{root, root, dir}},
		{"child first", []string{dir, root, root}},
	}
	for _, order := range orders {
		t.Run(order.name, func(t *testing.T) {
			result, err := Scan(context.Background(), policy, Options{
				Roots: order.roots, MinSizeBytes: 1,
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if result.ScannedFiles != 2 {
				t.Fatalf("overlapping roots rescanned files: scanned %d, want 2", result.ScannedFiles)
			}
			if len(result.Groups) != 1 {
				t.Fatalf("got %d groups, want 1: %+v", len(result.Groups), result.Groups)
			}
			group := result.Groups[0]
			if len(group.Files) != 2 {
				t.Fatalf("got %d files in group, want 2: %+v", len(group.Files), group.Files)
			}
			seen := map[string]bool{}
			for _, file := range group.Files {
				if seen[file.Path] {
					t.Fatalf("duplicate path in group: %s", file.Path)
				}
				seen[file.Path] = true
			}
			if result.DuplicateBytes != 5 {
				t.Fatalf("duplicate bytes = %d, want 5", result.DuplicateBytes)
			}
		})
	}
}

func TestScanSharedPrefixDifferentTailNotGrouped(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	prefix := strings.Repeat("p", 64*1024)
	tailA := strings.Repeat("a", 64*1024)
	tailB := strings.Repeat("b", 64*1024)
	writeDuplicateFile(t, filepath.Join(root, "a.bin"), prefix+tailA)
	writeDuplicateFile(t, filepath.Join(root, "b.bin"), prefix+tailB)
	writeDuplicateFile(t, filepath.Join(root, "c.bin"), prefix+tailA)

	result, err := Scan(context.Background(), policy, Options{Roots: []string{root}, MinSizeBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(len(prefix) + len(tailA))
	if len(result.Groups) != 1 {
		t.Fatalf("got %d groups, want 1: %+v", len(result.Groups), result.Groups)
	}
	group := result.Groups[0]
	if group.Size != size || len(group.Files) != 2 {
		t.Fatalf("unexpected group: %+v", group)
	}
	if result.DuplicateBytes != size {
		t.Fatalf("duplicate bytes = %d, want %d", result.DuplicateBytes, size)
	}
	names := map[string]bool{}
	for _, file := range group.Files {
		names[filepath.Base(file.Path)] = true
	}
	if !names["a.bin"] || !names["c.bin"] || names["b.bin"] {
		t.Fatalf("grouped wrong files: %+v", group.Files)
	}
}

func TestScanThreeCopiesCountsWastedBytes(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	content := "triple-copy"
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeDuplicateFile(t, filepath.Join(root, name), content)
	}

	result, err := Scan(context.Background(), policy, Options{Roots: []string{root}, MinSizeBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(len(content))
	if len(result.Groups) != 1 {
		t.Fatalf("got %d groups, want 1: %+v", len(result.Groups), result.Groups)
	}
	group := result.Groups[0]
	if group.Size != size || len(group.Files) != 3 {
		t.Fatalf("unexpected group: %+v", group)
	}
	if result.DuplicateBytes != size*2 {
		t.Fatalf("duplicate bytes = %d, want %d", result.DuplicateBytes, size*2)
	}
}

func TestScanSortsGroupsByWastedSpace(t *testing.T) {
	policy := newDuplicatesTestPolicy(t)
	root := t.TempDir()
	// Group A wastes 10 bytes, B wastes 30, C wastes 40 (3 copies of 20).
	writeDuplicateFile(t, filepath.Join(root, "a1.txt"), strings.Repeat("a", 10))
	writeDuplicateFile(t, filepath.Join(root, "a2.txt"), strings.Repeat("a", 10))
	writeDuplicateFile(t, filepath.Join(root, "b1.txt"), strings.Repeat("b", 30))
	writeDuplicateFile(t, filepath.Join(root, "b2.txt"), strings.Repeat("b", 30))
	writeDuplicateFile(t, filepath.Join(root, "c1.txt"), strings.Repeat("c", 20))
	writeDuplicateFile(t, filepath.Join(root, "c2.txt"), strings.Repeat("c", 20))
	writeDuplicateFile(t, filepath.Join(root, "c3.txt"), strings.Repeat("c", 20))

	result, err := Scan(context.Background(), policy, Options{Roots: []string{root}, MinSizeBytes: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 3 {
		t.Fatalf("got %d groups, want 3: %+v", len(result.Groups), result.Groups)
	}
	wantSizes := []int64{20, 30, 10}
	wantFiles := []int{3, 2, 2}
	for i := range wantSizes {
		if result.Groups[i].Size != wantSizes[i] || len(result.Groups[i].Files) != wantFiles[i] {
			t.Fatalf("group %d = size %d files %d, want size %d files %d",
				i, result.Groups[i].Size, len(result.Groups[i].Files), wantSizes[i], wantFiles[i])
		}
	}
	if result.DuplicateBytes != 80 {
		t.Fatalf("duplicate bytes = %d, want 80", result.DuplicateBytes)
	}
}
