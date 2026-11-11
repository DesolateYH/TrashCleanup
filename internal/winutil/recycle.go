package winutil

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32DLL   = windows.NewLazySystemDLL("ole32.dll")
	shell32DLL = windows.NewLazySystemDLL("shell32.dll")

	procCoInitializeEx              = ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize              = ole32DLL.NewProc("CoUninitialize")
	procCoCreateInstance            = ole32DLL.NewProc("CoCreateInstance")
	procSHCreateItemFromParsingName = shell32DLL.NewProc("SHCreateItemFromParsingName")
)

// COM and shell constants (objbase.h, shobjidl_core.h).
const (
	coinitApartmentThreaded uint32 = 0x0002
	coinitDisableOLE1DDE    uint32 = 0x0004
	clsctxAll               uint32 = 0x0017

	rpcEChangedMode     uint32 = 0x80010106 // thread already initialized in another apartment
	hresultEAbort       uint32 = 0x80004004
	hresultENoInterface uint32 = 0x80004002
	hresultEInvalidArg  uint32 = 0x80070057
	hresultSFalse              = 1

	fofSilent           uint32 = 0x00000004
	fofNoConfirmation   uint32 = 0x00000010
	fofNoErrorUI        uint32 = 0x00000400
	fofxRecycleOnDelete uint32 = 0x00080000
	fofxEarlyFailure    uint32 = 0x00100000

	// TSF_DELETE_RECYCLE_IF_POSSIBLE is reported to
	// IFileOperationProgressSink::PreDeleteItem only when the shell will
	// actually send the item to the Recycle Bin.
	tsfDeleteRecycleIfPossible uint32 = 0x00000080
)

const recycleOperationFlags = fofSilent | fofNoConfirmation | fofNoErrorUI |
	fofxRecycleOnDelete | fofxEarlyFailure

// IFileOperation vtable slots after IUnknown's QueryInterface/AddRef/Release.
const (
	ifileOperationSetOperationFlags       = 5
	ifileOperationDeleteItem              = 18
	ifileOperationPerformOperations       = 21
	ifileOperationGetAnyOperationsAborted = 22
)

var (
	clsidFileOperation = windows.GUID{
		Data1: 0x3ad05575, Data2: 0x8857, Data3: 0x4850,
		Data4: [8]byte{0x92, 0x77, 0x11, 0xb8, 0x5b, 0xdb, 0x8e, 0x09},
	}
	iidIFileOperation = windows.GUID{
		Data1: 0x947aab5f, Data2: 0x0a5c, Data3: 0x4c13,
		Data4: [8]byte{0xb4, 0xd6, 0x4b, 0xf7, 0x83, 0x6f, 0xc9, 0xf8},
	}
	iidIShellItem = windows.GUID{
		Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee,
		Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe},
	}
	iidIUnknown = windows.GUID{
		Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000,
		Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	iidIFileOperationProgressSink = windows.GUID{
		Data1: 0x04b0f1a7, Data2: 0x9490, Data3: 0x44bc,
		Data4: [8]byte{0x96, 0xe1, 0x42, 0x96, 0xa3, 0x12, 0x52, 0xe2},
	}
)

// RecycleResult reports the outcome of a recycle operation. Recycled counts the
// files successfully moved to the Recycle Bin; Skipped and Errors record
// individual paths that could not be recycled.
type RecycleResult struct {
	Recycled int
	Skipped  []string
	Errors   []string
}

// RecyclePaths moves the given files to the Recycle Bin. It never permanently
// deletes: the operation is delegated to IFileOperation with
// FOFX_RECYCLEONDELETE, and a progress sink aborts the operation unless the
// shell reports that the item is actually being recycled
// (TSF_DELETE_RECYCLE_IF_POSSIBLE). If COM cannot be initialized, the shell
// cannot recycle an item, or the operation fails, the file is kept and the
// failure is returned either as an error or in RecycleResult.Errors.
func RecyclePaths(paths []string) (RecycleResult, error) {
	return recyclePathsWith(paths, recycleOne)
}

// recyclePathsWith validates every path before running any native operation,
// then applies native to each path. It is the test seam for the destructive
// operation.
func recyclePathsWith(paths []string, native func(string) error) (RecycleResult, error) {
	var result RecycleResult
	if err := validateRecyclePaths(paths); err != nil {
		return result, err
	}
	for _, path := range paths {
		if err := native(path); err != nil {
			result.Skipped = append(result.Skipped, path)
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", path, err))
			continue
		}
		result.Recycled++
	}
	if result.Recycled == 0 {
		return result, fmt.Errorf("recycle: %s", strings.Join(result.Errors, "; "))
	}
	return result, nil
}

// validateRecyclePaths rejects every path that must never reach the shell:
// empty strings, embedded NULs, non-absolute paths (including drive-relative
// "C:foo", which IFileOperation cannot recycle), and volume/UNC roots.
func validateRecyclePaths(paths []string) error {
	if len(paths) == 0 {
		return errors.New("recycle: no paths to recycle")
	}
	for _, path := range paths {
		if err := validateRecyclePath(path); err != nil {
			return err
		}
	}
	return nil
}

func validateRecyclePath(path string) error {
	if path == "" {
		return errors.New("recycle: empty path rejected")
	}
	if strings.ContainsRune(path, 0) {
		return fmt.Errorf("recycle: path contains a NUL byte: %q", path)
	}
	volume := filepath.VolumeName(path)
	if volume == "" || !filepath.IsAbs(path) {
		return fmt.Errorf("recycle: %q is not a fully qualified path", path)
	}
	clean := filepath.Clean(path)
	if strings.EqualFold(clean, volume) || strings.EqualFold(clean, volume+`\`) {
		return fmt.Errorf("recycle: volume root %q rejected", path)
	}
	return nil
}

// encodePathUTF16 converts a path to the NUL-terminated UTF-16 form required by
// the shell APIs. An embedded NUL is rejected rather than silently truncating
// the path.
func encodePathUTF16(path string) ([]uint16, error) {
	if path == "" {
		return nil, errors.New("recycle: empty path rejected")
	}
	if strings.ContainsRune(path, 0) {
		return nil, fmt.Errorf("recycle: path contains a NUL byte: %q", path)
	}
	encoded, err := windows.UTF16FromString(path)
	if err != nil {
		return nil, fmt.Errorf("recycle: cannot encode path %q: %w", path, err)
	}
	return encoded, nil
}

// recycleGate is the recycle-or-fail decision applied in PreDeleteItem. The
// shell sets TSF_DELETE_RECYCLE_IF_POSSIBLE only when the item will be moved to
// the Recycle Bin; every other case must abort before the destructive step.
func recycleGate(flags uint32) error {
	if flags&tsfDeleteRecycleIfPossible == 0 {
		return errors.New("recycle: the shell would permanently delete this item")
	}
	return nil
}

// recycleOne recycles exactly one path. The per-path scope matters: the shell
// reports transfer flags per operation, so batching several items could make
// one non-recyclable item mask the recyclability of the rest.
func recycleOne(path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cleanup, err := comInitialize()
	if err != nil {
		return err
	}
	defer cleanup()

	op, err := createFileOperation()
	if err != nil {
		return err
	}
	defer releaseCOM(op)

	if hr := comCall(op, ifileOperationSetOperationFlags, uintptr(recycleOperationFlags)); hr < 0 {
		return fmt.Errorf("recycle: SetOperationFlags failed (%s)", hresultText(hr))
	}

	item, err := shellItemFromPath(path)
	if err != nil {
		return err
	}
	defer releaseCOM(item)

	sink := &recycleProgressSink{vtbl: &recycleSinkVtable, refs: 1}
	if hr := comCall(op, ifileOperationDeleteItem, uintptr(item), uintptr(unsafe.Pointer(sink))); hr < 0 {
		return fmt.Errorf("recycle: DeleteItem failed (%s)", hresultText(hr))
	}
	if hr := comCall(op, ifileOperationPerformOperations); hr < 0 {
		return fmt.Errorf("recycle: PerformOperations failed (%s)", hresultText(hr))
	}

	var aborted int32
	if hr := comCall(op, ifileOperationGetAnyOperationsAborted, uintptr(unsafe.Pointer(&aborted))); hr < 0 {
		return fmt.Errorf("recycle: GetAnyOperationsAborted failed (%s)", hresultText(hr))
	}
	if aborted != 0 {
		return errors.New("recycle: operation aborted")
	}
	if atomic.LoadInt32(&sink.preDeleteCalled) == 0 {
		return errors.New("recycle: the shell did not confirm recycle eligibility")
	}
	if atomic.LoadInt32(&sink.recycleAllowed) == 0 {
		return errors.New("recycle: the shell cannot move this item to the Recycle Bin")
	}
	if atomic.LoadInt32(&sink.postDeleteCalled) == 0 {
		return errors.New("recycle: the shell did not report the delete result")
	}
	if hr := atomic.LoadInt32(&sink.deleteHR); hr < 0 {
		return fmt.Errorf("recycle: delete failed (%s)", hresultText(hr))
	}
	return nil
}

// comInitialize initializes COM on the current OS thread. The returned cleanup
// balances a successful initialization and is a no-op when the thread was
// already initialized in another apartment (RPC_E_CHANGED_MODE), which is still
// usable for IFileOperation.
func comInitialize() (func(), error) {
	r, _, _ := procCoInitializeEx.Call(0, uintptr(coinitApartmentThreaded|coinitDisableOLE1DDE))
	switch uint32(r) {
	case 0, hresultSFalse:
		return func() { procCoUninitialize.Call() }, nil
	case rpcEChangedMode:
		return func() {}, nil
	default:
		return nil, fmt.Errorf("recycle: CoInitializeEx failed (%s)", hresultText(int32(r)))
	}
}

func createFileOperation() (unsafe.Pointer, error) {
	var op unsafe.Pointer
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOperation)),
		0,
		uintptr(clsctxAll),
		uintptr(unsafe.Pointer(&iidIFileOperation)),
		uintptr(unsafe.Pointer(&op)),
	)
	if int32(hr) < 0 || op == nil {
		return nil, fmt.Errorf("recycle: CoCreateInstance(FileOperation) failed (%s)", hresultText(int32(hr)))
	}
	return op, nil
}

func shellItemFromPath(path string) (unsafe.Pointer, error) {
	encoded, err := encodePathUTF16(path)
	if err != nil {
		return nil, err
	}
	var item unsafe.Pointer
	hr, _, _ := procSHCreateItemFromParsingName.Call(
		uintptr(unsafe.Pointer(&encoded[0])),
		0,
		uintptr(unsafe.Pointer(&iidIShellItem)),
		uintptr(unsafe.Pointer(&item)),
	)
	runtime.KeepAlive(encoded)
	if int32(hr) < 0 || item == nil {
		return nil, fmt.Errorf("recycle: cannot open %q as a shell item (%s)", path, hresultText(int32(hr)))
	}
	return item, nil
}

// comCall invokes a COM vtable slot. index is relative to IUnknown's first
// method, so 0 is QueryInterface, 1 is AddRef, and 2 is Release.
func comCall(obj unsafe.Pointer, index int, args ...uintptr) int32 {
	vtbl := *(**uintptr)(obj)
	fn := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), uintptr(index)*unsafe.Sizeof(uintptr(0))))
	callArgs := make([]uintptr, 0, len(args)+1)
	callArgs = append(callArgs, uintptr(obj))
	callArgs = append(callArgs, args...)
	r, _, _ := syscall.SyscallN(fn, callArgs...)
	return int32(r)
}

func releaseCOM(obj unsafe.Pointer) {
	if obj != nil {
		comCall(obj, 2)
	}
}

func hresultText(hr int32) string {
	return fmt.Sprintf("HRESULT 0x%08X", uint32(hr))
}

func sameGUID(a, b *windows.GUID) bool {
	return a.Data1 == b.Data1 && a.Data2 == b.Data2 && a.Data3 == b.Data3 && a.Data4 == b.Data4
}

// recycleProgressSink is a minimal IFileOperationProgressSink. The first field
// must be the vtable pointer because COM receives a pointer to this struct.
type recycleProgressSink struct {
	vtbl *recycleSinkVtbl
	refs int32

	preDeleteCalled  int32
	recycleAllowed   int32
	postDeleteCalled int32
	deleteHR         int32
}

type recycleSinkVtbl struct {
	queryInterface   uintptr
	addRef           uintptr
	release          uintptr
	startOperations  uintptr
	finishOperations uintptr
	preRenameItem    uintptr
	postRenameItem   uintptr
	preMoveItem      uintptr
	postMoveItem     uintptr
	preCopyItem      uintptr
	postCopyItem     uintptr
	preDeleteItem    uintptr
	postDeleteItem   uintptr
	preNewItem       uintptr
	postNewItem      uintptr
	updateProgress   uintptr
	resetTimer       uintptr
	pauseTimer       uintptr
	resumeTimer      uintptr
}

var recycleSinkVtable = recycleSinkVtbl{
	queryInterface:   syscall.NewCallback(recycleSinkQueryInterface),
	addRef:           syscall.NewCallback(recycleSinkAddRef),
	release:          syscall.NewCallback(recycleSinkRelease),
	startOperations:  syscall.NewCallback(recycleSinkOK),
	finishOperations: syscall.NewCallback(recycleSinkOK),
	preRenameItem:    syscall.NewCallback(recycleSinkOK),
	postRenameItem:   syscall.NewCallback(recycleSinkOK),
	preMoveItem:      syscall.NewCallback(recycleSinkOK),
	postMoveItem:     syscall.NewCallback(recycleSinkOK),
	preCopyItem:      syscall.NewCallback(recycleSinkOK),
	postCopyItem:     syscall.NewCallback(recycleSinkOK),
	preDeleteItem:    syscall.NewCallback(recycleSinkPreDeleteItem),
	postDeleteItem:   syscall.NewCallback(recycleSinkPostDeleteItem),
	preNewItem:       syscall.NewCallback(recycleSinkOK),
	postNewItem:      syscall.NewCallback(recycleSinkOK),
	updateProgress:   syscall.NewCallback(recycleSinkOK),
	resetTimer:       syscall.NewCallback(recycleSinkOK),
	pauseTimer:       syscall.NewCallback(recycleSinkOK),
	resumeTimer:      syscall.NewCallback(recycleSinkOK),
}

func recycleSinkQueryInterface(this unsafe.Pointer, riid *windows.GUID, ppv *unsafe.Pointer) uintptr {
	if ppv == nil {
		return uintptr(hresultEInvalidArg)
	}
	*ppv = nil
	if riid == nil {
		return uintptr(hresultEInvalidArg)
	}
	if sameGUID(riid, &iidIUnknown) || sameGUID(riid, &iidIFileOperationProgressSink) {
		*ppv = this
		recycleSinkAddRef(this)
		return 0
	}
	return uintptr(hresultENoInterface)
}

func recycleSinkAddRef(this unsafe.Pointer) uintptr {
	sink := (*recycleProgressSink)(this)
	return uintptr(uint32(atomic.AddInt32(&sink.refs, 1)))
}

func recycleSinkRelease(this unsafe.Pointer) uintptr {
	sink := (*recycleProgressSink)(this)
	return uintptr(uint32(atomic.AddInt32(&sink.refs, -1)))
}

// recycleSinkOK answers S_OK for notifications the recycle guarantee does not
// depend on. Extra native arguments are ignored.
func recycleSinkOK(this unsafe.Pointer) uintptr { return 0 }

// recycleSinkPreDeleteItem implements IFileOperationProgressSink::PreDeleteItem.
// Documented signature: PreDeleteItem(DWORD dwFlags, IShellItem *psiItem).
// COM prepends the interface pointer, so the native callback receives
// (this, dwFlags, psiItem). There is no IFileOperation parameter.
// https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperationprogresssink-predeleteitem
func recycleSinkPreDeleteItem(this unsafe.Pointer, flags uintptr, _ unsafe.Pointer) uintptr {
	sink := (*recycleProgressSink)(this)
	atomic.StoreInt32(&sink.preDeleteCalled, 1)
	if err := recycleGate(uint32(flags)); err != nil {
		return uintptr(hresultEAbort)
	}
	atomic.StoreInt32(&sink.recycleAllowed, 1)
	return 0
}

// recycleSinkPostDeleteItem implements IFileOperationProgressSink::PostDeleteItem.
// Documented signature: PostDeleteItem(DWORD dwFlags, IShellItem *psiItem,
// HRESULT hrDelete, IShellItem *psiNewlyCreated). COM prepends the interface
// pointer, so the native callback receives
// (this, dwFlags, psiItem, hrDelete, psiNewlyCreated). There is no
// IFileOperation parameter.
// https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperationprogresssink-postdeleteitem
func recycleSinkPostDeleteItem(this unsafe.Pointer, _flags uintptr, _item unsafe.Pointer, deleteHR uintptr, _created unsafe.Pointer) uintptr {
	sink := (*recycleProgressSink)(this)
	atomic.StoreInt32(&sink.postDeleteCalled, 1)
	atomic.StoreInt32(&sink.deleteHR, int32(deleteHR))
	return 0
}
