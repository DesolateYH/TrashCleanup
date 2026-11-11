package maintenance

import (
	"context"
	"testing"
	"time"
)

type stubRunner struct{}

func (stubRunner) Run(context.Context, Command) (CommandOutput, error) {
	return CommandOutput{}, nil
}

func TestDefaultPathsUsesEnvVars(t *testing.T) {
	t.Setenv("USERPROFILE", `C:\Users\Test`)
	t.Setenv("APPDATA", `C:\Users\Test\AppData\Roaming`)
	t.Setenv("LOCALAPPDATA", `C:\Users\Test\AppData\Local`)
	t.Setenv("ProgramData", `D:\ProgramData`)
	t.Setenv("WINDIR", `D:\Windows`)
	t.Setenv("SystemDrive", "D:")

	p := DefaultPaths()
	if p.UserProfile != `C:\Users\Test` {
		t.Fatalf("UserProfile = %q", p.UserProfile)
	}
	if p.AppData != `C:\Users\Test\AppData\Roaming` {
		t.Fatalf("AppData = %q", p.AppData)
	}
	if p.LocalAppData != `C:\Users\Test\AppData\Local` {
		t.Fatalf("LocalAppData = %q", p.LocalAppData)
	}
	if p.ProgramData != `D:\ProgramData` {
		t.Fatalf("ProgramData = %q", p.ProgramData)
	}
	if p.WindowsDir != `D:\Windows` {
		t.Fatalf("WindowsDir = %q", p.WindowsDir)
	}
	if p.SystemDrive != "D:" {
		t.Fatalf("SystemDrive = %q", p.SystemDrive)
	}
}

func TestDefaultPathsFallsBackWhenEnvMissing(t *testing.T) {
	t.Setenv("USERPROFILE", "")
	t.Setenv("APPDATA", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("ProgramData", "")
	t.Setenv("WINDIR", "")
	t.Setenv("SystemDrive", "")

	p := DefaultPaths()
	if p.SystemDrive != "C:" {
		t.Fatalf("SystemDrive fallback = %q, want %q", p.SystemDrive, "C:")
	}
	if p.WindowsDir != `C:\Windows` {
		t.Fatalf("WindowsDir fallback = %q, want %q", p.WindowsDir, `C:\Windows`)
	}
	if p.ProgramData != `C:\ProgramData` {
		t.Fatalf("ProgramData fallback = %q, want %q", p.ProgramData, `C:\ProgramData`)
	}
	// UserProfile derives from os.UserHomeDir (empty here) then SystemDrive.
	// AppData/LocalAppData derive from UserProfile. Assert non-empty only.
	if p.UserProfile == "" || p.AppData == "" || p.LocalAppData == "" {
		t.Fatalf("profile paths must not be empty: %+v", p)
	}
}

func TestNewEnvWiresFieldsAndDefaults(t *testing.T) {
	paths := Paths{UserProfile: "u", SystemDrive: "C:"}
	env := NewEnv(nil, nil, stubRunner{}, nil, paths, true)

	if env.Paths != paths {
		t.Fatalf("Paths not wired: %+v", env.Paths)
	}
	if !env.IsAdmin {
		t.Fatal("IsAdmin not wired")
	}
	if env.Runner == nil {
		t.Fatal("Runner not wired")
	}
	if env.Policy != nil || env.Logger != nil || env.Backups != nil {
		t.Fatal("nil dependencies must remain nil")
	}
	if env.Registry == nil {
		t.Fatal("Registry must default to the Windows registry implementation")
	}
	if env.VolumeCaches == nil {
		t.Fatal("VolumeCaches must default to the Windows registry store")
	}
	if env.RemoveRestorePoint == nil {
		t.Fatal("RemoveRestorePoint must default to winutil.RemoveRestorePoint")
	}
	if env.MsiProductState == nil {
		t.Fatal("MsiProductState must default to winutil.MsiProductInstalled")
	}
	if env.Now == nil {
		t.Fatal("Now must be set")
	}
	before := time.Now().Add(-time.Minute)
	after := time.Now().Add(time.Minute)
	now := env.Now()
	if now.Before(before) || now.After(after) {
		t.Fatalf("Now must return current time, got %v", now)
	}
}
