//go:build windows

package maintenance

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// openFileNoFollow opens dir/name for reading without following reparse points.
// The confinement check is performed entirely on the opened handle: it verifies
// the target is a regular file, that it is not itself a reparse point, and that
// its resolved final path stays within dir. The returned *os.File reads from
// that same handle, so a path replacement cannot separate the check from the
// read.
func openFileNoFollow(dir, name string) (*os.File, error) {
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
	if err := ensureHandleWithin(h, dir); err != nil {
		return nil, err
	}

	owned = true
	return os.NewFile(uintptr(h), full), nil
}

// ensureRealDir verifies that path is a real directory and not a reparse point.
func ensureRealDir(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(
		p,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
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

func fileInfoByHandle(h windows.Handle) (windows.ByHandleFileInformation, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return info, err
	}
	return info, nil
}

// ensureHandleWithin verifies that the handle resolves to a path inside dir,
// comparing both the file's and the directory's canonical final paths (so short
// vs. long names and case differences normalize away, and reparse points on any
// intermediate component are detected rather than silently followed).
func ensureHandleWithin(h windows.Handle, dir string) error {
	fileFinal, err := finalPathName(h)
	if err != nil {
		return err
	}
	dirFinal, err := finalPathOfDir(dir)
	if err != nil {
		return err
	}
	fileFinal = strings.TrimPrefix(fileFinal, `\\?\`)
	dirFinal = strings.TrimPrefix(dirFinal, `\\?\`)
	if !pathIsWithin(fileFinal, dirFinal) {
		return fmt.Errorf("maintenance: file %q resolves outside backup directory %q", fileFinal, dirFinal)
	}
	return nil
}

// finalPathOfDir returns the canonical final path of dir by opening it without
// following reparse points, so the comparison uses the same resolution as the
// file handle's final path.
func finalPathOfDir(dir string) (string, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(
		p,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return finalPathName(h)
}

func finalPathName(h windows.Handle) (string, error) {
	buf := make([]uint16, 260)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err == nil {
			return windows.UTF16ToString(buf[:n]), nil
		}
		if err != windows.ERROR_INSUFFICIENT_BUFFER {
			return "", err
		}
		buf = make([]uint16, n+1)
	}
}

// pathIsWithin reports whether child is parent or a descendant of parent, using
// case-insensitive comparison as appropriate for Windows paths.
func pathIsWithin(child, parent string) bool {
	child = filepath.Clean(child)
	parent = filepath.Clean(parent)
	if strings.EqualFold(child, parent) {
		return true
	}
	if len(child) > len(parent) && strings.EqualFold(child[:len(parent)], parent) {
		c := child[len(parent)]
		return c == '\\' || c == '/'
	}
	return false
}
