package winutil

import (
	"fmt"

	"golang.org/x/sys/windows"
)

var (
	srclientDLL              = windows.NewLazySystemDLL("srclient.dll")
	procSRRemoveRestorePoint = srclientDLL.NewProc("SRRemoveRestorePoint")
)

// RemoveRestorePoint deletes a single system restore point identified by its
// sequence number. It calls srclient.dll!SRRemoveRestorePoint directly; it
// never runs vssadmin, which deletes whole shadow copy sets instead of one
// restore point. A zero return code means success; any other code is returned
// as an error carrying the code.
func RemoveRestorePoint(sequence uint32) error {
	return removeRestorePointWith(sequence, srRemoveRestorePoint)
}

// removeRestorePointWith is the test seam: call performs the native removal and
// returns its DWORD result. Tests never invoke the real API.
func removeRestorePointWith(sequence uint32, call func(uint32) (uint32, error)) error {
	code, err := call(sequence)
	if err != nil {
		return fmt.Errorf("删除系统还原点 %d 失败: %w", sequence, err)
	}
	if code == 0 {
		return nil
	}
	return fmt.Errorf("删除系统还原点 %d 失败: SRRemoveRestorePoint 返回错误码 %d (%w)", sequence, code, windows.Errno(code))
}

// srRemoveRestorePoint invokes srclient.dll!SRRemoveRestorePoint.
func srRemoveRestorePoint(sequence uint32) (uint32, error) {
	if err := srclientDLL.Load(); err != nil {
		return 0, fmt.Errorf("加载 srclient.dll 失败: %w", err)
	}
	code, _, _ := procSRRemoveRestorePoint.Call(uintptr(sequence))
	return uint32(code), nil
}
