package maintenance

import (
	"testing"
	"time"
)

func TestSessionAllowsOnlyScannedItem(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	s := NewSession(time.Hour, func() time.Time { return now })
	s.Put("m", []Item{{ID: "a"}, {ID: "b"}})
	if !s.Allows("m", "a", now) {
		t.Fatal("scanned item must be allowed")
	}
	if s.Allows("m", "c", now) {
		t.Fatal("unknown item must be rejected")
	}
	if s.Allows("other", "a", now) {
		t.Fatal("module isolation must be enforced")
	}
	if s.Allows("m", "a", now.Add(2*time.Hour)) {
		t.Fatal("expired item must be rejected")
	}
}

func TestSessionPutReplacesModuleItems(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	s := NewSession(time.Hour, func() time.Time { return now })
	s.Put("m", []Item{{ID: "old"}})
	s.Put("m", []Item{{ID: "new", Name: "new item"}})

	if _, ok := s.Get("m", "old"); ok {
		t.Fatal("previous module result must be replaced")
	}
	got, ok := s.Get("m", "new")
	if !ok {
		t.Fatal("replacement item must be retrievable")
	}
	if got.Name != "new item" {
		t.Fatalf("Get() returned item %q, want %q", got.Name, "new item")
	}
}

func TestSessionClearRemovesOnlyRequestedModule(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	s := NewSession(time.Hour, func() time.Time { return now })
	s.Put("m", []Item{{ID: "a"}})
	s.Put("other", []Item{{ID: "a"}})

	s.Clear("m")
	if _, ok := s.Get("m", "a"); ok {
		t.Fatal("cleared module item must not be retrievable")
	}
	if _, ok := s.Get("other", "a"); !ok {
		t.Fatal("clearing one module must preserve other modules")
	}
}
