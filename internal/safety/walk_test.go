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
