package maintenance

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	winreg "golang.org/x/sys/windows/registry"
)

func TestViewFlagMapsWOW64Views(t *testing.T) {
	cases := []struct {
		view    uint32
		want    uint32
		wantErr bool
	}{
		{view: 0, want: 0},
		{view: 32, want: winreg.WOW64_32KEY},
		{view: 64, want: winreg.WOW64_64KEY},
		{view: 1, wantErr: true},
	}
	for _, tc := range cases {
		got, err := viewFlag(tc.view)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("view %d must be rejected", tc.view)
			}
			continue
		}
		if err != nil {
			t.Fatalf("view %d: %v", tc.view, err)
		}
		if got != tc.want {
			t.Fatalf("view %d: got %#x, want %#x", tc.view, got, tc.want)
		}
	}
}

func TestWindowsRegistryRoundTrip(t *testing.T) {
	reg := NewWindowsRegistry()
	path := fmt.Sprintf(`Software\TrashCleanup\registrytest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		if err := reg.DeleteKey(HiveCurrentUser, 0, path); err != nil {
			t.Errorf("cleanup DeleteKey: %v", err)
		}
	})

	if err := reg.CreateKey(HiveCurrentUser, 0, path); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetString(HiveCurrentUser, 0, path, "Name", `C:\Apps\example.exe`); err != nil {
		t.Fatal(err)
	}
	if got, err := reg.GetString(HiveCurrentUser, 0, path, "Name"); err != nil || got != `C:\Apps\example.exe` {
		t.Fatalf("GetString = %q, %v", got, err)
	}

	approved := []byte{2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if err := reg.SetBinary(HiveCurrentUser, 0, path, "Approved", approved); err != nil {
		t.Fatal(err)
	}
	if got, err := reg.GetBinary(HiveCurrentUser, 0, path, "Approved"); err != nil || string(got) != string(approved) {
		t.Fatalf("GetBinary = %v, %v", got, err)
	}

	typed, ok := reg.(interface {
		SetRegValue(Hive, uint32, string, RegValue) error
	})
	if !ok {
		t.Fatal("WindowsRegistry must implement typed writes")
	}
	if err := typed.SetRegValue(HiveCurrentUser, 0, path, RegValue{Name: "Count", Type: winreg.DWORD, DWORD: 42}); err != nil {
		t.Fatal(err)
	}
	values, err := reg.Values(HiveCurrentUser, 0, path)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, value := range values {
		if value.Name == "Count" {
			found = true
			if value.Type != winreg.DWORD || value.DWORD != 42 {
				t.Fatalf("unexpected Count value: %+v", value)
			}
		}
	}
	if !found {
		t.Fatalf("typed value not returned by Values: %+v", values)
	}

	child := path + `\Child`
	if err := reg.CreateKey(HiveCurrentUser, 0, child); err != nil {
		t.Fatal(err)
	}
	children, err := reg.SubKeys(HiveCurrentUser, 0, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 1 || !strings.EqualFold(children[0], "Child") {
		t.Fatalf("unexpected subkeys: %v", children)
	}

	if err := reg.DeleteValue(HiveCurrentUser, 0, path, "Name"); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.GetString(HiveCurrentUser, 0, path, "Name"); !errors.Is(err, winreg.ErrNotExist) {
		t.Fatalf("deleted value must be missing, got %v", err)
	}

	missingValues, err := reg.Values(HiveCurrentUser, 0, path+`\Missing`)
	if err != nil || len(missingValues) != 0 {
		t.Fatalf("missing key values = %+v, %v", missingValues, err)
	}
	missingChildren, err := reg.SubKeys(HiveCurrentUser, 0, path+`\Missing`)
	if err != nil || len(missingChildren) != 0 {
		t.Fatalf("missing key subkeys = %+v, %v", missingChildren, err)
	}

	if err := reg.DeleteKey(HiveCurrentUser, 0, path); err != nil {
		t.Fatal(err)
	}
	if children, err := reg.SubKeys(HiveCurrentUser, 0, path); err != nil || len(children) != 0 {
		t.Fatalf("deleted key must not have subkeys: %v, %v", children, err)
	}
}
