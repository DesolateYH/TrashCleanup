package winutil

import (
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf16"
	"unsafe"
)

var errRecycleTestFailure = errors.New("boom")

// recycleRecorder is a fake native recycle operation. It records every path it
// is asked to recycle so tests can prove that invalid input never reaches the
// destructive operation.
type recycleRecorder struct {
	paths []string
	errs  map[string]error
}

func (r *recycleRecorder) recycle(path string) error {
	r.paths = append(r.paths, path)
	if r.errs != nil {
		return r.errs[path]
	}
	return nil
}

func TestRecyclePathsRejectsEmptyPath(t *testing.T) {
	rec := &recycleRecorder{}
	if _, err := recyclePathsWith([]string{""}, rec.recycle); err == nil {
		t.Fatal("empty path must be rejected")
	}
	if len(rec.paths) != 0 {
		t.Fatalf("empty path reached the native operation: %v", rec.paths)
	}
}

func TestRecyclePathsRejectsRoots(t *testing.T) {
	roots := []string{
		`C:\`,
		`C:`,
		`C:relative-file.tmp`, // drive-relative: FOF_ALLOWUNDO/IFileOperation ignore it
		`\\server\share`,
		`\\server\share\`,
		`d:/`,
		`c:\temp\..\`,
	}
	for _, path := range roots {
		rec := &recycleRecorder{}
		if _, err := recyclePathsWith([]string{path}, rec.recycle); err == nil {
			t.Errorf("root or drive-relative path %q must be rejected", path)
		}
		if len(rec.paths) != 0 {
			t.Errorf("root path %q reached the native operation: %v", path, rec.paths)
		}
	}
}

func TestRecyclePathsRejectsNonAbsolutePaths(t *testing.T) {
	for _, path := range []string{
		`relative\file.tmp`,
		`.\file.tmp`,
		`..\file.tmp`,
		`\rooted-without-volume.tmp`,
		"file.tmp",
	} {
		rec := &recycleRecorder{}
		if _, err := recyclePathsWith([]string{path}, rec.recycle); err == nil {
			t.Errorf("non-absolute path %q must be rejected", path)
		}
		if len(rec.paths) != 0 {
			t.Errorf("non-absolute path %q reached the native operation: %v", path, rec.paths)
		}
	}
}

func TestRecyclePathsValidatesAllPathsBeforeNativeCalls(t *testing.T) {
	rec := &recycleRecorder{}
	_, err := recyclePathsWith([]string{`C:\Temp\ok.tmp`, `relative.tmp`}, rec.recycle)
	if err == nil {
		t.Fatal("a mixed valid/invalid batch must be rejected as a whole")
	}
	if len(rec.paths) != 0 {
		t.Fatalf("native operation ran before validation completed: %v", rec.paths)
	}
}

func TestRecyclePathsReportsPerPathFailures(t *testing.T) {
	ok := `C:\Temp\ok.tmp`
	bad := `C:\Temp\bad.tmp`
	rec := &recycleRecorder{errs: map[string]error{bad: errRecycleTestFailure}}
	result, err := recyclePathsWith([]string{ok, bad}, rec.recycle)
	if err != nil {
		t.Fatalf("partial success must not fail the whole call: %v", err)
	}
	if result.Recycled != 1 {
		t.Fatalf("Recycled = %d, want 1", result.Recycled)
	}
	if len(result.Skipped) != 1 || result.Skipped[0] != bad {
		t.Fatalf("Skipped = %v, want [%s]", result.Skipped, bad)
	}
	if len(result.Errors) != 1 || !strings.Contains(result.Errors[0], "boom") {
		t.Fatalf("Errors = %v, want the native failure", result.Errors)
	}
}

func TestRecyclePathsReturnsErrorWhenNothingRecycled(t *testing.T) {
	bad := `C:\Temp\bad.tmp`
	rec := &recycleRecorder{errs: map[string]error{bad: errRecycleTestFailure}}
	result, err := recyclePathsWith([]string{bad}, rec.recycle)
	if err == nil {
		t.Fatal("total failure must return an error")
	}
	if result.Recycled != 0 || len(result.Errors) != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

// TestRecycleGateRejectsPermanentDelete pins the pre-delete decision that makes
// the operation recycle-or-fail: the shell must report that it will recycle the
// item before the delete is allowed to continue.
func TestRecycleGateRejectsPermanentDelete(t *testing.T) {
	if err := recycleGate(uint32(tsfDeleteRecycleIfPossible)); err != nil {
		t.Fatalf("recyclable item was rejected: %v", err)
	}
	for _, flags := range []uint32{0, 0x200, 0x2} {
		if err := recycleGate(flags); err == nil {
			t.Errorf("flags 0x%x must be rejected: the item would be permanently deleted", flags)
		}
	}
}

// TestRecycleSinkPreDeleteItemReadsFlags pins the documented native argument
// order: PreDeleteItem(DWORD dwFlags, IShellItem *psiItem) plus the COM this
// pointer, so the Go callback receives (this, dwFlags, psiItem).
// https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperationprogresssink-predeleteitem
func TestRecycleSinkPreDeleteItemReadsFlags(t *testing.T) {
	var item byte
	itemPtr := unsafe.Pointer(&item)

	allowed := &recycleProgressSink{vtbl: &recycleSinkVtable, refs: 1}
	if hr := recycleSinkPreDeleteItem(unsafe.Pointer(allowed), uintptr(tsfDeleteRecycleIfPossible), itemPtr); hr != 0 {
		t.Fatalf("recyclable item returned 0x%X, want S_OK", hr)
	}
	if atomic.LoadInt32(&allowed.preDeleteCalled) == 0 || atomic.LoadInt32(&allowed.recycleAllowed) == 0 {
		t.Fatalf("recyclable item was not allowed: %+v", allowed)
	}

	denied := &recycleProgressSink{vtbl: &recycleSinkVtable, refs: 1}
	if hr := recycleSinkPreDeleteItem(unsafe.Pointer(denied), 0, itemPtr); hr != uintptr(hresultEAbort) {
		t.Fatalf("permanent delete returned 0x%X, want E_ABORT", hr)
	}
	if atomic.LoadInt32(&denied.preDeleteCalled) == 0 {
		t.Fatal("pre-delete callback did not run")
	}
	if atomic.LoadInt32(&denied.recycleAllowed) != 0 {
		t.Fatal("permanent delete must not be allowed")
	}
}

// TestRecycleSinkPostDeleteItemStoresDeleteHR pins the documented native
// argument order: PostDeleteItem(DWORD dwFlags, IShellItem *psiItem, HRESULT
// hrDelete, IShellItem *psiNewlyCreated) plus the COM this pointer, so the Go
// callback receives (this, dwFlags, psiItem, hrDelete, psiNewlyCreated).
// https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperationprogresssink-postdeleteitem
func TestRecycleSinkPostDeleteItemStoresDeleteHR(t *testing.T) {
	var item, newlyCreated byte
	deleteHR := uintptr(0x80070005)

	sink := &recycleProgressSink{vtbl: &recycleSinkVtable, refs: 1}
	hr := recycleSinkPostDeleteItem(
		unsafe.Pointer(sink),
		0,
		unsafe.Pointer(&item),
		deleteHR,
		unsafe.Pointer(&newlyCreated),
	)
	if hr != 0 {
		t.Fatalf("PostDeleteItem returned 0x%X, want S_OK", hr)
	}
	if atomic.LoadInt32(&sink.postDeleteCalled) == 0 {
		t.Fatal("post-delete callback did not run")
	}
	if got := atomic.LoadInt32(&sink.deleteHR); uint32(got) != uint32(deleteHR) {
		t.Fatalf("deleteHR = 0x%08X, want 0x%08X", uint32(got), uint32(deleteHR))
	}
}

// TestRecyclePathsFailsForMissingPath exercises the real IFileOperation path
// without touching the Recycle Bin: a missing file must fail closed instead of
// being reported as recycled.
func TestRecyclePathsFailsForMissingPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.tmp")
	result, err := RecyclePaths([]string{missing})
	if err == nil {
		t.Fatal("missing path must not be reported as recycled")
	}
	if result.Recycled != 0 {
		t.Fatalf("Recycled = %d, want 0", result.Recycled)
	}
}

// TestEncodePathUTF16 checks the native string boundary: IFileOperation takes
// NUL-terminated UTF-16 strings (unlike SHFileOperationW's double-NUL list),
// and embedded NULs must never truncate a path.
func TestEncodePathUTF16(t *testing.T) {
	path := `C:\Temp\目录\file.tmp`
	encoded, err := encodePathUTF16(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) == 0 || encoded[len(encoded)-1] != 0 {
		t.Fatalf("encoded path is not NUL-terminated: %v", encoded)
	}
	if got := string(utf16.Decode(encoded[:len(encoded)-1])); got != path {
		t.Fatalf("round trip = %q, want %q", got, path)
	}
	if _, err := encodePathUTF16("bad\x00path"); err == nil {
		t.Fatal("embedded NUL must be rejected")
	}
	if _, err := encodePathUTF16(""); err == nil {
		t.Fatal("empty path must be rejected")
	}
}
