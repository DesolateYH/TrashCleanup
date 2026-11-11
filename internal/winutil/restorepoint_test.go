package winutil

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRemoveRestorePointSucceedsOnZero(t *testing.T) {
	var called uint32
	err := removeRestorePointWith(12, func(sequence uint32) (uint32, error) {
		called = sequence
		return 0, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if called != 12 {
		t.Fatalf("sequence = %d, want 12", called)
	}
}

func TestRemoveRestorePointReportsReturnCode(t *testing.T) {
	err := removeRestorePointWith(7, func(uint32) (uint32, error) {
		return 87, nil // ERROR_INVALID_PARAMETER
	})
	if err == nil {
		t.Fatal("non-zero return code must be an error")
	}
	if !strings.Contains(err.Error(), "87") {
		t.Fatalf("error must include the return code: %v", err)
	}
}

func TestRemoveRestorePointReportsCallFailure(t *testing.T) {
	err := removeRestorePointWith(7, func(uint32) (uint32, error) {
		return 0, errors.New("加载失败")
	})
	if err == nil || !strings.Contains(err.Error(), "加载失败") {
		t.Fatalf("call failure must be propagated: %v", err)
	}
}

func TestCallLazyProcMissingExportReturnsError(t *testing.T) {
	// kernel32 always exists; the export does not. Find must turn this into an
	// error rather than letting LazyProc.Call panic.
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("TrashCleanupMissingRestorePointExport")
	if _, err := callLazyProc(proc, 1); err == nil {
		t.Fatal("a missing export must be returned as an error")
	}
}
