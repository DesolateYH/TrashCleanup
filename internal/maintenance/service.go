package maintenance

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// sessionTTL bounds how long a scan result may be used for execution.
const sessionTTL = time.Hour

// defaultOlderThanDays is used when the scan request does not specify a
// retention window for file-organization modules.
const defaultOlderThanDays = 90

// Service orchestrates the registered maintenance modules: it runs scans,
// records their items in a session, and forwards validated execution and
// preview requests to the owning module.
type Service struct {
	env      *Env
	registry *Registry
	session  *Session
}

// NewService validates the module registry and returns a Service. A nil Env is
// rejected so callers cannot construct a service that panics on first use.
func NewService(env *Env, modules ...Module) (*Service, error) {
	if env == nil {
		return nil, errors.New("维护服务: Env 不能为空")
	}
	registry, err := NewRegistry(modules...)
	if err != nil {
		return nil, err
	}
	now := env.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		env:      env,
		registry: registry,
		session:  NewSession(sessionTTL, now),
	}, nil
}

// Modules returns the registered module metadata in registration order.
func (s *Service) Modules() []Meta {
	return s.registry.List()
}

// Scan runs the requested modules sequentially. An empty module list selects
// every module whose metadata has DefaultScan set. Results are written to the
// execution session as they are produced.
func (s *Service) Scan(ctx context.Context, req MaintenanceScanRequest, progress func(Progress)) (ScanResult, error) {
	if progress == nil {
		progress = func(Progress) {}
	}
	modules, err := s.scanModules(req.Modules)
	if err != nil {
		return ScanResult{}, err
	}
	opts, err := s.scanOptions(req)
	if err != nil {
		return ScanResult{}, err
	}

	start := time.Now()
	result := ScanResult{
		Modules:  []ModuleResult{},
		Warnings: []string{},
		Errors:   []string{},
	}
	for _, module := range modules {
		if ctx.Err() != nil {
			result.Canceled = true
			break
		}
		meta := module.Meta()
		moduleProgress := func(p Progress) {
			p.ModuleID = meta.ID
			p.Phase = "scan"
			progress(p)
		}
		moduleResult, scanErr := module.Scan(ctx, s.env, opts, moduleProgress)
		if ctx.Err() != nil {
			result.Canceled = true
			if scanErr != nil {
				// The module observed the cancellation and returned no usable
				// result; do not publish a partial module.
				break
			}
		}
		if scanErr != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("模块 %q 扫描失败: %v", meta.ID, scanErr))
		}

		moduleResult.ModuleID = meta.ID
		moduleResult.Meta = meta
		result.Modules = append(result.Modules, moduleResult)
		result.TotalBytes += moduleResult.Bytes
		result.TotalItems += moduleResult.ItemCount
		result.Warnings = append(result.Warnings, moduleResult.Warnings...)
		result.Errors = append(result.Errors, moduleResult.Errors...)
		if !s.env.IsAdmin {
			if meta.RequiresAdmin {
				result.AdminRequired = true
			}
			for _, item := range moduleResult.Items {
				if item.RequiresAdmin {
					result.AdminRequired = true
					break
				}
			}
		}
		s.session.Put(meta.ID, moduleResult.Items)
		if result.Canceled {
			break
		}
	}
	result.DurationMS = time.Since(start).Milliseconds()
	return result, nil
}

// Preview validates the request and asks the module for the confirmation text.
// It never executes anything.
func (s *Service) Preview(ctx context.Context, req ExecuteRequest) (string, error) {
	module, _, err := s.validateRequest(req)
	if err != nil {
		return "", err
	}
	if err := s.requireSessionItems(req.ModuleID, req.ItemIDs); err != nil {
		return "", err
	}
	return module.Preview(ctx, s.env, req)
}

// Execute validates the request, filters the selected items through the scan
// session and administrator checks, and runs the module.
func (s *Service) Execute(ctx context.Context, req ExecuteRequest, progress func(Progress)) (Report, error) {
	if progress == nil {
		progress = func(Progress) {}
	}
	module, _, err := s.validateRequest(req)
	if err != nil {
		return Report{}, err
	}

	start := time.Now()
	report := Report{
		ModuleID: req.ModuleID,
		Action:   req.Action,
		Warnings: []string{},
		Skipped:  []SkippedItem{},
		Errors:   []string{},
	}

	meta := module.Meta()
	itemIDs := make([]string, 0, len(req.ItemIDs))
	seen := make(map[string]bool, len(req.ItemIDs))
	for _, id := range req.ItemIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if !s.session.Allows(req.ModuleID, id, s.now()) {
			report.Errors = append(report.Errors, fmt.Sprintf("条目 %q 不在本次扫描结果中", id))
			continue
		}
		item, ok := s.session.Get(req.ModuleID, id)
		if !ok {
			report.Errors = append(report.Errors, fmt.Sprintf("条目 %q 不在本次扫描结果中", id))
			continue
		}
		if !s.env.IsAdmin && (meta.RequiresAdmin || item.RequiresAdmin) {
			report.Skipped = append(report.Skipped, SkippedItem{ID: id, Reason: "requires_admin"})
			continue
		}
		itemIDs = append(itemIDs, id)
	}

	if len(itemIDs) == 0 {
		report.DurationMS = time.Since(start).Milliseconds()
		return report, nil
	}

	moduleReq := req
	moduleReq.ItemIDs = itemIDs
	moduleProgress := func(p Progress) {
		p.ModuleID = req.ModuleID
		p.Phase = "execute"
		progress(p)
	}
	moduleReport, execErr := module.Execute(ctx, s.env, moduleReq, moduleProgress)

	moduleReport.Skipped = append(report.Skipped, moduleReport.Skipped...)
	moduleReport.Errors = append(report.Errors, moduleReport.Errors...)
	moduleReport.Warnings = append(report.Warnings, moduleReport.Warnings...)
	if moduleReport.Skipped == nil {
		moduleReport.Skipped = []SkippedItem{}
	}
	if moduleReport.Errors == nil {
		moduleReport.Errors = []string{}
	}
	if moduleReport.Warnings == nil {
		moduleReport.Warnings = []string{}
	}
	moduleReport.ModuleID = req.ModuleID
	moduleReport.Action = req.Action
	if ctx.Err() != nil {
		moduleReport.Canceled = true
	}
	if moduleReport.DurationMS == 0 {
		moduleReport.DurationMS = time.Since(start).Milliseconds()
	}
	if execErr != nil {
		if errors.Is(execErr, context.Canceled) || errors.Is(execErr, context.DeadlineExceeded) || ctx.Err() != nil {
			moduleReport.Canceled = true
			return moduleReport, nil
		}
		return moduleReport, execErr
	}
	return moduleReport, nil
}

// Backups lists the stored backups.
func (s *Service) Backups() ([]Backup, error) {
	if s.env.Backups == nil {
		return nil, errors.New("维护服务: 备份存储未配置")
	}
	return s.env.Backups.List()
}

// DeleteBackup removes a stored backup. Unknown IDs are rejected so a typo in
// the UI cannot silently report success; the store itself treats removal of an
// already-absent directory as a no-op.
func (s *Service) DeleteBackup(id string) error {
	if s.env.Backups == nil {
		return errors.New("维护服务: 备份存储未配置")
	}
	backups, err := s.env.Backups.List()
	if err != nil {
		return err
	}
	for _, backup := range backups {
		if backup.ID == id {
			return s.env.Backups.Remove(id)
		}
	}
	return fmt.Errorf("维护删除: 备份 %q 不存在", id)
}

// RestoreBackup loads and verifies a backup, then dispatches the restore to the
// owning module. A backup for an unknown module, or a module that does not
// implement BackupRestorer, is rejected.
func (s *Service) RestoreBackup(ctx context.Context, id string) (Report, error) {
	if s.env.Backups == nil {
		return Report{}, errors.New("维护服务: 备份存储未配置")
	}
	backup, manifest, err := s.env.Backups.Load(id)
	if err != nil {
		return Report{}, err
	}
	if backup.ID != id {
		return Report{}, fmt.Errorf("维护恢复: 备份 ID %q 与请求 %q 不一致", backup.ID, id)
	}
	if manifest.ModuleID != backup.ModuleID {
		return Report{}, fmt.Errorf("维护恢复: 备份 %q 的模块信息不一致", id)
	}
	module, ok := s.registry.Get(backup.ModuleID)
	if !ok {
		return Report{}, fmt.Errorf("维护恢复: 模块 %q 未注册", backup.ModuleID)
	}
	restorer, ok := module.(BackupRestorer)
	if !ok {
		return Report{}, fmt.Errorf("维护恢复: 模块 %q 不支持恢复", backup.ModuleID)
	}
	report, err := restorer.Restore(ctx, s.env, backup, manifest)
	if report.ModuleID == "" {
		report.ModuleID = backup.ModuleID
	}
	if report.BackupID == "" {
		report.BackupID = backup.ID
	}
	if report.Skipped == nil {
		report.Skipped = []SkippedItem{}
	}
	if report.Errors == nil {
		report.Errors = []string{}
	}
	return report, err
}

// scanModules resolves the requested module IDs, or the DefaultScan set when
// the request is empty, and returns them in registration order.
func (s *Service) scanModules(ids []string) ([]Module, error) {
	requested := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		for _, meta := range s.registry.List() {
			if meta.DefaultScan {
				requested[meta.ID] = true
			}
		}
	} else {
		for _, id := range ids {
			if _, ok := s.registry.Get(id); !ok {
				return nil, fmt.Errorf("维护扫描: 未知模块 %q", id)
			}
			requested[id] = true
		}
	}
	modules := make([]Module, 0, len(requested))
	for _, meta := range s.registry.List() {
		if !requested[meta.ID] {
			continue
		}
		module, ok := s.registry.Get(meta.ID)
		if !ok {
			continue
		}
		modules = append(modules, module)
	}
	return modules, nil
}

// scanOptions builds the per-scan context, applying the request's options and
// the service defaults.
func (s *Service) scanOptions(req MaintenanceScanRequest) (ScanOptions, error) {
	opts := ScanOptions{
		IsAdmin:               s.env.IsAdmin,
		Exclusions:            append([]string{}, s.env.Exclusions...),
		Roots:                 append([]string{}, req.Roots...),
		OlderThanDays:         defaultOlderThanDays,
		IncludeMicrosoftTasks: req.Options["includeMicrosoftTasks"] == "true",
	}
	if raw, ok := req.Options["olderThanDays"]; ok && strings.TrimSpace(raw) != "" {
		days, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || days <= 0 {
			return ScanOptions{}, fmt.Errorf("维护扫描: olderThanDays 必须是正整数，实际 %q", raw)
		}
		opts.OlderThanDays = days
	}
	return opts, nil
}

// validateRequest resolves the module, action and option set of an execution
// request without touching any item.
func (s *Service) validateRequest(req ExecuteRequest) (Module, ActionSpec, error) {
	module, ok := s.registry.Get(req.ModuleID)
	if !ok {
		return nil, ActionSpec{}, fmt.Errorf("维护执行: 未知模块 %q", req.ModuleID)
	}
	meta := module.Meta()
	var action ActionSpec
	found := false
	for _, candidate := range meta.Actions {
		if candidate.Name == req.Action {
			action = candidate
			found = true
			break
		}
	}
	if !found {
		return nil, ActionSpec{}, fmt.Errorf("维护执行: 模块 %q 不支持动作 %q", req.ModuleID, req.Action)
	}
	if err := validateOptions(action, req.Options); err != nil {
		return nil, ActionSpec{}, err
	}
	return module, action, nil
}

// validateOptions rejects option keys an action did not declare and values that
// do not match the declared type. An empty value means "use the default" and is
// accepted for every type.
func validateOptions(action ActionSpec, options map[string]string) error {
	if len(options) == 0 {
		return nil
	}
	specs := make(map[string]OptionSpec, len(action.Options))
	for _, spec := range action.Options {
		specs[spec.Key] = spec
	}
	for key, value := range options {
		spec, ok := specs[key]
		if !ok {
			return fmt.Errorf("维护执行: 动作 %q 不支持选项 %q", action.Name, key)
		}
		if value == "" {
			continue
		}
		switch spec.Type {
		case OptionBool:
			if _, err := strconv.ParseBool(value); err != nil {
				return fmt.Errorf("维护执行: 选项 %q 必须是布尔值，实际 %q", key, value)
			}
		case OptionInt:
			if _, err := strconv.Atoi(value); err != nil {
				return fmt.Errorf("维护执行: 选项 %q 必须是整数，实际 %q", key, value)
			}
		}
	}
	return nil
}

// requireSessionItems verifies every requested item belongs to the current,
// unexpired scan result for moduleID.
func (s *Service) requireSessionItems(moduleID string, ids []string) error {
	now := s.now()
	for _, id := range ids {
		if !s.session.Allows(moduleID, id, now) {
			return fmt.Errorf("维护预览: 条目 %q 不在本次扫描结果中", id)
		}
	}
	return nil
}

func (s *Service) now() time.Time {
	if s.env.Now != nil {
		return s.env.Now()
	}
	return time.Now()
}
