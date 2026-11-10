package maintenance

import (
	"context"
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
