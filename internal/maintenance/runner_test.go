package maintenance

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunnerTimeout(t *testing.T) {
	runner := NewExecRunner()
	_, err := runner.Run(context.Background(), Command{
		Exe: "ping.exe", Args: []string{"-n", "10", "127.0.0.1"}, Timeout: 100 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("timeout must return an error")
	}
}

func TestRunnerSuccess(t *testing.T) {
	runner := NewExecRunner()
	out, err := runner.Run(context.Background(), Command{
		Exe: "ping.exe", Args: []string{"-n", "1", "127.0.0.1"},
	})
	if err != nil {
		t.Fatalf("ping must succeed: %v", err)
	}
	if out.Stdout == "" {
		t.Fatal("expected non-empty stdout")
	}
	if out.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0", out.ExitCode)
	}
}

func TestRunnerExitCode(t *testing.T) {
	runner := NewExecRunner()
	out, err := runner.Run(context.Background(), Command{
		Exe: "cmd.exe", Args: []string{"/d", "/c", "exit", "7"},
	})
	if err == nil {
		t.Fatal("non-zero exit must return an error")
	}
	if out.ExitCode != 7 {
		t.Fatalf("ExitCode = %d, want 7", out.ExitCode)
	}
}

// TestRunnerTimeoutTerminatesDescendants verifies that a timeout terminates
// the whole process tree, not just the direct child. The direct child launches
// a descendant that would write a marker after a short delay and then stays
// alive. On timeout the entire job must be killed before the descendant can
// write the marker.
func TestRunnerTimeoutTerminatesDescendants(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "done.txt")

	// The descendant sleeps ~1s (ping -n 2) and then writes the marker.
	child := filepath.Join(dir, "child.cmd")
	if err := os.WriteFile(child, []byte(
		"@echo off\r\nping -n 2 127.0.0.1 > nul\r\necho done > \"%~dp0done.txt\"\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The direct child launches the descendant in the background and then
	// stays alive (~29s) so the timeout, not normal exit, ends the run.
	parent := filepath.Join(dir, "parent.cmd")
	if err := os.WriteFile(parent, []byte(
		"@echo off\r\nstart \"\" /b \"%~dp0child.cmd\"\r\nping -n 30 127.0.0.1 > nul\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runner := NewExecRunner()
	_, err := runner.Run(context.Background(), Command{
		Exe: "cmd.exe", Args: []string{"/d", "/c", parent}, Timeout: 500 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("timeout must return an error")
	}

	// Give an escaped descendant ample time to write the marker; it must have
	// been killed together with the tree.
	time.Sleep(3 * time.Second)
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("descendant survived the timeout and wrote %s", marker)
	}
}
