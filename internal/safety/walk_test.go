package safety

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWalkFilesSkipsExclusions(t *testing.T) {
	p := newTestPolicy(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "keep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"a.txt", "keep/b.txt"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	stats, err := WalkFiles(context.Background(), root, p, []string{filepath.Join(root, "keep")}, func(path string, info os.FileInfo) error {
		seen = append(seen, filepath.Base(path))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Scanned != 1 || len(seen) != 1 || seen[0] != "a.txt" {
		t.Fatalf("unexpected walk result: stats=%+v seen=%v", stats, seen)
	}
}

func TestWalkFilesSkipsExclusionsWithTrailingSeparator(t *testing.T) {
	p := newTestPolicy(t)
	root := t.TempDir()
	keep := filepath.Join(root, "keep")
	if err := os.MkdirAll(keep, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"a.txt", "keep/b.txt"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	stats, err := WalkFiles(context.Background(), root, p, []string{keep + string(filepath.Separator)}, func(path string, info os.FileInfo) error {
		seen = append(seen, filepath.Base(path))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Scanned != 1 || len(seen) != 1 || seen[0] != "a.txt" {
		t.Fatalf("unexpected walk result: stats=%+v seen=%v", stats, seen)
	}
}

func TestWalkFilesRefusesExcludedRoot(t *testing.T) {
	p := newTestPolicy(t)
	root := t.TempDir()
	excluded := filepath.Join(root, "cache")
	if err := os.MkdirAll(excluded, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(excluded, "a.tmp"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := 0
	stats, err := WalkFiles(context.Background(), excluded, p, []string{excluded + string(filepath.Separator)}, func(string, os.FileInfo) error {
		calls++
		return nil
	})
	if err == nil {
		t.Fatal("excluded walk root must be refused")
	}
	if stats.Scanned != 0 || calls != 0 {
		t.Fatalf("excluded root was walked: stats=%+v calls=%d", stats, calls)
	}
}

func TestWalkFilesRefusesRootUnderExcludedAncestor(t *testing.T) {
	p := newTestPolicy(t)
	parent := t.TempDir()
	excluded := filepath.Join(parent, "cache")
	root := filepath.Join(excluded, "sub")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	stats, err := WalkFiles(context.Background(), root, p, []string{excluded + string(filepath.Separator)}, func(string, os.FileInfo) error {
		t.Fatal("callback must not run under an excluded ancestor")
		return nil
	})
	if err == nil {
		t.Fatal("root under an excluded ancestor must be refused")
	}
	if stats.Scanned != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestWalkFilesRejectsJunctionRoot(t *testing.T) {
	p := newTestPolicy(t)
	root := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}
	stats, err := WalkFiles(context.Background(), link, p, nil, func(string, os.FileInfo) error {
		t.Fatal("callback must not be invoked for a junction root")
		return nil
	})
	if err == nil {
		t.Fatal("junction root must be rejected")
	}
	if stats.Scanned != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
