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
