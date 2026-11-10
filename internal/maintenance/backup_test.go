package maintenance

import (
	"os"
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
