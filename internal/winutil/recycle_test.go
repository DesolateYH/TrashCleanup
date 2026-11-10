package winutil

import (
	"testing"
	"unsafe"
)

func TestRecyclePathsRejectsEmptyPath(t *testing.T) {
	if _, err := RecyclePaths([]string{""}); err == nil {
		t.Fatal("empty path must be rejected")
	}
}

func TestRecyclePathsRejectsDriveRoot(t *testing.T) {
	for _, path := range []string{`C:\`, `C:`} {
		if _, err := RecyclePaths([]string{path}); err == nil {
			t.Fatalf("drive root %q must be rejected", path)
		}
	}
}

// TestShFileOpStructSize guards the SHFILEOPSTRUCTW layout passed to the native
// shell API. A wrong size corrupts the call and could make SHFileOperationW
// misbehave, so pin it to the Windows x64 ABI (8-byte pointers).
func TestShFileOpStructSize(t *testing.T) {
	if got, want := unsafe.Sizeof(shFileOpStructW{}), uintptr(56); got != want {
		t.Fatalf("SHFILEOPSTRUCTW size = %d, want %d", got, want)
	}
}
