package cleaner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"trashcleanup/internal/config"
)

const validRulesJSON = `{
  "rules": [
    {
      "id": "system.temp",
      "category": "system",
      "name": "临时文件",
      "description": "测试规则",
      "action": "delete",
      "paths": ["%TEMP%"],
      "include": ["**/*"],
      "exclude": [],
      "deleteMode": "contents",
      "requiresAdmin": false,
      "risk": "low",
      "enabledByDefault": true
    }
  ]
}`

func ruleFS() fstest.MapFS {
	return fstest.MapFS{
		"rules/system.json":  &fstest.MapFile{Data: []byte(validRulesJSON)},
		"rules/browser.json": &fstest.MapFile{Data: []byte(`{"rules":[]}`)},
		"rules/app.json":     &fstest.MapFile{Data: []byte(`{"rules":[]}`)},
	}
}

func TestLoadBuiltinRules(t *testing.T) {
	rules, err := LoadBuiltinRules(ruleFS())
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 1 || rules[0].ID != "system.temp" || !rules[0].Builtin || !rules[0].Enabled {
		t.Fatalf("unexpected rules: %+v", rules)
	}
}

func TestLoadBuiltinRulesRejectsDuplicateIDs(t *testing.T) {
	fsys := ruleFS()
	fsys["rules/app.json"] = &fstest.MapFile{Data: []byte(validRulesJSON)}
	if _, err := LoadBuiltinRules(fsys); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
}

func TestLoadBuiltinRulesRejectsInvalidCategory(t *testing.T) {
	fsys := ruleFS()
	fsys["rules/system.json"] = &fstest.MapFile{Data: []byte(`{"rules":[{"id":"x","category":"nope","name":"x","action":"delete","paths":["%TEMP%"],"deleteMode":"contents","risk":"low"}]}`)}
	if _, err := LoadBuiltinRules(fsys); err == nil {
		t.Fatal("expected invalid category error")
	}
}

func TestApplyConfigDisablesRulesAndAddsCustom(t *testing.T) {
	builtin := []Rule{
		{ID: "system.temp", Category: "system", Name: "a", Action: ActionDelete, Paths: []string{`C:\Temp`}, DeleteMode: DeleteContents, Risk: RiskLow, EnabledByDefault: true},
		{ID: "system.logs", Category: "system", Name: "b", Action: ActionDelete, Paths: []string{`C:\Logs`}, DeleteMode: DeleteContents, Risk: RiskMedium, EnabledByDefault: true},
	}
	cfg := config.Config{
		DisabledRules: []string{"system.logs"},
		CustomRules: []config.CustomRule{{
			ID: "user.1", Name: "自定义", Paths: []string{`D:\Cache`}, Enabled: true,
		}},
	}
	rules, err := ApplyConfig(builtin, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 3 {
		t.Fatalf("got %d rules, want 3", len(rules))
	}
	if !rules[0].Enabled || rules[1].Enabled {
		t.Fatalf("disabled rules not applied: %+v", rules)
	}
	custom := rules[2]
	if custom.Builtin || custom.Category != "app" || custom.DeleteMode != DeleteContents || custom.Risk != RiskMedium {
		t.Fatalf("custom rule not normalized: %+v", custom)
	}
}

func TestApplyConfigExplicitlyEnablesDefaultOffRule(t *testing.T) {
	builtin := []Rule{{
		ID: "system.logs", Category: "system", Name: "日志",
		Action: ActionDelete, Paths: []string{`C:\Logs`},
		DeleteMode: DeleteContents, Risk: RiskMedium, EnabledByDefault: false,
	}}
	rules, err := ApplyConfig(builtin, config.Config{EnabledRules: []string{"system.logs"}})
	if err != nil {
		t.Fatal(err)
	}
	if !rules[0].Enabled {
		t.Fatal("default-off rule should be enabled by explicit override")
	}
}

func TestExpandRulePathsExpandsEnvAndWildcard(t *testing.T) {
	base := t.TempDir()
	t.Setenv("TRASH_TEST_PROFILES", filepath.Join(base, "profiles"))
	for _, name := range []string{"A", "B"} {
		if err := os.MkdirAll(filepath.Join(base, "profiles", name, "Cache"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	rule := Rule{
		Paths: []string{filepath.Join("%TRASH_TEST_PROFILES%", "*", "Cache")},
	}
	paths, err := ExpandRulePaths(rule)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("got %d paths, want 2: %v", len(paths), paths)
	}
}
