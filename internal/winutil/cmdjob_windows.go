package winutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ntdllDLL            = windows.NewLazySystemDLL("ntdll.dll")
	procNtResumeProcess = ntdllDLL.NewProc("NtResumeProcess")
)

// terminationWaitTimeout bounds how long RunInJob waits for a terminated
// command to be reaped before giving up and returning an error. It only comes
// into play when the process ignores both job and direct termination, which
// would otherwise leave the cancellation path blocked indefinitely.
const terminationWaitTimeout = time.Second

// RunInJob runs cmd inside a Windows Job Object so that the entire process
// tree can be terminated atomically. The command is started suspended, assigned
// to a job configured to kill its processes when the last handle closes, then
// resumed. Starting suspended guarantees the child cannot spawn descendants
// before it joins the job, so no descendant can escape tree termination on
// timeout, cancellation, or job close. If ctx is done before the command
// completes, the whole job is terminated. The returned error is the command's
// wait error on normal completion, or ctx.Err() (possibly wrapping a
// termination failure) when the run was cut short.
func RunInJob(ctx context.Context, cmd *exec.Cmd) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)

	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return err
	}

	// Start suspended so the child joins the job before it can spawn any
	// descendant. os/exec does not expose the primary thread handle, so the
	// process is resumed as a whole via NtResumeProcess once assigned.
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED

	if err := cmd.Start(); err != nil {
		return err
	}

	procHandle, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME,
		false, uint32(cmd.Process.Pid))
	if err != nil {
		return abandon(cmd, err)
	}

	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		windows.CloseHandle(procHandle)
		return abandon(cmd, err)
	}
	if err := resumeProcess(procHandle); err != nil {
		windows.CloseHandle(procHandle)
		return abandon(cmd, err)
	}
	windows.CloseHandle(procHandle)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return terminate(ctx, job, cmd, done)
	}
}

// terminate ends the job on cancellation. It attempts to terminate the whole
// job and, as a fallback, the direct child, then waits a bounded time for the
// command to be reaped. If the command cannot be reaped in time, a descriptive
// error is returned so the cancellation path can never block indefinitely.
func terminate(ctx context.Context, job windows.Handle, cmd *exec.Cmd, done <-chan error) error {
	termErr := windows.TerminateJobObject(job, 1)
	killErr := killProcess(cmd)

	if !awaitReaped(done, terminationWaitTimeout) {
		return fmt.Errorf("terminate process tree: job=%v kill=%v; command did not exit within %v (context: %v)",
			termErr, killErr, terminationWaitTimeout, ctx.Err())
	}
	if termErr != nil {
		// Job termination failed; report it alongside any direct-kill failure.
		return fmt.Errorf("terminate process tree: job=%v kill=%v (context: %v)", termErr, killErr, ctx.Err())
	}
	return ctx.Err()
}

// awaitReaped reports whether done becomes ready before the timeout elapses.
// It is used to bound the wait for a command to be reaped after termination.
func awaitReaped(done <-chan error, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// killProcess terminates the direct child, reporting a real failure. A nil
// process or an already-finished process is not an error.
func killProcess(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

// resumeProcess resumes every thread in a process started with
// CREATE_SUSPENDED. os/exec does not expose the primary thread handle, so the
// whole process is resumed via ntdll's NtResumeProcess.
func resumeProcess(handle windows.Handle) error {
	status, _, _ := procNtResumeProcess.Call(uintptr(handle))
	if status != 0 {
		return fmt.Errorf("NtResumeProcess failed: NTSTATUS 0x%08x", uint32(status))
	}
	return nil
}

// abandon terminates and reaps a command whose job setup failed, returning
// cause. The command is still suspended here (resume happens only after a
// successful assignment), so it can never run on this path.
func abandon(cmd *exec.Cmd, cause error) error {
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return cause
}
