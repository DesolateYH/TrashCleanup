package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// manifestVersion is the on-disk schema version written into every manifest.
const manifestVersion = 1

// manifestFileName is the reserved index file inside every backup directory.
const manifestFileName = "manifest.json"

// tempDirPrefix names the transient directories used while a backup is being
// written. Directories with this prefix are never treated as stored backups.
const tempDirPrefix = ".tmp-"

// backupSeq is a process-wide monotonic counter that disambiguates backups
// created within the same second. It is shared across FileBackupStore instances
// so IDs stay unique for the lifetime of the process.
var backupSeq atomic.Int64

// FileBackupStore persists backups on disk under a root directory and verifies
// their integrity on load. Backups are untrusted local data: the store verifies
// checksums and filesystem confinement but never interprets file contents;
// callers re-validate restore targets before writing anything back.
type FileBackupStore struct {
	root      string
	rootFinal string // canonical final path of root, pinned at construction
	mu        sync.Mutex
}

// NewFileBackupStore creates a store rooted at root, creating it if needed. It
// refuses a root that is itself a reparse point and pins the root's canonical
// final path so later reads cannot be redirected by replacing the root.
func NewFileBackupStore(root string) (*FileBackupStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	rootFinal, err := pinRoot(root)
	if err != nil {
		return nil, err
	}
	return &FileBackupStore{root: root, rootFinal: rootFinal}, nil
}

// HashBytes returns the lowercase hex-encoded SHA-256 of data.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Create writes the given files into a new backup directory under the store
// root, records each file's SHA-256 in a manifest, and atomically publishes the
// directory. Unsafe or ambiguous file names (path separators, "..", reserved
// DOS device names, case aliases, trailing dots/spaces, ADS syntax, or the
// reserved manifest name) are rejected, as are manifest items referencing files
// that were not supplied.
func (s *FileBackupStore) Create(moduleID, description string, files map[string][]byte, items []ManifestItem) (Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := validateBackupNames(files, items); err != nil {
		return Backup{}, err
	}

	now := time.Now()
	id := s.uniqueID(now)

	tmpDir, err := os.MkdirTemp(s.root, tempDirPrefix)
	if err != nil {
		return Backup{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	hashes := make(map[string]string, len(files))
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(tmpDir, name), data, 0o644); err != nil {
			return Backup{}, err
		}
		hashes[name] = HashBytes(data)
	}

	manifestItems := buildManifestItems(items, hashes)
	manifest := Manifest{
		Version:     manifestVersion,
		ID:          id,
		ModuleID:    moduleID,
		CreatedAt:   now,
		Description: description,
		Items:       manifestItems,
	}
	if err := writeManifest(tmpDir, manifest); err != nil {
		return Backup{}, err
	}

	dir := filepath.Join(s.root, id)
	if err := os.Rename(tmpDir, dir); err != nil {
		return Backup{}, err
	}
	committed = true

	return Backup{
		ID:          id,
		ModuleID:    moduleID,
		Description: description,
		CreatedAt:   now,
		Items:       len(manifestItems),
		Dir:         dir,
	}, nil
}

// List returns every stored backup sorted by creation time, oldest first.
// Reparse points and non-directories under the root are ignored.
func (s *FileBackupStore) List() ([]Backup, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Backup
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), tempDirPrefix) {
			continue
		}
		dir := filepath.Join(s.root, entry.Name())
		backupFinal, err := resolveDirFinal(dir, s.rootFinal, entry.Name())
		if err != nil {
			continue
		}
		manifest, err := s.readManifest(dir, backupFinal)
		if err != nil {
			continue
		}
		out = append(out, backupFromManifest(manifest, dir))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// Load verifies every file referenced by the manifest against its recorded
// SHA-256 and returns the summary and manifest. Any mismatch, missing file, or
// filesystem escape fails the load.
func (s *FileBackupStore) Load(id string) (Backup, Manifest, error) {
	if !validPathComponent(id) {
		return Backup{}, Manifest{}, fmt.Errorf("maintenance: invalid backup id %q", id)
	}
	dir := filepath.Join(s.root, id)
	backupFinal, err := resolveDirFinal(dir, s.rootFinal, id)
	if err != nil {
		return Backup{}, Manifest{}, err
	}
	manifest, err := s.readManifest(dir, backupFinal)
	if err != nil {
		return Backup{}, Manifest{}, err
	}
	for _, item := range manifest.Items {
		if item.File == "" {
			continue
		}
		if !validPathComponent(item.File) {
			return Backup{}, Manifest{}, fmt.Errorf("maintenance: invalid manifest file name %q", item.File)
		}
		data, err := s.readConfinedFile(dir, item.File, backupFinal)
		if err != nil {
			return Backup{}, Manifest{}, err
		}
		if HashBytes(data) != item.SHA256 {
			return Backup{}, Manifest{}, fmt.Errorf("maintenance: backup %q: file %q failed integrity check", id, item.File)
		}
	}
	return backupFromManifest(manifest, dir), manifest, nil
}

// LoadFile returns the contents of a single file inside a backup. Only plain
// file names that resolve to a real, non-reparse file inside the backup
// directory are permitted.
func (s *FileBackupStore) LoadFile(backupID, name string) ([]byte, error) {
	if !validPathComponent(backupID) {
		return nil, fmt.Errorf("maintenance: invalid backup id %q", backupID)
	}
	if !validPathComponent(name) {
		return nil, fmt.Errorf("maintenance: invalid backup file name %q", name)
	}
	dir := filepath.Join(s.root, backupID)
	backupFinal, err := resolveDirFinal(dir, s.rootFinal, backupID)
	if err != nil {
		return nil, err
	}
	return s.readConfinedFile(dir, name, backupFinal)
}

// Remove deletes the stored backup with the given id. The id must be a single
// safe path component, and the directory must resolve inside the pinned root
// without being a reparse point. Removing an absent backup is a no-op.
func (s *FileBackupStore) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validPathComponent(id) {
		return fmt.Errorf("maintenance: invalid backup id %q", id)
	}
	dir := filepath.Join(s.root, id)
	if _, err := resolveDirFinal(dir, s.rootFinal, id); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.RemoveAll(dir)
}

// Prune removes backup directories whose manifest creation time is older than
// retentionDays before now.
func (s *FileBackupStore) Prune(now time.Time, retentionDays int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	cutoff := now.AddDate(0, 0, -retentionDays)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), tempDirPrefix) {
			continue
		}
		dir := filepath.Join(s.root, entry.Name())
		backupFinal, err := resolveDirFinal(dir, s.rootFinal, entry.Name())
		if err != nil {
			continue
		}
		manifest, err := s.readManifest(dir, backupFinal)
		if err != nil {
			continue
		}
		if manifest.CreatedAt.Before(cutoff) {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	return nil
}

// uniqueID returns a timestamped ID that does not collide with an existing
// directory under the store root.
func (s *FileBackupStore) uniqueID(now time.Time) string {
	for {
		n := backupSeq.Add(1)
		id := fmt.Sprintf("%s-%04d", now.Format("20060102-150405"), n)
		if _, err := os.Stat(filepath.Join(s.root, id)); os.IsNotExist(err) {
			return id
		}
	}
}

// validateBackupNames rejects any payload or manifest file name that is unsafe
// on Windows or ambiguous with another entry, and rejects manifest items that
// reference a file that was not supplied.
func validateBackupNames(files map[string][]byte, items []ManifestItem) error {
	seen := make(map[string]string, len(files))
	for name := range files {
		if err := validateBackupFileName(name); err != nil {
			return err
		}
		key := strings.ToLower(name)
		if prev, ok := seen[key]; ok {
			return fmt.Errorf("maintenance: backup file names %q and %q differ only by case", prev, name)
		}
		seen[key] = name
	}
	for _, item := range items {
		if item.File == "" {
			continue
		}
		if err := validateBackupFileName(item.File); err != nil {
			return err
		}
		if _, ok := files[item.File]; !ok {
			return fmt.Errorf("maintenance: manifest item references missing file %q", item.File)
		}
	}
	return nil
}

// validateBackupFileName rejects names that cannot be stored unambiguously on a
// Windows filesystem: path separators, "..", drive/absolute forms, the reserved
// manifest name, reserved DOS device names, trailing dots or spaces, and
// alternate-data-stream colon syntax.
func validateBackupFileName(name string) error {
	if name == "" {
		return fmt.Errorf("maintenance: empty backup file name")
	}
	if name == "." || name == ".." || strings.Contains(name, "..") {
		return fmt.Errorf("maintenance: invalid backup file name %q", name)
	}
	if strings.ContainsAny(name, `/\:`) {
		return fmt.Errorf("maintenance: invalid backup file name %q", name)
	}
	if filepath.VolumeName(name) != "" || filepath.IsAbs(name) {
		return fmt.Errorf("maintenance: invalid backup file name %q", name)
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return fmt.Errorf("maintenance: backup file name %q ends with a dot or space", name)
	}
	if reservedDeviceName(name) {
		return fmt.Errorf("maintenance: reserved device name %q", name)
	}
	if strings.EqualFold(name, manifestFileName) {
		return fmt.Errorf("maintenance: reserved file name %q", name)
	}
	return nil
}

// reservedDeviceName reports whether name, ignoring any extension, is a DOS
// device name that cannot be used as a normal file name on Windows.
func reservedDeviceName(name string) bool {
	base := name
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	switch strings.ToUpper(base) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

// buildManifestItems copies the supplied items, overwriting each referenced
// file's SHA-256 with the value computed from its bytes, and appends an entry
// for any stored file the caller did not describe so every file is verified.
func buildManifestItems(items []ManifestItem, hashes map[string]string) []ManifestItem {
	out := make([]ManifestItem, 0, len(hashes))
	seen := make(map[string]bool, len(hashes))
	for _, it := range items {
		item := it
		if item.File != "" {
			if h, ok := hashes[item.File]; ok {
				item.SHA256 = h
			}
			seen[item.File] = true
		}
		out = append(out, item)
	}
	for name, h := range hashes {
		if !seen[name] {
			out = append(out, ManifestItem{Kind: "file", File: name, SHA256: h})
		}
	}
	return out
}

// backupFromManifest reconstructs a summary record from a parsed manifest.
func backupFromManifest(manifest Manifest, dir string) Backup {
	return Backup{
		ID:          manifest.ID,
		ModuleID:    manifest.ModuleID,
		Description: manifest.Description,
		CreatedAt:   manifest.CreatedAt,
		Items:       len(manifest.Items),
		Dir:         dir,
	}
}

// writeManifest serializes the manifest into dir/manifest.json.
func writeManifest(dir string, manifest Manifest) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, manifestFileName), data, 0o644)
}

// readManifest parses dir/manifest.json without following reparse points.
func (s *FileBackupStore) readManifest(dir, backupFinal string) (Manifest, error) {
	f, err := openFileNoFollow(dir, manifestFileName, s.rootFinal, backupFinal)
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	var manifest Manifest
	if err := json.NewDecoder(f).Decode(&manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// readConfinedFile reads dir/name, refusing reparse points and any path that
// resolves outside the pinned root or the expected backup directory. It is
// implemented per-platform.
func (s *FileBackupStore) readConfinedFile(dir, name, backupFinal string) ([]byte, error) {
	f, err := openFileNoFollow(dir, name, s.rootFinal, backupFinal)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// validPathComponent reports whether name is a safe single path component: no
// path separators, no "..", and not absolute.
func validPathComponent(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.Contains(name, "..") {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	if filepath.VolumeName(name) != "" || filepath.IsAbs(name) {
		return false
	}
	return true
}
