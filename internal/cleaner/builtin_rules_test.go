package cleaner

import (
	"strings"
	"testing"

	"trashcleanup/assets"
	"trashcleanup/internal/config"
)

func TestBuiltinRulesLoadAndValidate(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) < 18 {
		t.Fatalf("expected at least 18 builtin rules, got %d", len(rules))
	}
	ids := map[string]bool{}
	counts := map[string]int{}
	hasRecycleBin := false
	for _, rule := range rules {
		if !rule.Builtin {
			t.Fatalf("rule %s must be builtin", rule.ID)
		}
		if ids[rule.ID] {
			t.Fatalf("duplicate rule id %s", rule.ID)
		}
		ids[rule.ID] = true
		counts[rule.Category]++
		if rule.Action == ActionEmptyRecycleBin {
			hasRecycleBin = true
		}
	}
	for _, category := range CategoryOrder {
		if counts[category] == 0 {
			t.Fatalf("category %s has no rules", category)
		}
	}
	if !hasRecycleBin {
		t.Fatal("recycle bin rule is missing")
	}
}

func TestBrowserRulesNeverTouchSensitiveData(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	banned := []string{"bookmark", "history", "cookie", "login data", "password", "web data"}
	for _, rule := range rules {
		if rule.Category != "browser" {
			continue
		}
		for _, path := range rule.Paths {
			lower := strings.ToLower(path)
			for _, word := range banned {
				if strings.Contains(lower, word) {
					t.Fatalf("browser rule %s points at sensitive data %q", rule.ID, path)
				}
			}
		}
	}
}

func TestExpandedBuiltinRulesExist(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Rule{}
	for _, rule := range rules {
		byID[rule.ID] = rule
	}
	expected := []string{
		"browser.brave", "browser.opera", "browser.vivaldi", "browser.chromium",
		"browser.librewolf", "browser.waterfox", "browser.edge.channels", "browser.chrome.channels",
		"app.slack", "app.teams.classic", "app.zoom", "app.spotify", "app.notion",
		"app.obsidian", "app.adobe.media", "app.office.filecache", "app.onedrive.logs",
		"app.dropbox.cache", "app.jetbrains", "app.vs.componentcache", "app.docker.logs",
		"app.npm", "app.yarn", "app.cargo", "app.conda", "app.nuget", "app.gradle",
		"app.maven", "app.go-mod", "app.pnpm", "app.steam", "app.epic", "app.battlenet",
		"app.gog", "app.ea",
		"system.shader.directx", "system.shader.nvidia", "system.shader.amd",
		"system.shader.intel", "system.crashdumps.user", "system.inetcache",
		"system.downloadedinstallations", "system.prefetch", "system.livekernel",
		"system.logs.cbs",
	}
	for _, id := range expected {
		if _, ok := byID[id]; !ok {
			t.Fatalf("missing rule %s", id)
		}
	}
}

func TestExpandedHighRiskRulesAreDefaultOff(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range rules {
		if rule.Risk != RiskLow && rule.EnabledByDefault {
			t.Fatalf("high/medium rule %s must be default-off", rule.ID)
		}
	}
}

func TestExpandedRulesAvoidPersonalData(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	banned := []string{
		"local storage", "indexeddb", "session storage", "service worker",
		"bookmark", "history", "cookie", "login data", "password", "web data",
	}
	for _, rule := range rules {
		if rule.Category != "browser" && rule.Category != "app" {
			continue
		}
		for _, path := range rule.Paths {
			lower := strings.ToLower(path)
			for _, word := range banned {
				if strings.Contains(lower, word) {
					t.Fatalf("rule %s points at personal data %q", rule.ID, path)
				}
			}
		}
	}
}

func TestAppRulesDoNotTargetCEFUserDataRoots(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	// Electron/CEF user-data roots contain profile state (Local Storage,
	// Session Storage, IndexedDB) that must never be cleaned as a whole.
	roots := []string{`\browser`, `\user data`}
	for _, rule := range rules {
		if rule.Category != "app" {
			continue
		}
		for _, path := range rule.Paths {
			trimmed := strings.TrimRight(strings.ReplaceAll(strings.ToLower(path), "/", `\`), `\`)
			for _, root := range roots {
				if strings.HasSuffix(trimmed, root) {
					t.Fatalf("app rule %s targets CEF user-data root %q", rule.ID, path)
				}
			}
		}
	}
}

func TestExpandedSystemRulesRequireAdmin(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Rule{}
	for _, rule := range rules {
		byID[rule.ID] = rule
	}
	for _, id := range []string{"system.prefetch", "system.livekernel", "system.logs.cbs"} {
		rule, ok := byID[id]
		if !ok {
			t.Fatalf("missing rule %s", id)
		}
		if !rule.RequiresAdmin {
			t.Fatalf("rule %s must require admin", id)
		}
		if rule.EnabledByDefault {
			t.Fatalf("rule %s must be default-off", id)
		}
	}
}

func TestBuiltinRuleDefaultsAndDisable(t *testing.T) {
	rules, err := LoadBuiltinRules(assets.Rules)
	if err != nil {
		t.Fatal(err)
	}
	disabled := config.Config{DisabledRules: []string{"system.logs"}}
	applied, err := ApplyConfig(rules, disabled)
	if err != nil {
		t.Fatal(err)
	}
	var logsRule, updateRule *Rule
	for i := range applied {
		if applied[i].ID == "system.logs" {
			logsRule = &applied[i]
		}
		if applied[i].ID == "system.update.cache" {
			updateRule = &applied[i]
		}
	}
	if logsRule == nil {
		t.Fatal("system.logs rule missing")
	}
	if logsRule.Enabled {
		t.Fatal("system.logs should be disabled by config")
	}
	if updateRule == nil || updateRule.EnabledByDefault {
		t.Fatal("system.update.cache should be default-disabled")
	}
}
