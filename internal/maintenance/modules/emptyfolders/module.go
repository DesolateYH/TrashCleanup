// Package emptyfolders finds empty leaf directories under the user's folders
// and moves them to the Recycle Bin. It never permanently deletes a directory.
package emptyfolders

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
	moduleID      = "files.emptyfolders"
	actionRecycle = "recycle"
)

// defaultFolders are scanned, in order, when the request does not provide any
// root. AppData is deliberately absent: it is large, mostly managed by
// applications, and must only be scanned when the user selects it explicitly.
var defaultFolders = []string{
	"Desktop",
	"Documents",
	"Downloads",
	"Pictures",
	"Videos",
	"Music",
}

// Reasons recorded in Report.Skipped when a selected directory is not
// recycled. They are stable, machine-readable identifiers.
const (
	reasonUnknownItem   = "unknown_item"
	reasonAlreadyGone   = "already_gone"
	reasonNotDirectory  = "not_a_directory"
	reasonReparsePoint  = "reparse_point"
	reasonNotEmpty      = "not_empty"
	reasonReadFailed    = "read_failed"
	reasonExcluded      = "excluded"
	reasonProtected     = "protected_path"
	reasonRecycleFailed = "recycle_failed"
)

// module implements maintenance.Module for empty folders. It remembers the
// directories, exclusions and scan roots reported by its most recent scan so
// execution can map the opaque item IDs back to paths and re-apply the same
// safeguards. The service already limits requests to the current scan session.
type module struct {
	mu         sync.Mutex
	scanned    map[string]string
	exclusions []string
}

// New returns the empty folder maintenance module.
func New() maintenance.Module {
	return &module{scanned: map[string]string{}}
}

// Meta implements maintenance.Module.
func (*module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupFiles,
		Name:          "空文件夹",
		Description:   "扫描用户桌面、文档、下载、图片、视频和音乐目录，找出不再包含任何文件的空文件夹并移入回收站。",
		Risk:          maintenance.RiskLow,
		RequiresAdmin: false,
		DefaultScan:   false,
		Actions: []maintenance.ActionSpec{
			{Name: actionRecycle, Label: "移入回收站"},
		},
		SupportsBackup: false,
		Notice:         "空文件夹会移入回收站，可在回收站中还原；不会永久删除。",
	}
}

// Scan walks the requested roots and reports one item per empty leaf
// directory. Non-existent roots are reported as warnings rather than errors.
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
		return result, errors.New("空文件夹: Env 不能为空")
	}
	m.reset()

	roots, rootWarnings, explicitRoots := resolveRoots(env, opts.Roots)
	for _, warning := range rootWarnings {
		addWarning(&result, warning)
	}
	if len(roots) == 0 {
		if explicitRoots {
			result.UnavailableReason = "没有有效的扫描根目录"
		} else {
			result.UnavailableReason = "无法定位用户目录"
		}
		return result, nil
	}
	result.Available = true

	exclusions := append([]string{}, opts.Exclusions...)
	exclusions = append(exclusions, env.Exclusions...)

	// Suppress every resolved root, not just the root of the current walk:
	// with nested roots such as {C:\a, C:\a\b} the inner root must not be
	// offered for recycling by the outer walk.
	rootPaths := make(map[string]bool, len(roots))
	rootIDs := make(map[string]bool, len(roots))
	for _, root := range roots {
		rootPaths[strings.ToLower(filepath.Clean(root))] = true
		rootIDs[itemID(root)] = true
	}

	scanned := make(map[string]string)
	defer func() {
		m.mu.Lock()
		m.scanned = scanned
		m.exclusions = append([]string{}, exclusions...)
		m.mu.Unlock()
	}()
	for _, root := range roots {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if err := walkRoot(ctx, env, root, rootPaths, rootIDs, exclusions, &result, func(item maintenance.Item) {
			if rootIDs[item.ID] {
				return
			}
			if _, exists := scanned[item.ID]; exists {
				return
			}
			result.Items = append(result.Items, item)
			result.ItemCount++
			scanned[item.ID] = item.Path
			emitProgress(progress, item, result.ItemCount)
		}); err != nil {
			return result, err
		}
	}

	return result, nil
}

// Execute re-checks every selected directory and recycles only the ones that
// are still empty. A failed recycle leaves the directory in place and is
// reported as both an error and a skipped item.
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
		return report, errors.New("空文件夹: 回收站操作未配置")
	}

	selected, unknown := m.lookup(req.ItemIDs)
	for _, id := range unknown {
		report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonUnknownItem})
	}
	exclusions := m.executeExclusions(env)

	for _, target := range selected {
		if ctx.Err() != nil {
			report.Canceled = true
			break
		}

		if reason := checkEmpty(env, exclusions, target.path); reason != "" {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: target.id, Reason: reason})
			logResult(env, target.path, "skipped", reason)
			if reason != reasonAlreadyGone {
				report.Warnings = append(report.Warnings, fmt.Sprintf("跳过目录 %q：%s", target.path, reasonText(reason)))
			}
			continue
		}

		recycled, recycleErr := env.Recycle([]string{target.path})
		if recycleErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("将空文件夹 %q 移入回收站失败: %v", target.path, recycleErr))
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: target.id, Reason: reasonRecycleFailed})
			logResult(env, target.path, "failed", recycleErr.Error())
			continue
		}
		if recycled < 1 {
			report.Errors = append(report.Errors, fmt.Sprintf("空文件夹 %q 未能移入回收站", target.path))
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: target.id, Reason: reasonRecycleFailed})
			logResult(env, target.path, "failed", "回收站未接受该目录")
			continue
		}

		report.Affected++
		m.forget(target.id)
		logResult(env, target.path, "recycled", "")
		if progress != nil {
			progress(maintenance.Progress{
				ScannedItems: report.Affected,
				CurrentItem:  filepath.Base(target.path),
				Message:      "已将空文件夹移入回收站",
			})
		}
	}
	return report, nil
}

// Preview lists the directories Execute would move to the Recycle Bin.
func (m *module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if err := validateRequest(env, req); err != nil {
		return "", err
	}
	if len(req.ItemIDs) == 0 {
		return "未选择任何空文件夹。", nil
	}

	selected, unknown := m.lookup(req.ItemIDs)
	if len(unknown) > 0 {
		return "", fmt.Errorf("空文件夹: 条目 %q 不在本次扫描结果中", unknown[0])
	}
	if len(selected) == 0 {
		return "未选择任何空文件夹。", nil
	}

	lines := []string{fmt.Sprintf("将把以下 %d 个空文件夹移入回收站：", len(selected))}
	for _, target := range selected {
		lines = append(lines, "- "+target.path)
	}
	lines = append(lines,
		"",
		"执行前会再次确认目录仍为空；非空目录会跳过。",
		"目录只会移入回收站，可在回收站中还原，不会永久删除。",
	)
	return strings.Join(lines, "\n"), nil
}

// scannedDir is an item ID paired with the directory path from the scan.
type scannedDir struct {
	id   string
	path string
}

// lookup resolves item IDs through the most recent scan, preserving request
// order and dropping duplicates. IDs that are not in the scan are returned
// separately so the caller can report them.
func (m *module) lookup(ids []string) (selected []scannedDir, unknown []string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	selected = make([]scannedDir, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		path, ok := m.scanned[id]
		if !ok {
			unknown = append(unknown, id)
			continue
		}
		selected = append(selected, scannedDir{id: id, path: path})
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
	m.scanned = map[string]string{}
	m.exclusions = nil
}

// executeExclusions combines the exclusions used by the scan with the current
// Env exclusions so a directory excluded before or after the scan is never
// recycled.
func (m *module) executeExclusions(env *maintenance.Env) []string {
	m.mu.Lock()
	stored := append([]string{}, m.exclusions...)
	m.mu.Unlock()
	if env != nil {
		stored = append(stored, env.Exclusions...)
	}
	return stored
}

// validateRequest checks the module, action and options shared by Execute and
// Preview.
func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) error {
	if env == nil {
		return errors.New("空文件夹: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return fmt.Errorf("空文件夹: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionRecycle {
		return fmt.Errorf("空文件夹: 不支持动作 %q", req.Action)
	}
	if len(req.Options) > 0 {
		return errors.New("空文件夹: 不支持任何选项")
	}
	return nil
}

// resolveRoots validates and de-duplicates the scan roots. An empty request
// falls back to the user's standard folders; AppData is not part of that set.
// Invalid explicit roots are returned as warnings instead of silently falling
// back to defaults.
func resolveRoots(env *maintenance.Env, requested []string) (resolved []string, warnings []string, explicit bool) {
	seen := make(map[string]bool, len(requested))
	add := func(raw string) {
		path, err := normalizeRoot(raw)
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
		resolved = append(resolved, path)
	}

	for _, root := range requested {
		if strings.TrimSpace(root) == "" {
			continue
		}
		explicit = true
		add(root)
	}
	if explicit {
		return resolved, warnings, true
	}

	if strings.TrimSpace(env.Paths.UserProfile) == "" {
		return nil, warnings, false
	}
	for _, name := range defaultFolders {
		add(filepath.Join(env.Paths.UserProfile, name))
	}
	return resolved, warnings, false
}

// normalizeRoot rejects relative paths, drive roots and roots whose path or
// ancestors are reparse points, then returns the cleaned absolute path used for
// walking. Item IDs are canonicalized separately so short-name and long-name
// spellings of the same directory produce the same ID.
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

// walkRoot scans one root for empty leaf directories. The root itself and any
// nested resolved root are never reported because selecting a scan root must
// not offer to recycle it.
func walkRoot(ctx context.Context, env *maintenance.Env, root string, rootPaths, rootIDs map[string]bool, exclusions []string, result *maintenance.ModuleResult, add func(maintenance.Item)) error {
	info, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			addWarning(result, fmt.Sprintf("扫描根目录 %q 不存在，已跳过", root))
			return nil
		}
		addWarning(result, fmt.Sprintf("读取扫描根目录 %q 失败: %v", root, err))
		return nil
	}
	if !info.IsDir() {
		addWarning(result, fmt.Sprintf("扫描根路径 %q 不是目录，已跳过", root))
		return nil
	}
	reparse, err := safety.HasReparseComponent(root)
	if err != nil {
		addWarning(result, fmt.Sprintf("检查 %q 的重解析点属性失败: %v", root, err))
		return nil
	}
	if reparse {
		addWarning(result, fmt.Sprintf("扫描根目录 %q 或其上级目录是重解析点，已跳过", root))
		return nil
	}
	if safety.IsExcluded(exclusions, root) {
		addWarning(result, fmt.Sprintf("扫描根目录 %q 被排除项覆盖，已跳过", root))
		return nil
	}
	if env.Policy != nil && env.Policy.IsSystemPath(root) {
		addWarning(result, fmt.Sprintf("扫描根目录 %q 位于系统目录，已跳过", root))
		return nil
	}

	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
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
		if path == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if rootPaths[strings.ToLower(filepath.Clean(path))] {
			return filepath.SkipDir
		}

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
		if env.Policy != nil && env.Policy.IsSystemPath(path) {
			return filepath.SkipDir
		}

		entries, err := os.ReadDir(path)
		if err != nil {
			addWarning(result, fmt.Sprintf("读取目录 %q 失败: %v", path, err))
			return filepath.SkipDir
		}
		if len(entries) == 0 {
			add(makeItem(path))
		}
		return nil
	})
	if walkErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("遍历空文件夹根目录 %q 失败: %w", root, walkErr)
	}
	return nil
}

// checkEmpty verifies a selected directory is still an empty, non-reparse
// directory below a non-reparse ancestry, and that it is still covered by the
// scan's exclusions/policy. It returns an empty reason when the directory may
// be recycled.
func checkEmpty(env *maintenance.Env, exclusions []string, path string) string {
	if safety.IsExcluded(exclusions, path) {
		return reasonExcluded
	}
	if env != nil && env.Policy != nil && env.Policy.IsSystemPath(path) {
		return reasonProtected
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return reasonAlreadyGone
		}
		return reasonReadFailed
	}
	if !info.IsDir() {
		return reasonNotDirectory
	}
	// HasReparseComponent also detects an ancestor replaced by a junction or
	// mount point between scan and execute, not just a redirected leaf.
	reparse, err := safety.HasReparseComponent(path)
	if err != nil {
		return reasonReadFailed
	}
	if reparse {
		return reasonReparsePoint
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return reasonReadFailed
	}
	if len(entries) > 0 {
		return reasonNotEmpty
	}
	return ""
}

func reasonText(reason string) string {
	switch reason {
	case reasonAlreadyGone:
		return "目录已不存在"
	case reasonNotDirectory:
		return "路径已不是目录"
	case reasonReparsePoint:
		return "目录是重解析点/符号链接"
	case reasonNotEmpty:
		return "目录已不再为空"
	case reasonReadFailed:
		return "无法读取目录内容"
	case reasonExcluded:
		return "目录被排除项覆盖"
	case reasonProtected:
		return "目录位于受保护的系统位置"
	default:
		return reason
	}
}

func makeItem(path string) maintenance.Item {
	return maintenance.Item{
		ID:                itemID(path),
		Name:              filepath.Base(path),
		Detail:            "空文件夹；执行时会再次确认仍为空后移入回收站",
		Path:              path,
		Bytes:             0,
		Risk:              maintenance.RiskLow,
		RequiresAdmin:     false,
		State:             "ready",
		SelectedByDefault: false,
	}
}

// itemID canonicalizes the path so short-name and long-name spellings of the
// same directory produce the same stable ID. The lexical path is kept for
// scanning and recycling so callers see the path they selected.
func itemID(path string) string {
	idPath := path
	if canonical, err := safety.CanonicalPath(path); err == nil {
		idPath = canonical
	}
	return maintenance.StableID(moduleID, "dir", strings.ToLower(filepath.Clean(idPath)))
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
