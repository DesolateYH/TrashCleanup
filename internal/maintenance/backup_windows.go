//go:build windows

package maintenance

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// pinRoot opens the store root without following reparse points, verifies it is
// a real directory, and returns its canonical final path. This path is pinned at
// construction and is the only thing later reads are compared against, so a root
// that is later replaced by a junction cannot redirect reads into another tree.
func pinRoot(root string) (string, error) {
	h, err := openDirHandle(root)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)

	info, err := fileInfoByHandle(h)
	if err != nil {
		return "", err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", fmt.Errorf("maintenance: %q is a reparse point", root)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return "", fmt.Errorf("maintenance: %q is not a directory", root)
	}
	final, err := finalPathName(h)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(final, `\\?\`), nil
}

// openFileNoFollow opens dir/name for reading without following reparse points.
// The confinement check is performed entirely on the opened handle: it verifies
// the target is a regular file, that it is not itself a reparse point, and that
// its resolved final path stays within the pinned root final path. The returned
// *os.File reads from that same handle, so a path replacement cannot separate
// the check from the read.
func openFileNoFollow(dir, name, rootFinal string) (*os.File, error) {
	full := filepath.Join(dir, name)
	p, err := windows.UTF16PtrFromString(full)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		p,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return nil, err
	}
	owned := false
	defer func() {
		if !owned {
			_ = windows.CloseHandle(h)
		}
	}()

	info, err := fileInfoByHandle(h)
	if err != nil {
		return nil, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, fmt.Errorf("maintenance: %q is a reparse point", full)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return nil, fmt.Errorf("maintenance: %q is not a regular file", full)
	}
	if err := ensureHandleWithin(h, rootFinal); err != nil {
		return nil, err
	}

	owned = true
	return os.NewFile(uintptr(h), full), nil
}

// ensureRealDir verifies that path is a real directory and not a reparse point.
func ensureRealDir(path string) error {
	h, err := openDirHandle(path)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)

	info, err := fileInfoByHandle(h)
	if err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("maintenance: %q is a reparse point", path)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return fmt.Errorf("maintenance: %q is not a directory", path)
	}
	return nil
}

// openDirHandle opens a directory without following a final-component reparse
// point, returning a handle suitable for attribute queries.
func openDirHandle(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(
		p,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
}

func fileInfoByHandle(h windows.Handle) (windows.ByHandleFileInformation, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return info, err
	}
	return info, nil
}

// ensureHandleWithin verifies that the opened file's canonical final path is
// inside the pinned root final path. Comparing against the pinned root (rather
// than a path re-derived from the current filesystem state) means a root that is
// replaced by a junction after construction produces a containment failure even
// though the file itself is a regular file in the redirect target's tree.
func ensureHandleWithin(h windows.Handle, rootFinal string) error {
	fileFinal, err := finalPathName(h)
	if err != nil {
		return err
	}
	fileFinal = strings.TrimPrefix(fileFinal, `\\?\`)
	if !pathIsWithin(fileFinal, rootFinal) {
		return fmt.Errorf("maintenance: file %q resolves outside backup root %q", fileFinal, rootFinal)
	}
	return nil
}

// finalPathName returns the canonical final path of an open handle, growing the
// buffer as needed. It never slices with an out-of-range length and returns a
// descriptive error if the path cannot be resolved within a sane size bound.
func finalPathName(h windows.Handle) (string, error) {
	buf := make([]uint16, 260)
	for attempt := 0; attempt < 32; attempt++ {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err == nil && n < uint32(len(buf)) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		if err != nil && err != windows.ERROR_INSUFFICIENT_BUFFER {
			return "", err
		}
		// Buffer was too small (ERROR_INSUFFICIENT_BUFFER), or n was reported at
		// or beyond the buffer size with a nil error; grow and retry.
		next := uint32(len(buf)) * 2
		if n > next {
			next = n
		}
		buf = make([]uint16, next+1)
	}
	return "", fmt.Errorf("maintenance: unable to resolve final path within size limit")
}

// pathIsWithin reports whether child is parent or a descendant of parent, using
// case-insensitive comparison as appropriate for Windows paths. A trailing
// separator on parent (e.g. a volume root) is handled so its immediate children
// count as within.
func pathIsWithin(child, parent string) bool {
	child = filepath.Clean(child)
	parent = filepath.Clean(parent)
	if strings.EqualFold(child, parent) {
		return true
	}
	trimmed := strings.TrimRight(parent, `/\`)
	if trimmed == "" {
		trimmed = parent
	}
	if len(child) <= len(trimmed) {
		return false
	}
	if !strings.EqualFold(child[:len(trimmed)], trimmed) {
		return false
	}
	c := child[len(trimmed)]
	return c == '\\' || c == '/'
}
