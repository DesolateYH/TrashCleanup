package safety

import (
	"context"
	"os"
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
