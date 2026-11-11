// Package modules holds test support shared by the maintenance module
// packages. It is imported only from tests; no production code depends on it.
//
// Go does not allow one package's _test.go files to be imported by another
// package, so the helpers live in a normal source file and the module test
// packages import this package explicitly.
package modules

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"trashcleanup/internal/config"
	"trashcleanup/internal/maintenance"
)

// FakeRunner is a maintenance.CommandRunner stub. It records every command it
// runs (Last is the most recent), returns the configured Output/Err, and calls
// OnRun during each run so tests can observe state mid-run.
type FakeRunner struct {
	Last   maintenance.Command
	Runs   []maintenance.Command
	Output maintenance.CommandOutput
	Err    error
	OnRun  func()
}

// Run implements maintenance.CommandRunner.
func (r *FakeRunner) Run(ctx context.Context, cmd maintenance.Command) (maintenance.CommandOutput, error) {
	r.Last = cmd
	r.Runs = append(r.Runs, cmd)
	if r.OnRun != nil {
		r.OnRun()
	}
	return r.Output, r.Err
}

var (
	recycleMu    sync.Mutex
	recycleCalls [][]string
)

func recordRecycle(paths []string) {
	recycleMu.Lock()
	defer recycleMu.Unlock()
	recycleCalls = append(recycleCalls, append([]string{}, paths...))
}

func resetRecycleCalls() {
	recycleMu.Lock()
	defer recycleMu.Unlock()
	recycleCalls = nil
}

// RecycleCalls returns a copy of every path list passed to the Env.Recycle
// function built by NewEnv since the most recent NewEnv call in this package.
func RecycleCalls() [][]string {
	recycleMu.Lock()
	defer recycleMu.Unlock()
	out := make([][]string, len(recycleCalls))
	for i, paths := range recycleCalls {
		out[i] = append([]string{}, paths...)
	}
	return out
}

// NewEnv builds a maintenance.Env for tests. Every well-known path is rooted in
// a fresh temporary directory and created on disk; the environment is
// administrative, uses a real FileBackupStore, an in-memory VolumeCacheStore,
// and a Recycle function that reports every path as recycled while recording
// the call.
func NewEnv(t testing.TB, runner maintenance.CommandRunner) *maintenance.Env {
	t.Helper()

	root := t.TempDir()
	userProfile := filepath.Join(root, "Users", "tester")
	paths := maintenance.Paths{
		UserProfile:  userProfile,
		AppData:      filepath.Join(userProfile, "AppData", "Roaming"),
		LocalAppData: filepath.Join(userProfile, "AppData", "Local"),
		ProgramData:  filepath.Join(root, "ProgramData"),
		WindowsDir:   filepath.Join(root, "Windows"),
		SystemDrive:  filepath.VolumeName(root),
	}
	if paths.SystemDrive == "" {
		paths.SystemDrive = "C:"
	}
	for _, dir := range []string{
		paths.UserProfile,
		paths.AppData,
		paths.LocalAppData,
		paths.ProgramData,
		paths.WindowsDir,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("创建测试目录 %q 失败: %v", dir, err)
		}
	}

	backups, err := maintenance.NewFileBackupStore(filepath.Join(root, "backups"))
	if err != nil {
		t.Fatalf("创建测试备份存储失败: %v", err)
	}
	logger, err := config.NewLogger(filepath.Join(root, "config"), 7)
	if err != nil {
		t.Fatalf("创建测试日志失败: %v", err)
	}

	resetRecycleCalls()
	return &maintenance.Env{
		Logger:       logger,
		Runner:       runner,
		Backups:      backups,
		VolumeCaches: NewFakeVolumeStore(),
		Paths:        paths,
		Now:          time.Now,
		IsAdmin:      true,
		Recycle: func(paths []string) (int, error) {
			recordRecycle(paths)
			return len(paths), nil
		},
	}
}

// FakeVolumeStore is an in-memory maintenance.VolumeCacheStore.
type FakeVolumeStore struct {
	mu     sync.Mutex
	values map[string]uint32
}

// NewFakeVolumeStore returns an empty in-memory VolumeCacheStore.
func NewFakeVolumeStore() *FakeVolumeStore {
	return &FakeVolumeStore{values: map[string]uint32{}}
}

// Keys returns the stored keys in sorted order.
func (s *FakeVolumeStore) Keys() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.values))
	for key := range s.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}

// Get returns the value stored for key.
func (s *FakeVolumeStore) Get(key string) (uint32, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.values[key]
	return value, ok, nil
}

// Set stores value under key.
func (s *FakeVolumeStore) Set(key string, value uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = value
	return nil
}

// Delete removes key.
func (s *FakeVolumeStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, key)
	return nil
}
