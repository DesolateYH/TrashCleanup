package safety

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
	if err := p.ValidateDeleteTarget(filepath.Join(root, "a"), root); err != nil {
		t.Fatalf("normal target should pass: %v", err)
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
}
