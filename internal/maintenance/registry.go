package maintenance

import (
	"fmt"
	"strings"
)

// Registry holds the set of registered maintenance modules, keyed by ID, in
// registration order.
type Registry struct {
	modules []Module
	metas   []Meta
	index   map[string]int
}

// NewRegistry validates each module's metadata and rejects duplicate IDs.
func NewRegistry(modules ...Module) (*Registry, error) {
	r := &Registry{index: map[string]int{}}
	for _, m := range modules {
		meta := m.Meta()
		if err := validateMeta(meta); err != nil {
			return nil, err
		}
		if _, ok := r.index[meta.ID]; ok {
			return nil, fmt.Errorf("模块 ID %q 重复", meta.ID)
		}
		r.index[meta.ID] = len(r.modules)
		r.modules = append(r.modules, m)
		r.metas = append(r.metas, meta)
	}
	return r, nil
}

// List returns module metadata in registration order.
func (r *Registry) List() []Meta {
	return append([]Meta{}, r.metas...)
}

// Get returns the module registered under id, if any.
func (r *Registry) Get(id string) (Module, bool) {
	i, ok := r.index[id]
	if !ok {
		return nil, false
	}
	return r.modules[i], true
}

func validateMeta(m Meta) error {
	switch m.Group {
	case GroupSystem, GroupStartup, GroupRegistry, GroupFiles:
	default:
		return fmt.Errorf("模块 %q: 未知 Group %q", m.ID, m.Group)
	}
	if m.ID == "" {
		return fmt.Errorf("模块 ID 不能为空")
	}
	if !strings.HasPrefix(m.ID, string(m.Group)+".") {
		return fmt.Errorf("模块 ID %q 必须以 %q 开头", m.ID, string(m.Group)+".")
	}
	switch m.Risk {
	case RiskLow, RiskMedium, RiskHigh:
	default:
		return fmt.Errorf("模块 %q: Risk 必须是 low/medium/high，实际 %q", m.ID, m.Risk)
	}
	if len(m.Actions) == 0 {
		return fmt.Errorf("模块 %q: Actions 不能为空", m.ID)
	}
	for _, a := range m.Actions {
		if strings.TrimSpace(a.Label) == "" {
			return fmt.Errorf("模块 %q: 动作 Label 不能为空", m.ID)
		}
		for _, o := range a.Options {
			switch o.Type {
			case OptionBool, OptionString, OptionInt:
			default:
				return fmt.Errorf("模块 %q: 选项 %q 的 Type 必须是 bool/string/int，实际 %q", m.ID, o.Key, o.Type)
			}
		}
	}
	return nil
}
