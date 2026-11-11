package winutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

// createTestShortcut writes a real .lnk file through the same WScript.Shell
// automation object used by ResolveShortcut. It returns an error instead of
// failing the test so callers can skip on machines without WScript.Shell.
func createTestShortcut(link, target string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cleanup, err := shortcutCOMInit()
	if err != nil {
		return err
	}
	defer cleanup()

	unknown, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return err
	}
	defer unknown.Release()

	shell, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer shell.Release()

	variant, err := oleutil.CallMethod(shell, "CreateShortcut", link)
	if err != nil {
		return err
	}
	defer variant.Clear()

	shortcut := variant.ToIDispatch()
	if shortcut == nil {
		return errors.New("CreateShortcut did not return an IDispatch")
	}
	if _, err := oleutil.PutProperty(shortcut, "TargetPath", target); err != nil {
		return err
	}
	_, err = oleutil.CallMethod(shortcut, "Save")
	return err
}

func TestResolveShortcutRejectsEmptyPath(t *testing.T) {
	if _, err := ResolveShortcut(""); err == nil {
		t.Fatal("empty path must be rejected")
	}
}

func TestResolveShortcutRejectsNonLnk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveShortcut(path); err == nil {
		t.Fatal("non-.lnk file must be rejected")
	}
}

func TestResolveShortcutRejectsMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.lnk")
	if _, err := ResolveShortcut(path); err == nil {
		t.Fatal("missing shortcut must be rejected")
	}
}

func TestResolveShortcutRejectsDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "folder.lnk")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveShortcut(path); err == nil {
		t.Fatal("directory must be rejected")
	}
}

func TestResolveShortcutReadsTargetPath(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target.exe")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link.lnk")
	if err := createTestShortcut(link, target); err != nil {
		t.Skipf("WScript.Shell unavailable: %v", err)
	}

	got, err := ResolveShortcut(link)
	if err != nil {
		t.Fatalf("resolve shortcut: %v", err)
	}
	gotInfo, err := os.Stat(got)
	if err != nil {
		t.Fatalf("stat resolved target %q: %v", got, err)
	}
	wantInfo, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat expected target %q: %v", target, err)
	}
	if !os.SameFile(gotInfo, wantInfo) {
		t.Fatalf("resolved target = %q, want file %q", got, target)
	}
}
