package winutil

import (
	"context"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// RunInJob runs cmd inside a Windows Job Object so that the entire process
// tree can be terminated atomically. The command is started (cmd must not have
// been started already) and assigned to a job configured to kill its processes
// when the last handle closes. If ctx is done before the command completes,
// the whole job is terminated. The returned error is the command's wait error
// on normal completion, or ctx.Err() when the run was cut short.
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

	if err := cmd.Start(); err != nil {
		return err
	}

	procHandle, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	assignErr := windows.AssignProcessToJobObject(job, procHandle)
	windows.CloseHandle(procHandle)
	if assignErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return assignErr
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		// Terminate the whole process tree, then reap the direct child. The
		// job handle close (deferred) is a final kill-on-close safety net.
		_ = windows.TerminateJobObject(job, 1)
		<-done
		return ctx.Err()
	}
}
