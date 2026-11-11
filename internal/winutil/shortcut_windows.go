package winutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

const (
	// sFalse is returned by CoInitializeEx when COM was already initialized on
	// the current thread. The call still must be balanced by CoUninitialize.
	sFalse = 1
)

// ResolveShortcut reads the target path of a Windows .lnk file through the
// WScript.Shell COM automation object. It initializes and uninitializes COM per
// call, validates that path names an existing regular .lnk file, and never
// invokes a shell or parses the binary shortcut format itself.
func ResolveShortcut(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("shortcut: 路径不能为空")
	}
	if !strings.EqualFold(filepath.Ext(path), ".lnk") {
		return "", fmt.Errorf("shortcut: %q 不是 .lnk 快捷方式", path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("shortcut: 无法读取快捷方式 %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("shortcut: %q 不是普通文件", path)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cleanup, err := shortcutCOMInit()
	if err != nil {
		return "", err
	}
	defer cleanup()

	unknown, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return "", fmt.Errorf("shortcut: 无法创建 WScript.Shell: %w", err)
	}
	defer unknown.Release()

	shell, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return "", fmt.Errorf("shortcut: 无法获取 WScript.Shell 的 IDispatch: %w", err)
	}
	defer shell.Release()

	shortcutVariant, err := oleutil.CallMethod(shell, "CreateShortcut", path)
	if err != nil {
		return "", fmt.Errorf("shortcut: 无法打开 %q: %w", path, err)
	}
	defer shortcutVariant.Clear()

	shortcut := shortcutVariant.ToIDispatch()
	if shortcut == nil {
		return "", fmt.Errorf("shortcut: CreateShortcut(%q) 未返回快捷方式对象", path)
	}

	targetVariant, err := oleutil.GetProperty(shortcut, "TargetPath")
	if err != nil {
		return "", fmt.Errorf("shortcut: 无法读取 %q 的目标路径: %w", path, err)
	}
	defer targetVariant.Clear()

	target := strings.TrimSpace(targetVariant.ToString())
	if target == "" {
		return "", fmt.Errorf("shortcut: %q 的目标路径为空", path)
	}
	return target, nil
}

// shortcutCOMInit initializes COM for the current OS thread and returns the
// matching cleanup. Callers must lock the OS thread for the lifetime of the
// initialization. S_FALSE is treated as success (the thread was already
// initialized), and RPC_E_CHANGED_MODE leaves an existing apartment untouched.
func shortcutCOMInit() (func(), error) {
	err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED)
	if err == nil {
		return func() { ole.CoUninitialize() }, nil
	}
	var oleErr *ole.OleError
	if errors.As(err, &oleErr) {
		switch oleErr.Code() {
		case sFalse:
			return func() { ole.CoUninitialize() }, nil
		case uintptr(rpcEChangedMode):
			return func() {}, nil
		}
	}
	return nil, fmt.Errorf("shortcut: COM 初始化失败: %w", err)
}
