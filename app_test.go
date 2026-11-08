package main

import (
	"strings"
	"testing"
	"time"

	"trashcleanup/internal/cleaner"
	"trashcleanup/internal/config"
)

func TestNormalizeCustomRulesAssignsUniqueIDs(t *testing.T) {
	rules := normalizeCustomRules([]config.CustomRule{
		{Name: " 第一个 ", Paths: []string{"D:\\Cache"}},
		{Name: "第二个", Paths: []string{"D:\\Cache2"}},
		{ID: "user.1", Name: "保留", Paths: []string{"D:\\Cache3"}},
	})
	if len(rules) != 3 {
		t.Fatalf("got %d rules", len(rules))
	}
	if rules[0].Name != "第一个" || rules[1].Name != "第二个" {
		t.Fatalf("names not trimmed: %+v", rules)
	}
	if !strings.HasPrefix(rules[0].ID, "user.") || !strings.HasPrefix(rules[1].ID, "user.") {
		t.Fatalf("missing generated IDs: %+v", rules)
	}
	if rules[0].ID == rules[1].ID {
		t.Fatal("generated IDs must be unique")
	}
	if rules[2].ID != "user.1" {
		t.Fatalf("existing ID should be preserved, got %q", rules[2].ID)
	}
}

func TestBuildWarnings(t *testing.T) {
	rules := []cleaner.Rule{{ID: "admin", Name: "管理员项", RequiresAdmin: true, Enabled: true}}
	warnings := buildWarnings(false, rules, []string{"chrome.exe"})
	if len(warnings) != 2 {
		t.Fatalf("got %d warnings: %v", len(warnings), warnings)
	}
	joined := strings.Join(warnings, "|")
	if !strings.Contains(joined, "chrome.exe") || !strings.Contains(joined, "管理员") {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if got := buildWarnings(true, rules, nil); len(got) != 0 {
		t.Fatalf("admin should not get privilege warning: %v", got)
	}
}

func TestSessionAllowList(t *testing.T) {
	app := NewApp()
	path := `C:\Temp\movie.mp4`
	app.addSessionPaths([]string{path})
	if !app.sessionAllows(path, time.Now()) {
		t.Fatal("recently scanned file should be allowed")
	}
	if app.sessionAllows(path, time.Now().Add(2*time.Hour)) {
		t.Fatal("expired file should not be allowed")
	}
	if app.sessionAllows(`C:\Temp\other.mp4`, time.Now()) {
		t.Fatal("unknown file should not be allowed")
	}
}
