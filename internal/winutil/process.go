package winutil

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func RunningProcesses(names []string) ([]string, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var running []string
	err = windows.Process32First(snapshot, &entry)
	for err == nil {
		running = append(running, windows.UTF16ToString(entry.ExeFile[:]))
		err = windows.Process32Next(snapshot, &entry)
	}
	if err != nil && !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return matchProcessNames(running, names), nil
}

func matchProcessNames(running, wanted []string) []string {
	wantedSet := map[string]bool{}
	for _, name := range wanted {
		wantedSet[strings.ToLower(name)] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, name := range running {
		lower := strings.ToLower(name)
		if wantedSet[lower] && !seen[lower] {
			seen[lower] = true
			out = append(out, name)
		}
	}
	return out
}
