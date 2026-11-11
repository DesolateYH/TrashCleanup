package maintenance

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
)

// memoryVolumeStore is an in-memory VolumeCacheStore for tests. A key that is
// present in values also has a StateFlags value; a missing key has none.
type memoryVolumeStore struct {
	values map[string]uint32
}

func newMemoryVolumeStore(values map[string]uint32) *memoryVolumeStore {
	store := &memoryVolumeStore{values: make(map[string]uint32, len(values))}
	for key, value := range values {
		store.values[key] = value
	}
	return store
}

func (s *memoryVolumeStore) Keys() ([]string, error) {
	keys := make([]string, 0, len(s.values))
	for key := range s.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}

func (s *memoryVolumeStore) Get(key string) (uint32, bool, error) {
	value, ok := s.values[key]
	return value, ok, nil
}

func (s *memoryVolumeStore) Set(key string, value uint32) error {
	s.values[key] = value
	return nil
}

func (s *memoryVolumeStore) Delete(key string) error {
	delete(s.values, key)
	return nil
}

func TestRunVolumeCleanupRestoresStateFlags(t *testing.T) {
	store := newMemoryVolumeStore(map[string]uint32{
		"Previous Installations": 0,
		"Temporary Setup Files":  2,
		"Other Handler":          2,
	})
	during := uint32(99)
	runner := &fakeRunner{onRun: func() {
		during, _, _ = store.Get("Other Handler")
	}}
	err := RunVolumeCleanup(context.Background(), runner, store, 4242, []CleanmgrHandler{HandlerPreviousInstallations})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(runner.last.Args, " "), "/sagerun:4242") {
		t.Fatalf("unexpected command: %+v", runner.last)
	}
	if runner.last.Exe != "cleanmgr.exe" {
		t.Fatalf("unexpected executable: %q", runner.last.Exe)
	}
	if during != 0 {
		t.Fatalf("non-target flag must be cleared during run: %d", during)
	}
	if got, _, _ := store.Get("Previous Installations"); got != 0 {
		t.Fatalf("original flag not restored: %d", got)
	}
	if got, _, _ := store.Get("Temporary Setup Files"); got != 2 {
		t.Fatalf("unrelated flag must be restored: %d", got)
	}
	if got, _, _ := store.Get("Other Handler"); got != 2 {
		t.Fatalf("non-target flag must be restored after run: %d", got)
	}
}

func TestRunVolumeCleanupSetsTargetFlagsDuringRun(t *testing.T) {
	store := newMemoryVolumeStore(map[string]uint32{
		"Previous Installations": 0,
		"Temporary Setup Files":  2,
	})
	targetDuring := uint32(99)
	otherDuring := uint32(99)
	runner := &fakeRunner{onRun: func() {
		targetDuring, _, _ = store.Get("Previous Installations")
		otherDuring, _, _ = store.Get("Temporary Setup Files")
	}}
	err := RunVolumeCleanup(context.Background(), runner, store, 4242, []CleanmgrHandler{HandlerPreviousInstallations})
	if err != nil {
		t.Fatal(err)
	}
	if targetDuring != 2 {
		t.Fatalf("target flag must be set during run: %d", targetDuring)
	}
	if otherDuring != 0 {
		t.Fatalf("non-target flag must be cleared during run: %d", otherDuring)
	}
}

func TestRunVolumeCleanupRestoresStateFlagsOnFailure(t *testing.T) {
	store := newMemoryVolumeStore(map[string]uint32{
		"Previous Installations": 2,
		"Temporary Setup Files":  2,
	})
	targetDuring := uint32(99)
	runner := &fakeRunner{err: errors.New("cleanmgr failed"), onRun: func() {
		targetDuring, _, _ = store.Get("Previous Installations")
	}}
	err := RunVolumeCleanup(context.Background(), runner, store, 4242, []CleanmgrHandler{HandlerPreviousInstallations})
	if err == nil {
		t.Fatal("cleanmgr failure must be returned")
	}
	if !strings.Contains(err.Error(), "cleanmgr failed") {
		t.Fatalf("cleanmgr error must be preserved: %v", err)
	}
	if targetDuring != 2 {
		t.Fatalf("target flag must be set during run: %d", targetDuring)
	}
	if got, _, _ := store.Get("Previous Installations"); got != 2 {
		t.Fatalf("original flag not restored after failure: %d", got)
	}
	if got, _, _ := store.Get("Temporary Setup Files"); got != 2 {
		t.Fatalf("unrelated flag not restored after failure: %d", got)
	}
}

func TestCleanmgrHandlerNamesMatchVolumeCachesKeys(t *testing.T) {
	cases := map[CleanmgrHandler]string{
		HandlerPreviousInstallations:  "Previous Installations",
		HandlerTemporarySetupFiles:    "Temporary Setup Files",
		HandlerSetupLogFiles:          "Setup Log Files",
		HandlerWindowsUpgradeLogFiles: "Windows Upgrade Log Files",
	}
	for handler, want := range cases {
		if string(handler) != want {
			t.Fatalf("handler = %q, want %q", handler, want)
		}
	}
}
