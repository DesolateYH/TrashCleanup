package maintenance

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"trashcleanup/internal/winutil"
)

// ExecRunner executes Commands without a shell, capturing and decoding stdout
// and stderr, applying the per-command timeout, and terminating the whole
// process tree on timeout or cancellation via a Job Object.
type ExecRunner struct{}

// NewExecRunner returns the production CommandRunner.
func NewExecRunner() *ExecRunner {
	return &ExecRunner{}
}

// Run executes cmd and returns the decoded output plus an error on non-zero
// exit, timeout or cancellation. The command is never passed through a shell:
// cmd.Exe and cmd.Args are handed directly to the OS.
func (r *ExecRunner) Run(ctx context.Context, cmd Command) (CommandOutput, error) {
	runCtx := ctx
	var cancel context.CancelFunc
	if cmd.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, cmd.Timeout)
		defer cancel()
	}

	execCmd := exec.CommandContext(runCtx, cmd.Exe, cmd.Args...)
	execCmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	// Bound the time RunInJob's wait can spend on I/O after the process exits,
	// so a descendant holding an inherited pipe cannot leave the run blocked.
	execCmd.WaitDelay = time.Second

	var stdout, stderr bytes.Buffer
	execCmd.Stdout = &stdout
	execCmd.Stderr = &stderr

	err := winutil.RunInJob(runCtx, execCmd)

	out := CommandOutput{
		Stdout: DecodeOutput(stdout.Bytes()),
		Stderr: DecodeOutput(stderr.Bytes()),
	}
	if err == nil {
		return out, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		out.ExitCode = exitErr.ExitCode()
	}
	return out, err
}
