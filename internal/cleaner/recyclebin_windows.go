package cleaner

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

type shQueryRBInfo struct {
	CbSize      uint32
	I64Size     int64
	I64NumItems int64
}

var (
	shell32DLL             = windows.NewLazySystemDLL("shell32.dll")
	procSHQueryRecycleBinW = shell32DLL.NewProc("SHQueryRecycleBinW")
	procSHEmptyRecycleBinW = shell32DLL.NewProc("SHEmptyRecycleBinW")
)

func QueryRecycleBin() (RecycleBinInfo, error) {
	info := shQueryRBInfo{CbSize: uint32(unsafe.Sizeof(shQueryRBInfo{}))}
	result, _, _ := procSHQueryRecycleBinW.Call(0, uintptr(unsafe.Pointer(&info)))
	if result != 0 {
		return RecycleBinInfo{}, fmt.Errorf("查询回收站失败（HRESULT 0x%x）", uint32(result))
	}
	return RecycleBinInfo{Bytes: info.I64Size, Items: info.I64NumItems}, nil
}

const (
	SHERB_NOCONFIRMATION = 0x00000001
	SHERB_NOPROGRESSUI   = 0x00000002
	SHERB_NOSOUND        = 0x00000004
)

func EmptyRecycleBin() error {
	result, _, _ := procSHEmptyRecycleBinW.Call(0, 0, uintptr(SHERB_NOCONFIRMATION|SHERB_NOPROGRESSUI|SHERB_NOSOUND))
	if result != 0 && result != 1 {
		return fmt.Errorf("清空回收站失败（HRESULT 0x%x）", uint32(result))
	}
	return nil
}
