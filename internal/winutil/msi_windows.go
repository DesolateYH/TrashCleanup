package winutil

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// INSTALLSTATE values returned by MsiQueryProductStateW.
const (
	installStateUnknown    int32 = -1
	installStateAdvertised int32 = 1
	installStateAbsent     int32 = 2
	installStateLocal      int32 = 3
	installStateDefault    int32 = 5
	installStateInvalidArg int32 = -2
	installStateBadConfig  int32 = -3
)

var (
	msiDLL                    = windows.NewLazySystemDLL("msi.dll")
	procMsiQueryProductStateW = msiDLL.NewProc("MsiQueryProductStateW")
)

// MsiProductInstalled reports whether an MSI product is installed. It calls
// msi.dll!MsiQueryProductStateW directly; only INSTALLSTATE_LOCAL and
// INSTALLSTATE_DEFAULT count as installed. Absent, advertised-only, and unknown
// products are not installed. A missing DLL/export, an invalid product code, or
// an unexpected state is returned as an error so callers can skip the entry
// instead of treating it as residue.
func MsiProductInstalled(productCode string) (bool, error) {
	return msiProductInstalled(productCode, queryMsiProductState)
}

// msiProductInstalled is the test seam: query performs the native lookup and
// returns the raw INSTALLSTATE.
func msiProductInstalled(productCode string, query func(string) (int32, error)) (bool, error) {
	code := strings.TrimSpace(productCode)
	if code == "" {
		return false, errors.New("MSI 产品代码不能为空")
	}
	state, err := query(code)
	if err != nil {
		return false, fmt.Errorf("查询 MSI 产品状态失败: %w", err)
	}
	switch state {
	case installStateDefault, installStateLocal:
		return true, nil
	case installStateAbsent, installStateAdvertised, installStateUnknown:
		return false, nil
	case installStateInvalidArg:
		return false, errors.New("查询 MSI 产品状态失败: 产品代码无效")
	case installStateBadConfig:
		return false, errors.New("查询 MSI 产品状态失败: 安装程序配置损坏")
	default:
		return false, fmt.Errorf("查询 MSI 产品状态失败: 返回未知状态 %d", state)
	}
}

// queryMsiProductState invokes msi.dll!MsiQueryProductStateW.
func queryMsiProductState(productCode string) (int32, error) {
	ptr, err := windows.UTF16PtrFromString(productCode)
	if err != nil {
		return 0, err
	}
	if err := msiDLL.Load(); err != nil {
		return 0, fmt.Errorf("加载 msi.dll 失败: %w", err)
	}
	if err := procMsiQueryProductStateW.Find(); err != nil {
		return 0, fmt.Errorf("查找 MsiQueryProductStateW 失败: %w", err)
	}
	state, _, _ := procMsiQueryProductStateW.Call(uintptr(unsafe.Pointer(ptr)))
	return int32(state), nil
}
