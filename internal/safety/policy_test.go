package safety

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func newTestPolicy(t *testing.T) *Policy {
	t.Helper()
	root := t.TempDir()
	t.Setenv("WINDIR", filepath.Join(root, "Windows"))
	t.Setenv("ProgramFiles", filepath.Join(root, "Program Files"))
	t.Setenv("ProgramFiles(x86)", filepath.Join(root, "Program Files (x86)"))
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))
	t.Setenv("APPDATA", filepath.Join(root, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "AppData", "Local"))
	t.Setenv("USERPROFILE", filepath.Join(root, "User"))
	return NewPolicy()
}

func TestCustomRuleRejectsProtectedTrees(t *testing.T) {
	p := newTestPolicy(t)
	winTemp := filepath.Join(os.Getenv("WINDIR"), "Temp")
	if err := p.ValidateRuleRoot(winTemp, false); err == nil {
		t.Fatal("custom rule inside Windows must be rejected")
	}
	if err := p.ValidateRuleRoot(winTemp, true); err != nil {
		t.Fatalf("builtin rule inside Windows\\Temp should be allowed: %v", err)
	}
}

func TestCustomRuleRejectsProtectedExactButAllowsChildren(t *testing.T) {
	p := newTestPolicy(t)
	downloads := filepath.Join(os.Getenv("USERPROFILE"), "Downloads")
	if err := p.ValidateRuleRoot(downloads, false); err == nil {
		t.Fatal("Downloads itself must be rejected")
	}
	if err := p.ValidateRuleRoot(filepath.Join(downloads, "cache"), false); err != nil {
		t.Fatalf("Downloads subdirectory should be allowed: %v", err)
	}
}

func TestDriveRootRejected(t *testing.T) {
	p := newTestPolicy(t)
	if err := p.ValidateRuleRoot(`C:\`, true); err == nil {
		t.Fatal("drive root must be rejected")
	}
}

func TestNeverDeleteProtection(t *testing.T) {
	p := newTestPolicy(t)
	system32 := filepath.Join(os.Getenv("WINDIR"), "System32")
	if err := p.ValidateRuleRoot(system32, true); err == nil {
		t.Fatal("System32 must be rejected even for builtin rules")
	}
	root := t.TempDir()
	target := filepath.Join(root, "a")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := p.ValidateDeleteTarget(target, root); err != nil {
		t.Fatalf("normal target should pass: %v", err)
	}
	if err := p.ValidateDeleteTarget(filepath.Join(root, "missing"), root); err == nil {
		t.Fatal("target whose attributes cannot be read must fail closed")
	}
	if err := p.ValidateDeleteTarget(root, root); err == nil {
		t.Fatal("rule root itself must be rejected")
	}
	if err := p.ValidateDeleteTarget(filepath.Join(t.TempDir(), "outside"), root); err == nil {
		t.Fatal("target outside root must be rejected")
	}
}

func TestValidateStandaloneFileRejectsSystemPath(t *testing.T) {
	p := newTestPolicy(t)
	systemFile := filepath.Join(os.Getenv("WINDIR"), "Temp", "x.txt")
	if err := p.ValidateStandaloneFile(systemFile); err == nil {
		t.Fatal("file under Windows must be rejected")
	}
	userFile := filepath.Join(t.TempDir(), "movie.mp4")
	if err := os.WriteFile(userFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := p.ValidateStandaloneFile(userFile); err != nil {
		t.Fatalf("user file should be allowed: %v", err)
	}
}

func TestValidateExactTargetAllowsTrustedSystemFile(t *testing.T) {
	p := newTestPolicy(t)
	dump := filepath.Join(os.Getenv("WINDIR"), "MEMORY.DMP")
	if err := p.ValidateExactTarget(dump); err != nil {
		t.Fatalf("trusted system file should be allowed: %v", err)
	}
	blocked := filepath.Join(os.Getenv("WINDIR"), "System32", "config")
	if err := p.ValidateExactTarget(blocked); err == nil {
		t.Fatal("never-delete path must be rejected")
	}
}

func TestWin32TrailingDotAndSpaceAliasesRejected(t *testing.T) {
	p := newTestPolicy(t)
	real := filepath.Join(t.TempDir(), "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{real + ".", real + " "} {
		if resolved, err := CanonicalPath(alias); err == nil {
			t.Fatalf("CanonicalPath(%q) must reject a Win32 alias, got %q", alias, resolved)
		}
		if err := p.ValidateRuleRoot(alias, false); err == nil {
			t.Fatalf("ValidateRuleRoot(%q) must reject a Win32 alias", alias)
		}
	}
	// A trailing-dot component in the middle of the path is equally an alias.
	if _, err := CanonicalPath(filepath.Join(real+".", "child")); err == nil {
		t.Fatal("CanonicalPath must reject an intermediate Win32 alias component")
	}
}

func TestJunctionIsDetectedAndRejected(t *testing.T) {
	p := newTestPolicy(t)
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}
	isReparse, err := IsReparsePoint(link)
	if err != nil || !isReparse {
		t.Fatalf("junction not detected: reparse=%v err=%v", isReparse, err)
	}
	if err := p.ValidateRuleRoot(link, false); err == nil {
		t.Fatal("junction root must be rejected")
	}
	if err := p.ValidateDeleteTarget(link, root); err == nil {
		t.Fatal("junction delete target must be rejected")
	}
}

func TestExtendedPrefixPathsRejected(t *testing.T) {
	p := newTestPolicy(t)
	winTemp := filepath.Join(os.Getenv("WINDIR"), "Temp")
	for _, prefixed := range []string{`\\?\` + winTemp, `\\.\` + winTemp} {
		if err := p.ValidateRuleRoot(prefixed, false); err == nil {
			t.Fatalf("extended/device prefix path %q must be rejected", prefixed)
		}
	}
	if err := p.ValidateStandaloneFile(`\\?\` + filepath.Join(winTemp, "x.txt")); err == nil {
		t.Fatal("extended-prefix file under Windows must be rejected")
	}
}

func TestForwardSlashNamespacePrefixesRejected(t *testing.T) {
	p := newTestPolicy(t)
	win := os.Getenv("WINDIR")
	winTemp := filepath.Join(win, "Temp")
	for _, prefix := range []string{"//?/", "//./"} {
		target := prefix + filepath.ToSlash(win) + "/System32"
		if err := p.ValidateRuleRoot(target, true); err == nil {
			t.Fatalf("forward-slash namespace rule root %q must be rejected", target)
		}
		file := prefix + filepath.ToSlash(winTemp) + "/x.txt"
		if err := p.ValidateStandaloneFile(file); err == nil {
			t.Fatalf("forward-slash namespace file %q must be rejected", file)
		}
	}
	if _, err := HasReparseComponent(`\\?\Volume{12345678-1234-1234-1234-123456789012}\Windows`); err == nil {
		t.Fatal("volume GUID namespace must be rejected")
	}
	if _, err := CanonicalPath(`\\.\PhysicalDrive0`); err == nil {
		t.Fatal("device namespace must be rejected")
	}
}

func TestEnvExpansionInValidateRuleRoot(t *testing.T) {
	p := newTestPolicy(t)
	if err := p.ValidateRuleRoot(`%WINDIR%\System32`, true); err == nil {
		t.Fatal("environment-expanded protected path must be rejected")
	}
	if err := p.ValidateRuleRoot(`%WINDIR%\Temp`, true); err != nil {
		t.Fatalf("environment-expanded builtin temp path should be allowed: %v", err)
	}
}

func TestJunctionedAncestorRejected(t *testing.T) {
	p := newTestPolicy(t)
	fakeWin := os.Getenv("WINDIR")
	if err := os.MkdirAll(filepath.Join(fakeWin, "Temp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeWin, "Temp", "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	link := filepath.Join(root, "winlink")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, fakeWin).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v (%s)", err, string(out))
	}
	child := filepath.Join(link, "Temp")
	if err := p.ValidateRuleRoot(child, true); err == nil {
		t.Fatal("rule root through junctioned ancestor must be rejected")
	}
	if err := p.ValidateStandaloneFile(filepath.Join(child, "x.txt")); err == nil {
		t.Fatal("standalone file through junctioned ancestor must be rejected")
	}
	if err := p.ValidateExactTarget(filepath.Join(child, "x.txt")); err == nil {
		t.Fatal("exact target through junctioned ancestor must be rejected")
	}
}

func shortPathName(t *testing.T, path string) string {
	t.Helper()
	long, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	size := uint32(windows.MAX_PATH)
	for {
		buf := make([]uint16, size)
		n, err := windows.GetShortPathName(long, &buf[0], uint32(len(buf)))
		if err != nil {
			t.Skipf("8.3 short names unavailable: %v", err)
		}
		if n < uint32(len(buf)) {
			return windows.UTF16ToString(buf[:n])
		}
		size = n + 1
	}
}

func TestCanonicalPathResolvesRealShortNameComponent(t *testing.T) {
	dir := t.TempDir()
	if !shortNamePattern.MatchString(dir) {
		t.Skip("no 8.3 short name in the temp path on this volume")
	}
	resolved, err := CanonicalPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if shortNamePattern.MatchString(resolved) {
		t.Fatalf("CanonicalPath did not resolve the short name: %q -> %q", dir, resolved)
	}
	before, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(resolved)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatalf("resolved path %q does not refer to %q", resolved, dir)
	}
}

func TestShortNamePathResolvesToProtectedTree(t *testing.T) {
	base := t.TempDir()
	win := filepath.Join(base, "WindowsLongDirectoryName")
	if err := os.MkdirAll(win, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WINDIR", win)
	t.Setenv("ProgramFiles", filepath.Join(base, "Program Files"))
	t.Setenv("ProgramFiles(x86)", filepath.Join(base, "Program Files (x86)"))
	t.Setenv("ProgramData", filepath.Join(base, "ProgramData"))
	t.Setenv("APPDATA", filepath.Join(base, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(base, "AppData", "Local"))
	t.Setenv("USERPROFILE", filepath.Join(base, "User"))
	p := NewPolicy()

	short := shortPathName(t, win)
	if strings.EqualFold(short, win) || !strings.Contains(short, "~") {
		t.Skip("8.3 short names are disabled on this volume")
	}
	target := filepath.Join(short, "System32")
	if err := p.ValidateRuleRoot(target, true); err == nil {
		t.Fatalf("8.3 short-name path %q to protected tree must be rejected", target)
	}
}
