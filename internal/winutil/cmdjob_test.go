package winutil

import (
	"os/exec"
	"testing"
	"time"
)

func TestTerminateWaitReturnsWhenDone(t *testing.T) {
	done := make(chan error, 1)
	done <- nil
	if !awaitReaped(done, time.Second) {
		t.Fatal("awaitReaped must return true when done is ready")
	}
}

// TestTerminateWaitIsBounded proves the cancellation path cannot hang: when
// the command never reaps (done never fires), the bounded wait returns false
// instead of blocking. Simulating a real TerminateJobObject failure is not
// practical (it is a direct, non-injectable windows call), so the bounded-wait
// helper is exercised directly.
func TestTerminateWaitIsBounded(t *testing.T) {
	done := make(chan error, 1) // never receives
	start := time.Now()
	if awaitReaped(done, 50*time.Millisecond) {
		t.Fatal("awaitReaped must return false when done never fires")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("awaitReaped did not return within a bounded time: %v", elapsed)
	}
}

func TestKillProcessNilProcessIsNoop(t *testing.T) {
	if err := killProcess(&exec.Cmd{}); err != nil {
		t.Fatalf("killProcess with a nil process must return nil, got %v", err)
	}
}
