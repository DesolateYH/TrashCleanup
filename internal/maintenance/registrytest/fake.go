// Package registrytest provides an in-memory maintenance.RegistryAccess for
// tests. It keeps registry paths and value names case-insensitive like Windows,
// preserves value types for typed reads and writes, and returns
// registry.ErrNotExist for missing values so modules can exercise their real
// error handling without touching the machine's registry.
package registrytest

import (
	"errors"
	"sort"
	"strings"
	"sync"

	"golang.org/x/sys/windows/registry"

	"trashcleanup/internal/maintenance"
)

type keyID struct {
	hive maintenance.Hive
	view uint32
	path string
}

type fakeKey struct {
	path   string // original spelling, used for SubKeys display names
	values map[string]maintenance.RegValue
}

// Fake is an in-memory maintenance.RegistryAccess.
type Fake struct {
	mu   sync.Mutex
	keys map[keyID]*fakeKey
}

// NewFake returns an empty in-memory registry.
func NewFake() maintenance.RegistryAccess {
	return &Fake{keys: map[keyID]*fakeKey{}}
}

func normalizePath(path string) string {
	return strings.ToLower(strings.Trim(path, `\`))
}

func normalizeName(name string) string {
	return strings.ToLower(name)
}

func idFor(hive maintenance.Hive, view uint32, path string) keyID {
	return keyID{hive: hive, view: view, path: normalizePath(path)}
}

// ensureKeyLocked returns the key, creating it when absent. f.mu must be held.
func (f *Fake) ensureKeyLocked(hive maintenance.Hive, view uint32, path string) *fakeKey {
	id := idFor(hive, view, path)
	key, ok := f.keys[id]
	if !ok {
		key = &fakeKey{path: strings.Trim(path, `\`), values: map[string]maintenance.RegValue{}}
		f.keys[id] = key
	}
	return key
}

// CreateKey creates path when it does not exist.
func (f *Fake) CreateKey(hive maintenance.Hive, view uint32, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureKeyLocked(hive, view, path)
	return nil
}

// GetString returns a REG_SZ/REG_EXPAND_SZ value.
func (f *Fake) GetString(hive maintenance.Hive, view uint32, path, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key, ok := f.keys[idFor(hive, view, path)]
	if !ok {
		return "", registry.ErrNotExist
	}
	value, ok := key.values[normalizeName(name)]
	if !ok {
		return "", registry.ErrNotExist
	}
	if value.Type != registry.SZ && value.Type != registry.EXPAND_SZ {
		return "", registry.ErrUnexpectedType
	}
	return value.String, nil
}

// SetString stores a REG_SZ value, creating its key when needed.
func (f *Fake) SetString(hive maintenance.Hive, view uint32, path, name, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := f.ensureKeyLocked(hive, view, path)
	key.values[normalizeName(name)] = maintenance.RegValue{Name: name, Type: registry.SZ, String: value}
	return nil
}

// GetBinary returns a REG_BINARY value.
func (f *Fake) GetBinary(hive maintenance.Hive, view uint32, path, name string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key, ok := f.keys[idFor(hive, view, path)]
	if !ok {
		return nil, registry.ErrNotExist
	}
	value, ok := key.values[normalizeName(name)]
	if !ok {
		return nil, registry.ErrNotExist
	}
	if value.Type != registry.BINARY {
		return nil, registry.ErrUnexpectedType
	}
	return append([]byte{}, value.Binary...), nil
}

// SetBinary stores a REG_BINARY value, creating its key when needed.
func (f *Fake) SetBinary(hive maintenance.Hive, view uint32, path, name string, value []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := f.ensureKeyLocked(hive, view, path)
	key.values[normalizeName(name)] = maintenance.RegValue{
		Name:   name,
		Type:   registry.BINARY,
		Binary: append([]byte{}, value...),
	}
	return nil
}

// DeleteValue removes a value. Deleting an absent value is a no-op, matching
// the production WindowsRegistry.
func (f *Fake) DeleteValue(hive maintenance.Hive, view uint32, path, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key, ok := f.keys[idFor(hive, view, path)]
	if !ok {
		return nil
	}
	delete(key.values, normalizeName(name))
	return nil
}

// DeleteKey removes a key and every key below it. Deleting an absent key is a
// no-op.
func (f *Fake) DeleteKey(hive maintenance.Hive, view uint32, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.Trim(path, `\`) == "" {
		return errors.New("registrytest: refusing to delete the registry root")
	}
	id := idFor(hive, view, path)
	for candidate := range f.keys {
		if candidate.hive != hive || candidate.view != view {
			continue
		}
		if candidate.path == id.path || (id.path != "" && strings.HasPrefix(candidate.path, id.path+`\`)) {
			delete(f.keys, candidate)
		}
	}
	return nil
}

// SubKeys returns the immediate child key names of path.
func (f *Fake) SubKeys(hive maintenance.Hive, view uint32, path string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parentID := idFor(hive, view, path)
	parentOriginal := strings.Trim(path, `\`)
	if parent, ok := f.keys[parentID]; ok {
		parentOriginal = parent.path
	}

	seen := map[string]string{}
	for candidate, key := range f.keys {
		if candidate.hive != hive || candidate.view != view {
			continue
		}
		var canonical string
		if parentID.path == "" {
			if candidate.path == "" || strings.Contains(candidate.path, `\`) {
				continue
			}
			canonical = candidate.path
		} else {
			if !strings.HasPrefix(candidate.path, parentID.path+`\`) {
				continue
			}
			canonical = candidate.path[len(parentID.path)+1:]
			if canonical == "" || strings.Contains(canonical, `\`) {
				continue
			}
		}
		name := childDisplayName(key.path, parentOriginal, canonical)
		seen[normalizeName(name)] = name
	}

	names := make([]string, 0, len(seen))
	for _, name := range seen {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	return names, nil
}

// childDisplayName recovers the original spelling of a direct child segment
// from its stored path, falling back to the canonical lower-case segment.
func childDisplayName(originalPath, parentOriginal, canonical string) string {
	original := strings.Trim(originalPath, `\`)
	parent := strings.Trim(parentOriginal, `\`)
	if parent == "" {
		if original != "" {
			if idx := strings.IndexByte(original, '\\'); idx >= 0 {
				return original[:idx]
			}
			return original
		}
		return canonical
	}
	if len(original) > len(parent) && strings.EqualFold(original[:len(parent)], parent) && original[len(parent)] == '\\' {
		rest := original[len(parent)+1:]
		if idx := strings.IndexByte(rest, '\\'); idx >= 0 {
			return rest[:idx]
		}
		if rest != "" {
			return rest
		}
	}
	return canonical
}

// Values returns every value under path, sorted by name.
func (f *Fake) Values(hive maintenance.Hive, view uint32, path string) ([]maintenance.RegValue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key, ok := f.keys[idFor(hive, view, path)]
	if !ok {
		return nil, nil
	}
	values := make([]maintenance.RegValue, 0, len(key.values))
	for _, value := range key.values {
		copyValue := value
		copyValue.Binary = append([]byte{}, value.Binary...)
		copyValue.MultiString = append([]string{}, value.MultiString...)
		values = append(values, copyValue)
	}
	sort.Slice(values, func(i, j int) bool {
		return strings.ToLower(values[i].Name) < strings.ToLower(values[j].Name)
	})
	return values, nil
}

// SetRegValue stores a value with its original type. It is the typed-write hook
// used by modules that need to preserve REG_EXPAND_SZ, REG_MULTI_SZ, REG_DWORD,
// REG_QWORD, or REG_BINARY exactly.
func (f *Fake) SetRegValue(hive maintenance.Hive, view uint32, path string, value maintenance.RegValue) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := f.ensureKeyLocked(hive, view, path)
	copyValue := value
	copyValue.Binary = append([]byte{}, value.Binary...)
	copyValue.MultiString = append([]string{}, value.MultiString...)
	key.values[normalizeName(value.Name)] = copyValue
	return nil
}
