package cleaner

import (
	"os"
	"path/filepath"
	"testing"

	"trashcleanup/internal/safety"
)

func newCleanerTestPolicy(t *testing.T) *safety.Policy {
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

func writeTestFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, size)
	for i := range data {
		data[i] = 'x'
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
