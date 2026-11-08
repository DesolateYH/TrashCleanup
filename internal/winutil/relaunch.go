package winutil

import (
	"os"

	"golang.org/x/sys/windows"
)

func RelaunchElevated() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, int32(windows.SW_SHOWNORMAL))
}
