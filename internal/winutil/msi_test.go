package winutil

import (
	"errors"
	"strings"
	"testing"
)

func TestMsiProductInstalledMapsStates(t *testing.T) {
	tests := []struct {
		name    string
		state   int32
		want    bool
		wantErr bool
	}{
		{name: "local installation", state: 3, want: true},
		{name: "default installation", state: 5, want: true},
		{name: "absent", state: 2, want: false},
		{name: "advertised only", state: 1, want: false},
		{name: "unknown", state: -1, want: false},
		{name: "invalid argument", state: -2, wantErr: true},
		{name: "bad configuration", state: -3, wantErr: true},
		{name: "unexpected state", state: 42, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var queried string
			got, err := msiProductInstalled("{00000000-0000-0000-0000-000000000000}", func(code string) (int32, error) {
				queried = code
				return tc.state, nil
			})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				if got {
					t.Fatal("an error state must not report installed")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("installed = %v, want %v", got, tc.want)
			}
			if queried != "{00000000-0000-0000-0000-000000000000}" {
				t.Fatalf("queried product code = %q", queried)
			}
		})
	}
}

func TestMsiProductInstalledRejectsEmptyProductCode(t *testing.T) {
	called := false
	got, err := msiProductInstalled("   ", func(string) (int32, error) {
		called = true
		return 5, nil
	})
	if err == nil {
		t.Fatal("an empty product code must be rejected")
	}
	if got {
		t.Fatal("an empty product code must not report installed")
	}
	if called {
		t.Fatal("the native query must not run for an empty product code")
	}
}

func TestMsiProductInstalledPropagatesQueryError(t *testing.T) {
	sentinel := errors.New("msi.dll unavailable")
	got, err := msiProductInstalled("{00000000-0000-0000-0000-000000000000}", func(string) (int32, error) {
		return 0, sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want %v", err, sentinel)
	}
	if got {
		t.Fatal("a query error must not report installed")
	}
	if !strings.Contains(err.Error(), "msi.dll unavailable") {
		t.Fatalf("error must include the cause: %v", err)
	}
}
