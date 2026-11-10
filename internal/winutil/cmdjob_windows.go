package winutil

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ntdllDLL            = windows.NewLazySystemDLL("ntdll.dll")
	procNtResumeProcess = ntdllDLL.NewProc("NtResumeProcess")
)

// RunInJob runs cmd inside a Windows Job Object so that the entire process
// tree can be terminated atomically. The command is started suspended, assigned
// to a job configured to kill its processes when the last handle closes, then
// resumed. Starting suspended guarantees the child cannot spawn descendants
// before it joins the job, so no descendant can escape tree termination on
// timeout, cancellation, or job close. If ctx is done before the command
// completes, the whole job is terminated. The returned error is the command's
// wait error on normal completion, or ctx.Err() (possibly wrapping a
// job-termination failure) when the run was cut short.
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
		termErr := windows.TerminateJobObject(job, 1)
		// Also kill the direct child so cmd.Wait always returns even if job
		// termination failed and a descendant still holds an inherited I/O
		// pipe. The command's WaitDelay (set by the runner) additionally bounds
		// this wait.
		_ = cmd.Process.Kill()
		<-done
		if termErr != nil {
			return fmt.Errorf("terminate job: %w (context: %v)", termErr, ctx.Err())
		}
		return ctx.Err()
	}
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
