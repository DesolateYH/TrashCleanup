package maintenance

import (
	"context"
	"testing"
)

type stubModule struct{ meta Meta }

func (s stubModule) Meta() Meta { return s.meta }
func (s stubModule) Scan(context.Context, *Env, ScanOptions, func(Progress)) (ModuleResult, error) {
	return ModuleResult{}, nil
}
func (s stubModule) Execute(context.Context, *Env, ExecuteRequest, func(Progress)) (Report, error) {
	return Report{}, nil
}
func (s stubModule) Preview(context.Context, *Env, ExecuteRequest) (string, error) { return "", nil }

func validMeta() Meta {
	return Meta{
		ID:      "system.a",
		Group:   GroupSystem,
		Name:    "A",
		Risk:    "low",
		Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
	}
}

func TestRegistryRejectsDuplicateIDs(t *testing.T) {
	meta := validMeta()
	if _, err := NewRegistry(stubModule{meta}, stubModule{meta}); err == nil {
		t.Fatal("duplicate module ID must fail")
	}
}

func TestStableIDIsStableAndDistinct(t *testing.T) {
	if StableID("a", "b") != StableID("a", "b") {
		t.Fatal("stable ID must be deterministic")
	}
	if StableID("a", "b") == StableID("a", "c") {
		t.Fatal("different parts must produce different IDs")
	}
}

func TestStableIDDoesNotCollideOnSeparator(t *testing.T) {
	if StableID("a", "b|c") == StableID("a|b", "c") {
		t.Fatal("separator inside a part must not produce an ambiguous ID")
	}
}

func TestRegistryRejectsInvalidMeta(t *testing.T) {
	cases := []struct {
		name string
		meta Meta
	}{
		{"empty ID", func() Meta { m := validMeta(); m.ID = ""; return m }()},
		{"ID missing group prefix", func() Meta { m := validMeta(); m.ID = "a"; return m }()},
		{"ID group mismatch", func() Meta { m := validMeta(); m.ID = "startup.a"; return m }()},
		{"unknown group", func() Meta { m := validMeta(); m.Group = "other"; m.ID = "other.a"; return m }()},
		{"unknown risk", func() Meta { m := validMeta(); m.Risk = "extreme"; return m }()},
		{"empty actions", func() Meta { m := validMeta(); m.Actions = nil; return m }()},
		{"empty action label", func() Meta { m := validMeta(); m.Actions = []ActionSpec{{Name: "clean"}}; return m }()},
		{"unknown option type", func() Meta {
			m := validMeta()
			m.Actions = []ActionSpec{{Name: "clean", Label: "清理", Options: []OptionSpec{{Key: "k", Type: "float"}}}}
			return m
		}()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewRegistry(stubModule{tc.meta}); err == nil {
				t.Fatalf("meta %+v must be rejected", tc.meta)
			}
		})
	}
}

func TestRegistryAcceptsValidMetaAndPreservesOrder(t *testing.T) {
	metas := []Meta{
		{ID: "system.a", Group: GroupSystem, Name: "A", Risk: "low", Actions: []ActionSpec{{Name: "clean", Label: "清理"}}},
		{ID: "files.b", Group: GroupFiles, Name: "B", Risk: "medium", Actions: []ActionSpec{{Name: "recycle", Label: "回收", Options: []OptionSpec{{Key: "permanent", Type: "bool", Default: "false"}}}}},
	}
	reg, err := NewRegistry(stubModule{metas[0]}, stubModule{metas[1]})
	if err != nil {
		t.Fatal(err)
	}
	list := reg.List()
	if len(list) != 2 || list[0].ID != "system.a" || list[1].ID != "files.b" {
		t.Fatalf("unexpected list: %+v", list)
	}
	if m, ok := reg.Get("files.b"); !ok || m.Meta().ID != "files.b" {
		t.Fatal("Get must return the registered module")
	}
	if _, ok := reg.Get("missing"); ok {
		t.Fatal("Get must return false for unknown ID")
	}
}

func TestRegistryAcceptsAllFourGroups(t *testing.T) {
	groups := []Group{GroupSystem, GroupStartup, GroupRegistry, GroupFiles}
	for _, g := range groups {
		meta := Meta{
			ID:      string(g) + ".m",
			Group:   g,
			Name:    "M",
			Risk:    "low",
			Actions: []ActionSpec{{Name: "clean", Label: "清理"}},
		}
		if _, err := NewRegistry(stubModule{meta}); err != nil {
			t.Fatalf("group %s must be accepted: %v", g, err)
		}
	}
}
