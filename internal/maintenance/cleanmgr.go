package maintenance

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

// CleanmgrHandler names a cleanmgr VolumeCaches handler. The value is the name
// of the handler's registry subkey under the VolumeCaches key, which is also the
// key used with VolumeCacheStore.
type CleanmgrHandler string

const (
	HandlerPreviousInstallations  CleanmgrHandler = "Previous Installations"
	HandlerTemporarySetupFiles    CleanmgrHandler = "Temporary Setup Files"
	HandlerSetupLogFiles          CleanmgrHandler = "Setup Log Files"
	HandlerWindowsUpgradeLogFiles CleanmgrHandler = "Windows Upgrade Log Files"
)

const (
	// cleanmgrTimeout bounds a single /sagerun invocation.
	cleanmgrTimeout = 30 * time.Minute

	// volumeCachesRegistryPath holds one subkey per cleanmgr handler; each
	// subkey carries a StateFlags<sagesetID> DWORD selecting the handler for
	// that sageset.
	volumeCachesRegistryPath = `SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\VolumeCaches`

	// DefaultCleanmgrSageset is the cleanmgr sageset shared by the maintenance
	// modules that run handler cleanups. RunVolumeCleanup rebinds stores that
	// support it, so callers may choose another ID.
	DefaultCleanmgrSageset uint32 = 4242
)

// volumeCleanupMu serializes RunVolumeCleanup calls. Every run snapshots, sets
// and restores StateFlags values for a fixed sageset; two interleaved runs would
// overwrite each other's saved flags and selector state. The lock is held only
// for the snapshot/set/run/restore sequence.
var volumeCleanupMu sync.Mutex

// sagesetStore is implemented by registry-backed VolumeCacheStore values,
// whose key space is per sageset (StateFlags<sagesetID>). RunVolumeCleanup asks
// for a view bound to its sagesetID so the shared Env store is never mutated.
type sagesetStore interface {
	withSageset(sagesetID uint32) VolumeCacheStore
}

// RunVolumeCleanup selects handlers in a private cleanmgr sageset, runs
// cleanmgr /sagerun, and restores every handler's original StateFlags value
// afterwards, including when the command fails or ctx is canceled. Flags that
// were absent originally are deleted again.
func RunVolumeCleanup(ctx context.Context, runner CommandRunner, store VolumeCacheStore, sagesetID uint32, handlers []CleanmgrHandler) (err error) {
	if runner == nil {
		return errors.New("cleanmgr: 缺少命令运行器")
	}
	if store == nil {
		return errors.New("cleanmgr: 缺少 VolumeCaches 存储")
	}
	if len(handlers) == 0 {
		return errors.New("cleanmgr: 未指定要清理的处理器")
	}
	if bound, ok := store.(sagesetStore); ok {
		store = bound.withSageset(sagesetID)
	}

	// Serialize the whole snapshot/set/run/restore sequence: concurrent runs
	// share the same sageset and would otherwise clobber each other's flags.
	volumeCleanupMu.Lock()
	defer volumeCleanupMu.Unlock()

	keys, err := store.Keys()
	if err != nil {
		return fmt.Errorf("枚举磁盘清理处理器失败: %w", err)
	}

	originals := make(map[string]originalFlag, len(keys))
	for _, key := range keys {
		value, present, err := store.Get(key)
		if err != nil {
			return fmt.Errorf("读取处理器 %q 的 StateFlags 原值失败: %w", key, err)
		}
		originals[key] = originalFlag{value: value, present: present}
	}

	// Restore before returning, whatever path was taken. Restoration runs
	// after the cleanmgr command so the helper can report both failures.
	defer func() {
		restoreErr := restoreVolumeCacheFlags(store, originals)
		if restoreErr != nil {
			err = errors.Join(err, restoreErr)
		}
	}()

	targets := make(map[string]bool, len(handlers))
	for _, handler := range handlers {
		targets[string(handler)] = true
	}
	for _, key := range keys {
		value := uint32(0)
		if targets[key] {
			value = 2
		}
		if err := store.Set(key, value); err != nil {
			return fmt.Errorf("设置处理器 %q 的 StateFlags 失败: %w", key, err)
		}
	}

	cmd := Command{
		Exe:     "cleanmgr.exe",
		Args:    []string{fmt.Sprintf("/sagerun:%d", sagesetID)},
		Timeout: cleanmgrTimeout,
	}
	if _, runErr := runner.Run(ctx, cmd); runErr != nil {
		return fmt.Errorf("执行 cleanmgr /sagerun:%d 失败: %w", sagesetID, runErr)
	}
	return nil
}

// restoreVolumeCacheFlags returns every handler flag to its original value,
// deleting flags that were absent before the run.
func restoreVolumeCacheFlags(store VolumeCacheStore, originals map[string]originalFlag) error {
	var errs []error
	for key, original := range originals {
		if !original.present {
			if err := store.Delete(key); err != nil {
				errs = append(errs, fmt.Errorf("删除处理器 %q 的 StateFlags 失败: %w", key, err))
			}
			continue
		}
		if err := store.Set(key, original.value); err != nil {
			errs = append(errs, fmt.Errorf("恢复处理器 %q 的 StateFlags 失败: %w", key, err))
		}
	}
	return errors.Join(errs...)
}

// originalFlag records a handler's StateFlags value before the run and whether
// the value existed at all.
type originalFlag struct {
	value   uint32
	present bool
}

// windowsVolumeCacheStore implements VolumeCacheStore on top of the HKLM
// Explorer\VolumeCaches registry key.
type windowsVolumeCacheStore struct {
	sagesetID uint32
}

// NewWindowsVolumeCacheStore returns a VolumeCacheStore backed by
// HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\VolumeCaches.
// RunVolumeCleanup rebinds it to the sageset it runs with.
func NewWindowsVolumeCacheStore() VolumeCacheStore {
	return &windowsVolumeCacheStore{sagesetID: DefaultCleanmgrSageset}
}

func (s *windowsVolumeCacheStore) withSageset(sagesetID uint32) VolumeCacheStore {
	return &windowsVolumeCacheStore{sagesetID: sagesetID}
}

func (s *windowsVolumeCacheStore) valueName() string {
	return fmt.Sprintf("StateFlags%04d", s.sagesetID)
}

// Keys returns the names of all VolumeCaches handler subkeys.
func (s *windowsVolumeCacheStore) Keys() ([]string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, volumeCachesRegistryPath, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil, err
	}
	defer key.Close()
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}
	return names, nil
}

// Get returns the handler's StateFlags value for this store's sageset. A missing
// handler subkey or value is reported as absent rather than as an error.
func (s *windowsVolumeCacheStore) Get(handler string) (uint32, bool, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, volumeCachesRegistryPath+`\`+handler, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, err
	}
	defer key.Close()

	value, _, err := key.GetIntegerValue(s.valueName())
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, err
	}
	if value > math.MaxUint32 {
		return 0, false, fmt.Errorf("处理器 %q 的 %s 值超出 DWORD 范围: %d", handler, s.valueName(), value)
	}
	return uint32(value), true, nil
}

// Set stores the handler's StateFlags value for this store's sageset.
func (s *windowsVolumeCacheStore) Set(handler string, value uint32) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, volumeCachesRegistryPath+`\`+handler, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetDWordValue(s.valueName(), value)
}

// Delete removes the handler's StateFlags value for this store's sageset. A
// missing handler or value is not an error.
func (s *windowsVolumeCacheStore) Delete(handler string) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, volumeCachesRegistryPath+`\`+handler, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	defer key.Close()
	if err := key.DeleteValue(s.valueName()); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
