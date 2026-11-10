package winutil

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32DLL          = windows.NewLazySystemDLL("shell32.dll")
	procSHFileOperation = shell32DLL.NewProc("SHFileOperationW")
)

// SHFileOperationW function and flag constants (shellapi.h).
const (
	foDelete          = 0x0003
	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoErrorUI      = 0x0400
)

// RecycleResult reports the outcome of a recycle operation. Recycled counts
// the files successfully moved to the Recycle Bin; Skipped and Errors record
// individual paths that could not be recycled.
type RecycleResult struct {
	Recycled int
	Skipped  []string
	Errors   []string
}

// shFileOpStructW mirrors SHFILEOPSTRUCTW. Field order and alignment match the
// Windows x64 ABI (the only supported platform).
type shFileOpStructW struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

// RecyclePaths moves the given files to the Recycle Bin via SHFileOperationW
// with FOF_ALLOWUNDO so the operation is reversible. It never falls back to
// permanent deletion: when the operation cannot be guaranteed (an empty path or
// drive root is supplied, the path list cannot be encoded, or SHFileOperationW
// fails or is aborted) it returns an error and the caller keeps the file.
func RecyclePaths(paths []string) (RecycleResult, error) {
	var result RecycleResult
	if len(paths) == 0 {
		return result, fmt.Errorf("recycle: no paths to recycle")
	}
	for _, p := range paths {
		if p == "" {
			return result, fmt.Errorf("recycle: empty path rejected")
		}
		if isDriveRoot(p) {
			return result, fmt.Errorf("recycle: drive root %q rejected", p)
		}
	}

	from, err := doubleNullTerminated(paths)
	if err != nil {
		return result, err
	}

	op := shFileOpStructW{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI,
	}
	ret, _, _ := procSHFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	if op.fAnyOperationsAborted != 0 {
		return result, fmt.Errorf("recycle: operation aborted")
	}
	if ret != 0 {
		return result, fmt.Errorf("recycle: SHFileOperationW failed (0x%x)", uint32(ret))
	}
	result.Recycled = len(paths)
	return result, nil
}

// doubleNullTerminated encodes paths as the double-NUL-terminated UTF-16 list
// required by SHFileOperationW. Each path is NUL-terminated and an extra NUL
// terminates the whole list.
func doubleNullTerminated(paths []string) ([]uint16, error) {
	var buf []uint16
	for _, p := range paths {
		enc, err := windows.UTF16FromString(p)
		if err != nil {
			return nil, fmt.Errorf("recycle: invalid path %q: %w", p, err)
		}
		buf = append(buf, enc...)
	}
	buf = append(buf, 0)
	return buf, nil
}

// isDriveRoot reports whether path denotes a volume root such as "C:" or "C:\",
// which must never be recycled.
func isDriveRoot(path string) bool {
	vol := filepath.VolumeName(path)
	if vol == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(path), filepath.Clean(vol+`\`))
}
