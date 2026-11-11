package maintenance

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"
)

// memoryVolumeStore is an in-memory VolumeCacheStore for tests. Keys are the
// handlers reported by Keys(); values holds each handler's StateFlags value. A
// key present in keys but missing from values models a handler whose flag for
// this sageset was never written.
type memoryVolumeStore struct {
	keys    map[string]bool
	values  map[string]uint32
	deletes map[string]int
}

func newMemoryVolumeStore(values map[string]uint32) *memoryVolumeStore {
	store := &memoryVolumeStore{
		keys:    make(map[string]bool, len(values)),
		values:  make(map[string]uint32, len(values)),
		deletes: map[string]int{},
	}
	for key, value := range values {
		store.keys[key] = true
		store.values[key] = value
	}
	return store
}

// omitValue keeps key in Keys() but removes its StateFlags value, modeling a
// handler whose flag for this sageset was never written.
func (s *memoryVolumeStore) omitValue(key string) {
	s.keys[key] = true
	delete(s.values, key)
}

func (s *memoryVolumeStore) Keys() ([]string, error) {
	keys := make([]string, 0, len(s.keys))
	for key := range s.keys {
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
	s.keys[key] = true
	s.values[key] = value
	return nil
}

func (s *memoryVolumeStore) Delete(key string) error {
	s.deletes[key]++
	delete(s.values, key)
	return nil
}

// restoreFailingStore wraps memoryVolumeStore and fails Set after failSets is
// enabled. Tests enable it from fakeRunner.onRun, so every during-run Set
// succeeds and only restore writes fail.
type restoreFailingStore struct {
	*memoryVolumeStore
	failSets bool
}

func (s *restoreFailingStore) Set(key string, value uint32) error {
	if s.failSets {
		return errors.New("restore write failed")
	}
	return s.memoryVolumeStore.Set(key, value)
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
	if runner.last.Timeout != 30*time.Minute {
		t.Fatalf("unexpected timeout: %v", runner.last.Timeout)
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

func TestRunVolumeCleanupDeletesOriginallyAbsentStateFlags(t *testing.T) {
	store := newMemoryVolumeStore(map[string]uint32{
		"Other Handler": 2,
	})
	store.omitValue("Previous Installations")
	store.omitValue("Temporary Setup Files")

	targetDuring := uint32(99)
	runner := &fakeRunner{onRun: func() {
		targetDuring, _, _ = store.Get("Previous Installations")
	}}
	err := RunVolumeCleanup(context.Background(), runner, store, 4242, []CleanmgrHandler{HandlerPreviousInstallations})
	if err != nil {
		t.Fatal(err)
	}
	if targetDuring != 2 {
		t.Fatalf("absent target flag must be set during run: %d", targetDuring)
	}
	if _, present, _ := store.Get("Previous Installations"); present {
		t.Fatal("absent target flag must be deleted after run")
	}
	if _, present, _ := store.Get("Temporary Setup Files"); present {
		t.Fatal("absent non-target flag must be deleted after run")
	}
	if store.deletes["Previous Installations"] != 1 || store.deletes["Temporary Setup Files"] != 1 {
		t.Fatalf("Delete calls = %+v, want one per absent flag", store.deletes)
	}
	if got, _, _ := store.Get("Other Handler"); got != 2 {
		t.Fatalf("unrelated flag must be restored: %d", got)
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

func TestRunVolumeCleanupRestoresStateFlagsOnCancellation(t *testing.T) {
	store := newMemoryVolumeStore(map[string]uint32{
		"Previous Installations": 2,
	})
	runner := &fakeRunner{err: context.Canceled}
	err := RunVolumeCleanup(context.Background(), runner, store, 4242, []CleanmgrHandler{HandlerPreviousInstallations})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation must be preserved: %v", err)
	}
	if got, _, _ := store.Get("Previous Installations"); got != 2 {
		t.Fatalf("original flag not restored after cancellation: %d", got)
	}
}

func TestRunVolumeCleanupJoinsRestoreFailureWithCommandError(t *testing.T) {
	store := &restoreFailingStore{
		memoryVolumeStore: newMemoryVolumeStore(map[string]uint32{
			"Previous Installations": 0,
			"Other Handler":          2,
		}),
	}
	runner := &fakeRunner{err: errors.New("cleanmgr failed"), onRun: func() {
		store.failSets = true
	}}
	err := RunVolumeCleanup(context.Background(), runner, store, 4242, []CleanmgrHandler{HandlerPreviousInstallations})
	if err == nil {
		t.Fatal("combined command and restore error must be returned")
	}
	if !strings.Contains(err.Error(), "cleanmgr failed") {
		t.Fatalf("command error must be preserved: %v", err)
	}
	if !strings.Contains(err.Error(), "restore write failed") {
		t.Fatalf("restore error must be joined: %v", err)
	}
}

func TestRunVolumeCleanupRejectsEmptyHandlers(t *testing.T) {
	store := newMemoryVolumeStore(map[string]uint32{
		"Previous Installations": 2,
	})
	runner := &fakeRunner{}
	err := RunVolumeCleanup(context.Background(), runner, store, 4242, nil)
	if err == nil {
		t.Fatal("empty handler list must be rejected")
	}
	if runner.last.Exe != "" {
		t.Fatalf("cleanmgr must not run: %+v", runner.last)
	}
	if got, _, _ := store.Get("Previous Installations"); got != 2 {
		t.Fatalf("flags must not be modified: %d", got)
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
