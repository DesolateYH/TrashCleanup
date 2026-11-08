package winutil

import (
	"reflect"
	"strings"
	"testing"
)

func TestMatchProcessNamesIsCaseInsensitiveAndDeduplicated(t *testing.T) {
	running := []string{"chrome.exe", "CHROME.EXE", "msedge.exe", "notepad.exe"}
	wanted := []string{"chrome.exe", "msedge.exe", "firefox.exe"}
	got := matchProcessNames(running, wanted)
	want := []string{"chrome.exe", "msedge.exe"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("matchProcessNames() = %v, want %v", got, want)
	}
}

func TestListDrives(t *testing.T) {
	drives, err := ListDrives()
	if err != nil {
		t.Fatal(err)
	}
	if len(drives) == 0 {
		t.Fatal("expected at least one drive")
	}
	for _, drive := range drives {
		if len(drive) != 3 || !strings.HasSuffix(drive, `:\`) {
			t.Fatalf("unexpected drive format: %q", drive)
		}
	}
}

func TestIsAdminReturnsBool(t *testing.T) {
	_ = IsAdmin()
}
