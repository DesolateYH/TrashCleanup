package maintenance

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMetaJSONUsesCamelCase(t *testing.T) {
	m := Meta{
		ID:             "system.a",
		Group:          GroupSystem,
		Name:           "A",
		Description:    "desc",
		Risk:           "low",
		RequiresAdmin:  true,
		DefaultScan:    true,
		SupportsBackup: true,
		Actions:        []ActionSpec{{Name: "clean", Label: "清理"}},
		Notice:         "不可恢复",
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, key := range []string{`"id"`, `"group"`, `"requiresAdmin"`, `"defaultScan"`, `"supportsBackup"`, `"actions"`, `"notice"`} {
		if !strings.Contains(s, key) {
			t.Fatalf("missing JSON key %s in %s", key, s)
		}
	}
	if strings.Contains(s, `"ID"`) || strings.Contains(s, `"RequiresAdmin"`) {
		t.Fatalf("unexpected capitalized key in %s", s)
	}
}

func TestItemJSONUsesCamelCase(t *testing.T) {
	item := Item{
		ID:                "x",
		Name:              "n",
		RequiresAdmin:     true,
		SelectedByDefault: true,
		Meta:              map[string]string{"k": "v"},
	}
	data, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, key := range []string{`"id"`, `"requiresAdmin"`, `"selectedByDefault"`, `"meta"`} {
		if !strings.Contains(s, key) {
			t.Fatalf("missing JSON key %s in %s", key, s)
		}
	}
}

func TestManifestRoundTrip(t *testing.T) {
	in := Manifest{
		Version:     1,
		ID:          "20261110-153000-1",
		ModuleID:    "registry.residue",
		CreatedAt:   time.Date(2026, 11, 10, 15, 30, 0, 0, time.UTC),
		Description: "desc",
		Items: []ManifestItem{{
			Kind: "registryKey", Hive: "HKLM", View: 64,
			Key: `Software\X`, File: "item-0001.json", SHA256: "abc",
		}},
	}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, key := range []string{`"version"`, `"moduleId"`, `"createdAt"`, `"items"`, `"kind"`, `"hive"`, `"view"`, `"key"`, `"file"`, `"sha256"`} {
		if !strings.Contains(s, key) {
			t.Fatalf("missing JSON key %s in %s", key, s)
		}
	}
	var out Manifest
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if out.Version != 1 || out.ID != in.ID || len(out.Items) != 1 || out.Items[0].Key != `Software\X` {
		t.Fatalf("round trip mismatch: %+v", out)
	}
}
