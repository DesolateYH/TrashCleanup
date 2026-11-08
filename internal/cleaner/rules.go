package cleaner

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"trashcleanup/internal/config"
	"trashcleanup/internal/safety"
)

type rulesFile struct {
	Rules []Rule `json:"rules"`
}

func LoadBuiltinRules(fsys fs.FS) ([]Rule, error) {
	files := []string{"rules/system.json", "rules/browser.json", "rules/app.json"}
	var out []Rule
	seen := map[string]bool{}
	for _, name := range files {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("读取 %s: %w", name, err)
		}
		var parsed rulesFile
		if err := json.Unmarshal(data, &parsed); err != nil {
			return nil, fmt.Errorf("解析 %s: %w", name, err)
		}
		for _, rule := range parsed.Rules {
			rule.Builtin = true
			rule.Enabled = rule.EnabledByDefault
			if err := rule.ValidateBasic(); err != nil {
				return nil, fmt.Errorf("%s 规则 %q: %w", name, rule.ID, err)
			}
			if seen[rule.ID] {
				return nil, fmt.Errorf("重复规则 ID: %s", rule.ID)
			}
			seen[rule.ID] = true
			out = append(out, rule)
		}
	}
	return out, nil
}

func (r Rule) ValidateBasic() error {
	if strings.TrimSpace(r.ID) == "" {
		return fmt.Errorf("规则 ID 不能为空")
	}
	if _, ok := CategoryNames[r.Category]; !ok {
		return fmt.Errorf("未知分类 %q", r.Category)
	}
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("规则名称不能为空")
	}
	switch r.Action {
	case ActionDelete:
		if len(r.Paths) == 0 {
			return fmt.Errorf("清理规则必须至少配置一个路径")
		}
		if r.DeleteMode != DeleteContents && r.DeleteMode != DeleteFiles {
			return fmt.Errorf("未知删除模式 %q", r.DeleteMode)
		}
	case ActionEmptyRecycleBin:
		// 回收站规则不使用路径与删除模式。
	default:
		return fmt.Errorf("未知动作 %q", r.Action)
	}
	switch r.Risk {
	case RiskLow, RiskMedium, RiskHigh:
	default:
		return fmt.Errorf("未知风险等级 %q", r.Risk)
	}
	return nil
}

func ApplyConfig(builtin []Rule, cfg config.Config) ([]Rule, error) {
	disabled := map[string]bool{}
	for _, id := range cfg.DisabledRules {
		disabled[id] = true
	}
	enabledOverrides := map[string]bool{}
	for _, id := range cfg.EnabledRules {
		enabledOverrides[id] = true
	}
	out := make([]Rule, 0, len(builtin)+len(cfg.CustomRules))
	seen := map[string]bool{}
	for _, rule := range builtin {
		rule.Builtin = true
		rule.Enabled = !disabled[rule.ID] && (rule.EnabledByDefault || enabledOverrides[rule.ID])
		out = append(out, rule)
		seen[rule.ID] = true
	}
	for _, custom := range cfg.CustomRules {
		rule, err := CustomRuleToRule(custom)
		if err != nil {
			return nil, err
		}
		if seen[rule.ID] {
			return nil, fmt.Errorf("重复规则 ID: %s", rule.ID)
		}
		seen[rule.ID] = true
		out = append(out, rule)
	}
	return out, nil
}

func CustomRuleToRule(custom config.CustomRule) (Rule, error) {
	rule := Rule{
		ID:               strings.TrimSpace(custom.ID),
		Category:         "app",
		Name:             strings.TrimSpace(custom.Name),
		Description:      "用户自定义清理目录",
		Action:           ActionDelete,
		Paths:            custom.Paths,
		Include:          custom.Include,
		Exclude:          custom.Exclude,
		DeleteMode:       DeleteMode(custom.DeleteMode),
		Risk:             RiskLevel(custom.Risk),
		EnabledByDefault: custom.Enabled,
		Builtin:          false,
		Enabled:          custom.Enabled,
	}
	if rule.DeleteMode == "" {
		rule.DeleteMode = DeleteContents
	}
	if rule.Risk == "" {
		rule.Risk = RiskMedium
	}
	if len(rule.Include) == 0 {
		rule.Include = []string{"**/*"}
	}
	if rule.Exclude == nil {
		rule.Exclude = []string{}
	}
	if !strings.HasPrefix(rule.ID, "user.") {
		return Rule{}, fmt.Errorf("自定义规则 ID 必须以 user. 开头: %q", rule.ID)
	}
	if err := rule.ValidateBasic(); err != nil {
		return Rule{}, fmt.Errorf("自定义规则 %q: %w", rule.Name, err)
	}
	return rule, nil
}

func ExpandRulePaths(rule Rule) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, pattern := range rule.Paths {
		expanded, err := safety.ExpandWildcardPath(pattern)
		if err != nil {
			return nil, fmt.Errorf("展开路径 %q: %w", pattern, err)
		}
		for _, path := range expanded {
			key := strings.ToLower(filepath.Clean(path))
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, path)
		}
	}
	return out, nil
}

func matchesRuleFile(rule Rule, root, target string) bool {
	if rule.DeleteMode == DeleteContents {
		return true
	}
	if len(rule.Include) == 0 {
		return true
	}
	if root == "" {
		base := filepath.Base(target)
		return safety.MatchAny(rule.Include, filepath.ToSlash(target)) || safety.MatchAny(rule.Include, base)
	}
	return safety.MatchRulePath(rule.Include, root, target)
}
