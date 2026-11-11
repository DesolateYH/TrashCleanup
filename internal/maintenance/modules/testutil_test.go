package modules

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"trashcleanup/internal/maintenance"
)

func TestFakeRunnerRecordsCommandsAndInvokesHook(t *testing.T) {
	calls := 0
	runner := &FakeRunner{
		Output: maintenance.CommandOutput{Stdout: "ok"},
		OnRun:  func() { calls++ },
	}
	cmd := maintenance.Command{Exe: "sc.exe", Args: []string{"stop", "FontCache"}}
	out, err := runner.Run(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	if out.Stdout != "ok" {
		t.Fatalf("unexpected output: %+v", out)
	}
	if calls != 1 {
		t.Fatalf("expected one hook call, got %d", calls)
	}
	if runner.Last.Exe != "sc.exe" || len(runner.Runs) != 1 {
		t.Fatalf("runner did not record command: %+v", runner)
	}
}

func TestNewEnvWiresDependencies(t *testing.T) {
	runner := &FakeRunner{}
	env := NewEnv(t, runner)

	if env.Runner != runner {
		t.Fatal("runner not wired")
	}
	if !env.IsAdmin {
		t.Fatal("test env must be administrative")
	}
	if env.Backups == nil || env.VolumeCaches == nil || env.Logger == nil {
		t.Fatalf("missing dependencies: %+v", env)
	}
	for name, path := range map[string]string{
		"UserProfile":  env.Paths.UserProfile,
		"AppData":      env.Paths.AppData,
		"LocalAppData": env.Paths.LocalAppData,
		"ProgramData":  env.Paths.ProgramData,
		"WindowsDir":   env.Paths.WindowsDir,
	} {
		if path == "" {
			t.Fatalf("%s is empty", name)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s does not exist: %v", name, err)
		}
	}
	if env.Paths.SystemDrive == "" {
		t.Fatal("SystemDrive is empty")
	}

	paths := []string{filepath.Join(env.Paths.LocalAppData, "a"), filepath.Join(env.Paths.LocalAppData, "b")}
	recycled, err := env.Recycle(paths)
	if err != nil {
		t.Fatal(err)
	}
	if recycled != len(paths) {
		t.Fatalf("unexpected recycle count: %d", recycled)
	}
	calls := RecycleCalls()
	if len(calls) != 1 || len(calls[0]) != len(paths) {
		t.Fatalf("recycle call not recorded: %+v", calls)
	}
}

func TestFakeVolumeStoreRoundTrip(t *testing.T) {
	store := NewFakeVolumeStore()
	if err := store.Set("Previous Installations", 2); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("Temporary Setup Files", 0); err != nil {
		t.Fatal(err)
	}
	value, ok, err := store.Get("Previous Installations")
	if err != nil || !ok || value != 2 {
		t.Fatalf("unexpected get: %d %v %v", value, ok, err)
	}
	keys, err := store.Keys()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0] != "Previous Installations" || keys[1] != "Temporary Setup Files" {
		t.Fatalf("unexpected keys: %+v", keys)
	}
	if err := store.Delete("Previous Installations"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Get("Previous Installations"); err != nil || ok {
		t.Fatalf("delete failed: %v %v", ok, err)
	}
}
