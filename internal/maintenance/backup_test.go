package maintenance

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupStoreVerifiesTamperedFile(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("{}")
	b, err := store.Create("registry.residue", "test", map[string][]byte{"item-0001.json": data},
		[]ManifestItem{{Kind: "registryValue", File: "item-0001.json", SHA256: HashBytes(data)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.Dir, "item-0001.json"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Load(b.ID); err == nil {
		t.Fatal("tampered backup must fail to load")
	}
}

func TestBackupStoreRejectsPathTraversal(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create("m", "d", map[string][]byte{"../evil": []byte("x")}, nil); err == nil {
		t.Fatal("path traversal file name must be rejected")
	}
}

func TestBackupStoreLoadRoundTrip(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"k":"v"}`)
	b, err := store.Create("m", "d", map[string][]byte{"a.json": data}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, manifest, err := store.Load(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ID != b.ID {
		t.Fatalf("manifest id %q != backup id %q", manifest.ID, b.ID)
	}
	got, err := store.LoadFile(b.ID, "a.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("LoadFile mismatch: got %q, want %q", got, data)
	}
	if _, err := store.LoadFile(b.ID, "../evil"); err == nil {
		t.Fatal("LoadFile must reject traversal")
	}
}

func TestBackupStoreList(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.json", "b.json"} {
		if _, err := store.Create("m", "d", map[string][]byte{name: []byte("x")}, nil); err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("want 2 backups, got %d", len(list))
	}
}

func TestBackupStorePruneRemovesExpired(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("x")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// retentionDays=0 makes the cutoff "now"; the backup was created a moment
	// earlier and is therefore expired.
	if err := store.Prune(time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.Dir); !os.IsNotExist(err) {
		t.Fatalf("expired backup dir should be removed: %v", err)
	}
}

func TestBackupStorePruneKeepsRecent(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("x")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A large retention window keeps the just-created backup.
	if err := store.Prune(time.Now(), 365); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.Dir); err != nil {
		t.Fatalf("recent backup should remain: %v", err)
	}
}

func TestCreateRejectsReservedManifestName(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"manifest.json", "MANIFEST.JSON"} {
		if _, err := store.Create("m", "d", map[string][]byte{name: []byte("x")}, nil); err == nil {
			t.Fatalf("payload name %q must be rejected", name)
		}
	}
	// Also reject a manifest item whose File is the reserved name.
	if _, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("x")},
		[]ManifestItem{{File: "manifest.json"}}); err == nil {
		t.Fatal("manifest item referencing manifest.json must be rejected")
	}
}

func TestCreateRejectsMissingReferencedFile(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("x")},
		[]ManifestItem{{Kind: "registryValue", File: "b.json"}}); err == nil {
		t.Fatal("manifest item referencing a missing file must be rejected")
	}
}

func TestCreateRejectsCaseInsensitiveAlias(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"a.json": []byte("one"), "A.JSON": []byte("two")}
	if _, err := store.Create("m", "d", files, nil); err == nil {
		t.Fatal("case-insensitive duplicate payload names must be rejected")
	}
}

func TestCreateRejectsReservedDeviceName(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"CON", "con.txt", "NUL", "COM1", "LPT9"} {
		if _, err := store.Create("m", "d", map[string][]byte{name: []byte("x")}, nil); err == nil {
			t.Fatalf("reserved device name %q must be rejected", name)
		}
	}
}

func TestCreateRejectsTrailingDotOrSpace(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.json.", "a.json "} {
		if _, err := store.Create("m", "d", map[string][]byte{name: []byte("x")}, nil); err == nil {
			t.Fatalf("name %q ending in dot or space must be rejected", name)
		}
	}
}

func TestCreateRejectsAlternateDataStream(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create("m", "d", map[string][]byte{"a.json:stream": []byte("x")}, nil); err == nil {
		t.Fatal("alternate-data-stream syntax must be rejected")
	}
}

func TestLoadFileRejectsReparsePoint(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Create("m", "d", map[string][]byte{"real.txt": []byte("real")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(external, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(b.Dir, "a.json")
	if err := os.Symlink(external, link); err != nil {
		t.Skipf("symlink creation not permitted in this environment: %v", err)
	}
	if _, err := store.LoadFile(b.ID, "a.json"); err == nil {
		t.Fatal("LoadFile must reject a reparse point")
	}
}

func TestLoadRejectsReparsePoint(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("x")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(external, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(b.Dir, "a.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(b.Dir, "a.json")); err != nil {
		t.Skipf("symlink creation not permitted in this environment: %v", err)
	}
	if _, _, err := store.Load(b.ID); err == nil {
		t.Fatal("Load must reject a reparse point")
	}
}

func TestLoadFileRejectsJunctionBackupDir(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("x")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "a.json"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Replace the backup directory with a junction pointing outside the store
	// root. Junctions require no elevation, so this runs where symlinks cannot.
	if err := os.RemoveAll(b.Dir); err != nil {
		t.Fatal(err)
	}
	if err := makeJunction(b.Dir, external); err != nil {
		t.Skipf("junction creation not permitted in this environment: %v", err)
	}
	if _, err := store.LoadFile(b.ID, "a.json"); err == nil {
		t.Fatal("LoadFile must reject a junction backup directory")
	}
}

func TestLoadFileRejectsReplacedRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "store")
	store, err := NewFileBackupStore(root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("real")}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Build an external tree that mimics the store layout, then replace the store
	// root with a junction pointing at it. The pinned root path must reject the
	// read even though the external file is a regular file in the redirect target.
	external := filepath.Join(parent, "external")
	if err := os.MkdirAll(filepath.Join(external, b.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, b.ID, "a.json"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := makeJunction(root, external); err != nil {
		t.Skipf("junction creation not permitted in this environment: %v", err)
	}

	if _, err := store.LoadFile(b.ID, "a.json"); err == nil {
		t.Fatal("LoadFile must reject a root replaced by a junction")
	}
}

func TestLoadFileRejectsCrossBackupSwap(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("from-a")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("from-b")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatal("expected distinct backup IDs")
	}
	// Replace backup A's directory with a junction to backup B's directory, then
	// assert that loading a file "from A" fails rather than reading B's file.
	if err := os.RemoveAll(a.Dir); err != nil {
		t.Fatal(err)
	}
	if err := makeJunction(a.Dir, b.Dir); err != nil {
		t.Skipf("junction creation not permitted in this environment: %v", err)
	}
	if _, err := store.LoadFile(a.ID, "a.json"); err == nil {
		t.Fatal("LoadFile must reject a backup directory swapped to another backup")
	}
}

func TestBackupStoreRemoveDeletesOnlyRequestedBackup(t *testing.T) {
	store, err := NewFileBackupStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := store.Create("m", "d", map[string][]byte{"a.json": []byte("a")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Create("m", "d", map[string][]byte{"b.json": []byte("b")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.Dir); !os.IsNotExist(err) {
		t.Fatalf("removed backup directory must be gone, stat err = %v", err)
	}
	if _, err := os.Stat(b.Dir); err != nil {
		t.Fatalf("unrelated backup must remain: %v", err)
	}
	list, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("unexpected remaining backups: %+v", list)
	}
	if err := store.Remove("../evil"); err == nil {
		t.Fatal("Remove must reject path traversal IDs")
	}
	if err := store.Remove(a.ID); err != nil {
		t.Fatalf("removing an absent backup must be a no-op: %v", err)
	}
}

// makeJunction creates a directory junction (mount point) using mklink /J,
// which does not require elevation unlike symbolic links.
func makeJunction(link, target string) error {
	cmd := exec.Command("cmd", "/c", "mklink", "/J", link, target)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("mklink /J failed: %v: %s", err, out)
	}
	return nil
}
