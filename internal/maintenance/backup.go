package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

// tempDirPrefix names the transient directories used while a backup is being
// written. Directories with this prefix are never treated as stored backups.
const tempDirPrefix = ".tmp-"

// backupSeq is a process-wide monotonic counter that disambiguates backups
// created within the same second. It is shared across FileBackupStore instances
// so IDs stay unique for the lifetime of the process.
var backupSeq atomic.Int64

// FileBackupStore persists backups on disk under a root directory and verifies
// their integrity on load. Backups are untrusted local data: the store verifies
// checksums but never interprets file contents; callers re-validate restore
// targets before writing anything back.
type FileBackupStore struct {
	root string
	mu   sync.Mutex
}

// NewFileBackupStore creates a store rooted at root, creating it if needed.
func NewFileBackupStore(root string) (*FileBackupStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &FileBackupStore{root: root}, nil
}

// HashBytes returns the lowercase hex-encoded SHA-256 of data.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Create writes the given files into a new backup directory under the store
// root, records each file's SHA-256 in a manifest, and atomically publishes the
// directory. Any file name containing a path separator or ".." is rejected.
func (s *FileBackupStore) Create(moduleID, description string, files map[string][]byte, items []ManifestItem) (Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for name := range files {
		if !validPathComponent(name) {
			return Backup{}, fmt.Errorf("maintenance: invalid backup file name %q", name)
		}
	}
	for _, it := range items {
		if it.File != "" && !validPathComponent(it.File) {
			return Backup{}, fmt.Errorf("maintenance: invalid manifest file name %q", it.File)
		}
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
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), tempDirPrefix) {
			continue
		}
		dir := filepath.Join(s.root, entry.Name())
		manifest, err := readManifest(dir)
		if err != nil {
			continue
		}
		out = append(out, backupFromManifest(manifest, dir))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// Load verifies every file referenced by the manifest against its recorded
// SHA-256 and returns the summary and manifest. Any mismatch fails the load.
func (s *FileBackupStore) Load(id string) (Backup, Manifest, error) {
	if !validPathComponent(id) {
		return Backup{}, Manifest{}, fmt.Errorf("maintenance: invalid backup id %q", id)
	}
	dir := filepath.Join(s.root, id)
	manifest, err := readManifest(dir)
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
		data, err := os.ReadFile(filepath.Join(dir, item.File))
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
// file names that resolve inside the backup directory are permitted.
func (s *FileBackupStore) LoadFile(backupID, name string) ([]byte, error) {
	if !validPathComponent(backupID) {
		return nil, fmt.Errorf("maintenance: invalid backup id %q", backupID)
	}
	if !validPathComponent(name) {
		return nil, fmt.Errorf("maintenance: invalid backup file name %q", name)
	}
	dir := filepath.Join(s.root, backupID)
	full := filepath.Join(dir, name)
	if !pathWithin(dir, full) {
		return nil, fmt.Errorf("maintenance: file %q escapes backup directory", name)
	}
	return os.ReadFile(full)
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
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), tempDirPrefix) {
			continue
		}
		dir := filepath.Join(s.root, entry.Name())
		manifest, err := readManifest(dir)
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
	return os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o644)
}

// readManifest parses dir/manifest.json.
func readManifest(dir string) (Manifest, error) {
	var manifest Manifest
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return Manifest{}, err
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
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

// pathWithin reports whether full is dir or a descendant of dir.
func pathWithin(dir, full string) bool {
	rel, err := filepath.Rel(dir, full)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
