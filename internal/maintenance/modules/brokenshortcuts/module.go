// Package brokenshortcuts finds shortcut files whose targets no longer exist
// under the user's desktop, Start Menu, and Quick Launch folders and moves
// them to the Recycle Bin. It never permanently deletes a file.
package brokenshortcuts

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"trashcleanup/internal/maintenance"
	"trashcleanup/internal/safety"
)

const (
	moduleID      = "files.brokenshortcuts"
	actionRecycle = "recycle"

	stateReady   = "ready"
	stateUnknown = "unknown"
)

// Reasons recorded in Report.Skipped when a selected shortcut is not recycled.
// They are stable, machine-readable identifiers.
const (
	reasonUnknownItem   = "unknown_item"
	reasonAlreadyGone   = "already_gone"
	reasonNotFile       = "not_a_file"
	reasonNotShortcut   = "not_a_shortcut"
	reasonReparsePoint  = "reparse_point"
	reasonReadFailed    = "read_failed"
	reasonExcluded      = "excluded"
	reasonProtected     = "protected_path"
	reasonOutsideRoot   = "outside_allowed_root"
	reasonRequiresAdmin = "requires_admin"
	reasonRecycleFailed = "recycle_failed"
	reasonTargetExists  = "target_exists"
	reasonUnverified    = "unverified_target"
)

// scanRoot describes one directory scanned for shortcuts. The common Start
// Menu lives below ProgramData, which the generic policy treats as a system
// tree; that one well-known shortcut root is trusted so it can still be
// scanned, while every other root remains subject to the system-path check.
type scanRoot struct {
	path          string
	requiresAdmin bool
	trusted       bool
}

// scannedShortcut maps an opaque item ID to the shortcut path, whether
// recycling it needs administrator rights, and the state recorded at scan time.
type scannedShortcut struct {
	path          string
	requiresAdmin bool
	state         string
}

// scannedTarget is one selected item resolved through the most recent scan.
type scannedTarget struct {
	id            string
	path          string
	requiresAdmin bool
	state         string
}

// module implements maintenance.Module for broken shortcuts. It remembers the
// shortcuts, roots, and exclusions from its most recent scan so execution can
// map opaque IDs back to paths and re-apply the same safeguards. The service
// already limits requests to the current scan session.
type module struct {
	mu           sync.Mutex
	scanned      map[string]scannedShortcut
	roots        []scanRoot
	trustedRoots []string
	exclusions   []string
}

// New returns the broken shortcut maintenance module.
func New() maintenance.Module {
	return &module{scanned: map[string]scannedShortcut{}}
}

// Meta implements maintenance.Module.
func (*module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupFiles,
		Name:          "失效快捷方式",
		Description:   "扫描用户桌面、开始菜单和快速启动中的快捷方式，找出目标已不存在的失效项并移入回收站。",
		Risk:          maintenance.RiskLow,
		RequiresAdmin: false,
		DefaultScan:   false,
		Actions: []maintenance.ActionSpec{
			{Name: actionRecycle, Label: "移入回收站"},
		},
		SupportsBackup: false,
		Notice:         "失效快捷方式只会移入回收站，可在回收站中还原；不会永久删除。公共桌面和公共开始菜单中的项目需要管理员权限。",
	}
}

// Scan walks the requested roots, resolves every .lnk file, and reports the
// shortcuts whose targets no longer exist. Shortcuts that cannot be resolved
// are reported as unknown and are never selected by default.
func (m *module) Scan(ctx context.Context, env *maintenance.Env, opts maintenance.ScanOptions, progress func(maintenance.Progress)) (maintenance.ModuleResult, error) {
	result := maintenance.ModuleResult{
		ModuleID:  moduleID,
		Meta:      m.Meta(),
		Available: false,
		Items:     []maintenance.Item{},
		Warnings:  []string{},
		Errors:    []string{},
	}
	if env == nil {
		return result, errors.New("失效快捷方式: Env 不能为空")
	}
	m.reset()
	if env.ResolveShortcut == nil {
		return result, errors.New("失效快捷方式: 快捷方式解析未配置")
	}

	roots, rootWarnings, explicitRoots := resolveRoots(env, opts.Roots)
	for _, warning := range rootWarnings {
		addWarning(&result, warning)
	}
	if len(roots) == 0 {
		if explicitRoots {
			result.UnavailableReason = "没有有效的扫描根目录"
		} else {
			result.UnavailableReason = "无法定位快捷方式目录"
		}
		return result, nil
	}
	result.Available = true

	exclusions := append([]string{}, opts.Exclusions...)
	exclusions = append(exclusions, env.Exclusions...)
	trustedRoots := make([]string, 0, len(roots))
	for _, root := range roots {
		if root.trusted {
			trustedRoots = append(trustedRoots, root.path)
		}
	}

	scanned := make(map[string]scannedShortcut)
	defer func() {
		m.mu.Lock()
		m.scanned = scanned
		m.roots = append([]scanRoot{}, roots...)
		m.trustedRoots = trustedRoots
		m.exclusions = append([]string{}, exclusions...)
		m.mu.Unlock()
	}()

	for _, root := range roots {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if err := walkRoot(ctx, env, root, exclusions, &result, func(item maintenance.Item) {
			if _, exists := scanned[item.ID]; exists {
				return
			}
			result.Items = append(result.Items, item)
			result.ItemCount++
			scanned[item.ID] = scannedShortcut{path: item.Path, requiresAdmin: item.RequiresAdmin, state: item.State}
			emitProgress(progress, item, result.ItemCount)
		}); err != nil {
			return result, err
		}
	}

	return result, nil
}

// Execute re-checks every selected shortcut before recycling it. A failed
// recycle leaves the file in place and is reported as an error and a skipped
// item; there is no permanent-delete fallback.
func (m *module) Execute(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest, progress func(maintenance.Progress)) (report maintenance.Report, err error) {
	start := time.Now()
	report = maintenance.Report{
		ModuleID: moduleID,
		Action:   actionRecycle,
		Warnings: []string{},
		Skipped:  []maintenance.SkippedItem{},
		Errors:   []string{},
	}
	defer func() {
		report.DurationMS = time.Since(start).Milliseconds()
	}()

	if err := validateRequest(env, req); err != nil {
		return report, err
	}
	if env.Recycle == nil {
		return report, errors.New("失效快捷方式: 回收站操作未配置")
	}

	selected, unknown := m.lookup(req.ItemIDs)
	for _, id := range unknown {
		report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonUnknownItem})
	}
	roots, trustedRoots, exclusions := m.executionContext(env)

	for _, target := range selected {
		if ctx.Err() != nil {
			report.Canceled = true
			break
		}

		reason := checkShortcut(env, exclusions, roots, trustedRoots, target)
		if reason == "" {
			reason = verifyBrokenTarget(env, target)
		}
		if reason != "" {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: target.id, Reason: reason})
			logResult(env, target.path, "skipped", reason)
			if reason != reasonAlreadyGone {
				report.Warnings = append(report.Warnings, fmt.Sprintf("跳过快捷方式 %q：%s", target.path, reasonText(reason)))
			}
			continue
		}

		recycled, recycleErr := env.Recycle([]string{target.path})
		if recycleErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("将快捷方式 %q 移入回收站失败: %v", target.path, recycleErr))
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: target.id, Reason: reasonRecycleFailed})
			logResult(env, target.path, "failed", recycleErr.Error())
			continue
		}
		if recycled < 1 {
			report.Errors = append(report.Errors, fmt.Sprintf("快捷方式 %q 未能移入回收站", target.path))
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: target.id, Reason: reasonRecycleFailed})
			logResult(env, target.path, "failed", "回收站未接受该文件")
			continue
		}

		report.Affected++
		m.forget(target.id)
		logResult(env, target.path, "recycled", "")
		if progress != nil {
			progress(maintenance.Progress{
				ScannedItems: report.Affected,
				CurrentItem:  filepath.Base(target.path),
				Message:      "已将失效快捷方式移入回收站",
			})
		}
	}
	return report, nil
}

// Preview lists the shortcuts Execute would move to the Recycle Bin.
func (m *module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if err := validateRequest(env, req); err != nil {
		return "", err
	}
	if len(req.ItemIDs) == 0 {
		return "未选择任何失效快捷方式。", nil
	}

	selected, unknown := m.lookup(req.ItemIDs)
	if len(unknown) > 0 {
		return "", fmt.Errorf("失效快捷方式: 条目 %q 不在本次扫描结果中", unknown[0])
	}
	if len(selected) == 0 {
		return "未选择任何失效快捷方式。", nil
	}

	roots, trustedRoots, exclusions := m.executionContext(env)
	var broken []scannedTarget
	var skipped []string
	for _, target := range selected {
		reason := checkShortcut(env, exclusions, roots, trustedRoots, target)
		if reason == "" {
			reason = verifyBrokenTarget(env, target)
		}
		if reason != "" {
			skipped = append(skipped, fmt.Sprintf("- %s：%s", target.path, reasonText(reason)))
			continue
		}
		broken = append(broken, target)
	}

	lines := []string{}
	if len(broken) == 0 {
		lines = append(lines, "没有仍处于失效状态的快捷方式可供移入回收站。")
	} else {
		lines = append(lines, fmt.Sprintf("将把以下 %d 个失效快捷方式移入回收站：", len(broken)))
		for _, target := range broken {
			suffix := ""
			if target.requiresAdmin {
				suffix = "（需要管理员权限）"
			}
			lines = append(lines, "- "+target.path+suffix)
		}
	}
	if len(skipped) > 0 {
		lines = append(lines, "", "以下已选择项目不会移入回收站：")
		lines = append(lines, skipped...)
	}
	if len(broken) > 0 {
		lines = append(lines,
			"",
			"执行前会再次确认快捷方式仍然失效且路径安全；不符合条件的项目会跳过。",
			"快捷方式只会移入回收站，可在回收站中还原，不会永久删除。",
		)
	}
	return strings.Join(lines, "\n"), nil
}

// lookup resolves item IDs through the most recent scan, preserving request
// order and dropping duplicates. IDs that are not in the scan are returned
// separately so the caller can report them.
func (m *module) lookup(ids []string) (selected []scannedTarget, unknown []string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	selected = make([]scannedTarget, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		target, ok := m.scanned[id]
		if !ok {
			unknown = append(unknown, id)
			continue
		}
		selected = append(selected, scannedTarget{
			id:            id,
			path:          target.path,
			requiresAdmin: target.requiresAdmin,
			state:         target.state,
		})
	}
	return selected, unknown
}

func (m *module) forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.scanned, id)
}

// reset clears the previous scan state so a failed or empty scan cannot leave
// stale IDs executable.
func (m *module) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scanned = map[string]scannedShortcut{}
	m.roots = nil
	m.trustedRoots = nil
	m.exclusions = nil
}

// executionContext returns the roots, trusted roots, and exclusions used by the
// scan, combined with the current Env exclusions so a path excluded before or
// after the scan is never recycled.
func (m *module) executionContext(env *maintenance.Env) (roots []scanRoot, trustedRoots []string, exclusions []string) {
	m.mu.Lock()
	roots = append([]scanRoot{}, m.roots...)
	trustedRoots = append([]string{}, m.trustedRoots...)
	exclusions = append([]string{}, m.exclusions...)
	m.mu.Unlock()
	if env != nil {
		exclusions = append(exclusions, env.Exclusions...)
	}
	return roots, trustedRoots, exclusions
}

// validateRequest checks the module, action and options shared by Execute and
// Preview.
func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) error {
	if env == nil {
		return errors.New("失效快捷方式: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return fmt.Errorf("失效快捷方式: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionRecycle {
		return fmt.Errorf("失效快捷方式: 不支持动作 %q", req.Action)
	}
	if len(req.Options) > 0 {
		return errors.New("失效快捷方式: 不支持任何选项")
	}
	return nil
}

// resolveRoots validates and de-duplicates the scan roots. An empty request
// falls back to the user's Desktop, Start Menu, Quick Launch, and the optional
// shared desktop and Start Menu folders. Invalid explicit roots are returned as
// warnings instead of silently falling back to defaults.
func resolveRoots(env *maintenance.Env, requested []string) (resolved []scanRoot, warnings []string, explicit bool) {
	seen := make(map[string]bool, len(requested))
	add := func(spec scanRoot) {
		path, err := normalizeRoot(spec.path)
		if err != nil {
			warnings = append(warnings, err.Error())
			return
		}
		if path == "" {
			return
		}
		key := strings.ToLower(path)
		if seen[key] {
			return
		}
		seen[key] = true
		spec.path = path
		if !spec.requiresAdmin && isUnderAnyRoot(path, defaultAdminRoots(env)) {
			spec.requiresAdmin = true
		}
		resolved = append(resolved, spec)
	}

	for _, root := range requested {
		if strings.TrimSpace(root) == "" {
			continue
		}
		explicit = true
		add(scanRoot{path: root})
	}
	if explicit {
		return resolved, warnings, true
	}

	for _, spec := range defaultRootSpecs(env) {
		add(spec)
	}
	return resolved, warnings, false
}

// defaultRootSpecs returns the well-known shortcut directories in scan order.
// The shared desktop and common Start Menu entries are optional: a profile
// without them simply yields a warning and continues with the user folders.
func defaultRootSpecs(env *maintenance.Env) []scanRoot {
	if env == nil {
		return nil
	}
	var specs []scanRoot
	userProfile := strings.TrimSpace(env.Paths.UserProfile)
	if userProfile != "" {
		specs = append(specs, scanRoot{path: filepath.Join(userProfile, "Desktop")})
		if publicRoot, ok := publicRoot(userProfile); ok {
			specs = append(specs, scanRoot{
				path:          filepath.Join(publicRoot, "Desktop"),
				requiresAdmin: true,
			})
		}
	}
	if appData := strings.TrimSpace(env.Paths.AppData); appData != "" {
		specs = append(specs,
			scanRoot{
				path: filepath.Join(appData, `Microsoft\Windows\Start Menu`),
			},
			scanRoot{
				path: filepath.Join(appData, `Microsoft\Internet Explorer\Quick Launch`),
			},
		)
	}
	if programData := strings.TrimSpace(env.Paths.ProgramData); programData != "" {
		specs = append(specs, scanRoot{
			path:          filepath.Join(programData, `Microsoft\Windows\Start Menu`),
			requiresAdmin: true,
			trusted:       true,
		})
	}
	return specs
}

// defaultAdminRoots returns the shared shortcut directories whose contents
// require administrator rights to modify.
func defaultAdminRoots(env *maintenance.Env) []string {
	if env == nil {
		return nil
	}
	var roots []string
	if userProfile := strings.TrimSpace(env.Paths.UserProfile); userProfile != "" {
		if publicRoot, ok := publicRoot(userProfile); ok {
			roots = append(roots, filepath.Join(publicRoot, "Desktop"))
		}
	}
	if programData := strings.TrimSpace(env.Paths.ProgramData); programData != "" {
		roots = append(roots, filepath.Join(programData, `Microsoft\Windows\Start Menu`))
	}
	return roots
}

// publicRoot derives the shared Public profile from the user profile path.
func publicRoot(userProfile string) (string, bool) {
	cleaned := filepath.Clean(userProfile)
	parent := filepath.Dir(cleaned)
	if parent == cleaned || isVolumeRoot(parent) {
		return "", false
	}
	return filepath.Join(parent, "Public"), true
}

// normalizeRoot rejects relative paths, drive roots and roots whose path or
// ancestors are reparse points, then returns the cleaned absolute path used for
// walking.
func normalizeRoot(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if !filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("扫描根目录 %q 必须是绝对路径，已跳过", raw)
	}
	cleaned := filepath.Clean(trimmed)
	if isVolumeRoot(cleaned) {
		return "", fmt.Errorf("扫描根目录 %q 是驱动器根目录，已拒绝", raw)
	}
	if _, err := safety.CanonicalPath(cleaned); err != nil {
		return "", fmt.Errorf("扫描根目录 %q 无效: %w", raw, err)
	}
	reparse, err := safety.HasReparseComponent(cleaned)
	if err != nil {
		return "", fmt.Errorf("检查扫描根目录 %q 的重解析点属性失败: %w", raw, err)
	}
	if reparse {
		return "", fmt.Errorf("扫描根目录 %q 或其上级目录是重解析点，已跳过", raw)
	}
	return cleaned, nil
}

// isVolumeRoot reports whether path is a drive or UNC share root. Such roots
// are never valid scan targets.
func isVolumeRoot(path string) bool {
	volume := filepath.VolumeName(path)
	if volume == "" {
		return false
	}
	cleaned := filepath.Clean(path)
	root := filepath.Clean(volume + string(filepath.Separator))
	return strings.EqualFold(cleaned, root) || strings.EqualFold(cleaned, filepath.Clean(volume))
}

// walkRoot scans one root for .lnk files whose targets are missing. The root
// itself is never reported because it is always a directory.
func walkRoot(ctx context.Context, env *maintenance.Env, root scanRoot, exclusions []string, result *maintenance.ModuleResult, add func(maintenance.Item)) error {
	info, err := os.Lstat(root.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			addWarning(result, fmt.Sprintf("扫描根目录 %q 不存在，已跳过", root.path))
			return nil
		}
		addWarning(result, fmt.Sprintf("读取扫描根目录 %q 失败: %v", root.path, err))
		return nil
	}
	if !info.IsDir() {
		addWarning(result, fmt.Sprintf("扫描根路径 %q 不是目录，已跳过", root.path))
		return nil
	}
	reparse, err := safety.HasReparseComponent(root.path)
	if err != nil {
		addWarning(result, fmt.Sprintf("检查 %q 的重解析点属性失败: %v", root.path, err))
		return nil
	}
	if reparse {
		addWarning(result, fmt.Sprintf("扫描根目录 %q 或其上级目录是重解析点，已跳过", root.path))
		return nil
	}
	if safety.IsExcluded(exclusions, root.path) {
		addWarning(result, fmt.Sprintf("扫描根目录 %q 被排除项覆盖，已跳过", root.path))
		return nil
	}
	if !root.trusted && env.Policy != nil && env.Policy.IsSystemPath(root.path) {
		addWarning(result, fmt.Sprintf("扫描根目录 %q 位于系统目录，已跳过", root.path))
		return nil
	}

	walkErr := filepath.WalkDir(root.path, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			addWarning(result, fmt.Sprintf("读取路径 %q 失败: %v", path, walkErr))
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == root.path {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			reparse, err := safety.IsReparsePoint(path)
			if err != nil {
				addWarning(result, fmt.Sprintf("检查 %q 的重解析点属性失败: %v", path, err))
				return filepath.SkipDir
			}
			if reparse {
				return filepath.SkipDir
			}
			if safety.IsExcluded(exclusions, path) {
				return filepath.SkipDir
			}
			if !root.trusted && env.Policy != nil && env.Policy.IsSystemPath(path) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(path), ".lnk") {
			return nil
		}
		if safety.IsExcluded(exclusions, path) {
			return nil
		}
		if !root.trusted && env.Policy != nil && env.Policy.IsSystemPath(path) {
			return nil
		}
		reparse, err := safety.IsReparsePoint(path)
		if err != nil {
			addWarning(result, fmt.Sprintf("检查 %q 的重解析点属性失败: %v", path, err))
			return nil
		}
		if reparse {
			return nil
		}
		if item, broken := inspectShortcut(env, root, path); broken {
			add(item)
		}
		return nil
	})
	if walkErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("遍历快捷方式根目录 %q 失败: %w", root.path, walkErr)
	}
	return nil
}

// inspectShortcut resolves one .lnk file and reports whether it is broken.
// Missing targets become ready items. Resolution or verification failures
// become unknown items that are never selected by default.
func inspectShortcut(env *maintenance.Env, root scanRoot, path string) (maintenance.Item, bool) {
	item := maintenance.Item{
		ID:                itemID(path),
		Name:              filepath.Base(path),
		Path:              path,
		Bytes:             0,
		Risk:              maintenance.RiskLow,
		RequiresAdmin:     root.requiresAdmin || isUnderAnyRoot(path, defaultAdminRoots(env)),
		SelectedByDefault: false,
	}

	target, err := env.ResolveShortcut(path)
	if err != nil {
		item.State = stateUnknown
		item.Detail = fmt.Sprintf("无法解析快捷方式：%v", err)
		return item, true
	}
	target = strings.TrimSpace(target)
	if target == "" {
		item.State = stateUnknown
		item.Detail = "无法解析快捷方式：目标路径为空"
		return item, true
	}

	if _, statErr := os.Stat(target); statErr == nil {
		return maintenance.Item{}, false
	} else if errors.Is(statErr, fs.ErrNotExist) {
		item.State = stateReady
		item.Detail = fmt.Sprintf("快捷方式目标不存在：%s", target)
		item.Meta = map[string]string{"target": target}
		return item, true
	} else {
		item.State = stateUnknown
		item.Detail = fmt.Sprintf("无法确认快捷方式目标是否存在：%v", statErr)
		item.Meta = map[string]string{"target": target}
		return item, true
	}
}

// checkShortcut verifies a selected shortcut is still a .lnk file under the
// scanned roots and that recycling it is safe. It returns an empty reason when
// the file may be recycled.
func checkShortcut(env *maintenance.Env, exclusions []string, roots []scanRoot, trustedRoots []string, target scannedTarget) string {
	if safety.IsExcluded(exclusions, target.path) {
		return reasonExcluded
	}
	if !isUnderAnyRoot(target.path, rootPaths(roots)) {
		return reasonOutsideRoot
	}
	if env.Policy != nil && env.Policy.IsSystemPath(target.path) && !isUnderAnyRoot(target.path, trustedRoots) {
		return reasonProtected
	}
	if target.requiresAdmin && !env.IsAdmin {
		return reasonRequiresAdmin
	}

	info, err := os.Lstat(target.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return reasonAlreadyGone
		}
		return reasonReadFailed
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return reasonReparsePoint
	}
	if !info.Mode().IsRegular() {
		return reasonNotFile
	}
	if !strings.EqualFold(filepath.Ext(target.path), ".lnk") {
		return reasonNotShortcut
	}

	// HasReparseComponent also detects an ancestor replaced by a junction or
	// mount point between scan and execute, not just a redirected leaf.
	reparse, err := safety.HasReparseComponent(target.path)
	if err != nil {
		return reasonReadFailed
	}
	if reparse {
		return reasonReparsePoint
	}
	return ""
}

// verifyBrokenTarget re-checks a selected shortcut's target immediately before
// execution or preview. Scan-time unknown items always fail closed because
// there was never positive evidence that the target was missing. Ready items
// are resolved again: an existing target means the shortcut was repaired, a
// missing target is still broken, and any resolution or stat error is
// unverified.
func verifyBrokenTarget(env *maintenance.Env, target scannedTarget) string {
	if target.state != stateReady {
		return reasonUnverified
	}
	if env == nil || env.ResolveShortcut == nil {
		return reasonUnverified
	}
	resolved, err := env.ResolveShortcut(target.path)
	if err != nil || strings.TrimSpace(resolved) == "" {
		return reasonUnverified
	}
	if _, statErr := os.Stat(resolved); statErr == nil {
		return reasonTargetExists
	} else if errors.Is(statErr, fs.ErrNotExist) {
		return ""
	}
	return reasonUnverified
}

func rootPaths(roots []scanRoot) []string {
	paths := make([]string, 0, len(roots))
	for _, root := range roots {
		paths = append(paths, root.path)
	}
	return paths
}

// isUnderAnyRoot reports whether path is inside one of the given directories.
func isUnderAnyRoot(path string, roots []string) bool {
	for _, root := range roots {
		if isUnder(root, path) {
			return true
		}
	}
	return false
}

func isUnder(parent, child string) bool {
	rel, err := filepath.Rel(strings.ToLower(filepath.Clean(parent)), strings.ToLower(filepath.Clean(child)))
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func reasonText(reason string) string {
	switch reason {
	case reasonAlreadyGone:
		return "快捷方式已不存在"
	case reasonNotFile:
		return "路径已不是普通文件"
	case reasonNotShortcut:
		return "路径不是 .lnk 快捷方式"
	case reasonReparsePoint:
		return "路径是重解析点/符号链接"
	case reasonReadFailed:
		return "无法读取快捷方式"
	case reasonExcluded:
		return "路径被排除项覆盖"
	case reasonProtected:
		return "路径位于受保护的系统位置"
	case reasonOutsideRoot:
		return "路径不在本次扫描的快捷方式目录内"
	case reasonRequiresAdmin:
		return "需要管理员权限"
	case reasonTargetExists:
		return "快捷方式目标已存在（期间已修复）"
	case reasonUnverified:
		return "无法再次确认快捷方式目标状态"
	default:
		return reason
	}
}

// itemID canonicalizes the path so short-name and long-name spellings of the
// same shortcut produce the same stable ID. The lexical path is kept for
// scanning and recycling so callers see the path they selected.
func itemID(path string) string {
	idPath := path
	if canonical, err := safety.CanonicalPath(path); err == nil {
		idPath = canonical
	}
	return maintenance.StableID(moduleID, "shortcut", strings.ToLower(filepath.Clean(idPath)))
}

func addWarning(result *maintenance.ModuleResult, warning string) {
	result.Warnings = append(result.Warnings, warning)
}

func logResult(env *maintenance.Env, path, result, reason string) {
	if env != nil && env.Logger != nil {
		env.Logger.LogClean(moduleID, path, 0, result, reason)
	}
}

func emitProgress(progress func(maintenance.Progress), item maintenance.Item, count int64) {
	if progress == nil {
		return
	}
	progress(maintenance.Progress{
		ScannedItems: count,
		CurrentItem:  item.Name,
		Message:      item.Path,
	})
}
