// Package oldinstallers finds old installer packages under user-selected
// folders and moves them to the Recycle Bin. It never permanently deletes a
// file and never runs an installer.
package oldinstallers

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
	moduleID      = "files.oldinstallers"
	actionRecycle = "recycle"

	// defaultOlderThanDays is used when the scan request does not specify a
	// positive threshold.
	defaultOlderThanDays = 90

	dateLayout = "2006-01-02 15:04"
)

// installerExtensions are the file extensions treated as installer packages.
// Comparisons are lower-cased so the check is case-insensitive.
var installerExtensions = map[string]bool{
	".exe":  true,
	".msi":  true,
	".msix": true,
	".appx": true,
	".zip":  true,
	".7z":   true,
	".rar":  true,
	".iso":  true,
}

// Reasons recorded in Report.Skipped when a selected file is not recycled.
// They are stable, machine-readable identifiers.
const (
	reasonUnknownItem   = "unknown_item"
	reasonAlreadyGone   = "already_gone"
	reasonNotFile       = "not_a_file"
	reasonNotInstaller  = "not_installer"
	reasonNotOldEnough  = "not_old_enough"
	reasonReparsePoint  = "reparse_point"
	reasonReadFailed    = "read_failed"
	reasonExcluded      = "excluded"
	reasonProtected     = "protected_path"
	reasonOutsideRoot   = "outside_allowed_root"
	reasonRecycleFailed = "recycle_failed"
)

// scannedFile is the state remembered for one scanned installer. The path is
// kept lexical so the user sees the path that was scanned.
type scannedFile struct {
	path string
}

// selectedFile is one selected item resolved through the most recent scan.
type selectedFile struct {
	id   string
	path string
}

// module implements maintenance.Module for old installer packages. It
// remembers the files, roots, exclusions and age cutoff from its most recent
// scan so execution can map opaque IDs back to paths and re-apply the same
// safeguards. The service already limits requests to the current scan session.
type module struct {
	mu         sync.Mutex
	scanned    map[string]scannedFile
	roots      []string
	exclusions []string
	cutoff     time.Time
}

// New returns the old installer maintenance module.
func New() maintenance.Module {
	return &module{scanned: map[string]scannedFile{}}
}

// Meta implements maintenance.Module.
func (*module) Meta() maintenance.Meta {
	return maintenance.Meta{
		ID:            moduleID,
		Group:         maintenance.GroupFiles,
		Name:          "旧安装包",
		Description:   "扫描下载等用户目录中的安装包（exe、msi、msix、appx、zip、7z、rar、iso），找出超过指定天数未修改的文件并移入回收站。",
		Risk:          maintenance.RiskMedium,
		RequiresAdmin: false,
		DefaultScan:   false,
		Actions: []maintenance.ActionSpec{
			{Name: actionRecycle, Label: "移入回收站"},
		},
		SupportsBackup: false,
		Notice:         "旧安装包只会移入回收站，可在回收站中还原；不会永久删除。请确认这些安装包不再需要后再执行。",
	}
}

// Scan walks the requested roots and reports every installer file whose
// modification time is older than the configured threshold. Missing roots are
// reported as warnings so one inaccessible folder does not abort the scan.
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
		return result, errors.New("旧安装包: Env 不能为空")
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
			result.UnavailableReason = "无法定位下载目录"
		}
		return result, nil
	}
	result.Available = true

	exclusions := append([]string{}, opts.Exclusions...)
	exclusions = append(exclusions, env.Exclusions...)
	cutoff := ageCutoff(env, opts.OlderThanDays)

	scanned := make(map[string]scannedFile)
	defer func() {
		m.mu.Lock()
		m.scanned = scanned
		m.roots = append([]string{}, roots...)
		m.exclusions = append([]string{}, exclusions...)
		m.cutoff = cutoff
		m.mu.Unlock()
	}()

	for _, root := range roots {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if err := walkRoot(ctx, env, root, cutoff, exclusions, &result, func(item maintenance.Item, file scannedFile) {
			if _, exists := scanned[item.ID]; exists {
				return
			}
			result.Items = append(result.Items, item)
			result.Bytes += item.Bytes
			result.ItemCount++
			scanned[item.ID] = file
			emitProgress(progress, item, result.ItemCount, result.Bytes)
		}); err != nil {
			return result, err
		}
	}

	return result, nil
}

// Execute re-checks every selected file before moving it to the Recycle Bin. A
// failed recycle leaves the file in place and is reported; there is no
// permanent-delete fallback.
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
		return report, errors.New("旧安装包: 回收站操作未配置")
	}

	selected, unknown := m.lookup(req.ItemIDs)
	for _, id := range unknown {
		report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: id, Reason: reasonUnknownItem})
	}
	roots, exclusions, cutoff := m.executionContext(env)

	for _, target := range selected {
		if ctx.Err() != nil {
			report.Canceled = true
			break
		}

		reason, size, _ := checkFile(env, exclusions, roots, cutoff, target.path)
		if reason != "" {
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: target.id, Reason: reason})
			logResult(env, target.path, 0, "skipped", reason)
			if reason != reasonAlreadyGone {
				report.Warnings = append(report.Warnings, fmt.Sprintf("跳过文件 %q：%s", target.path, reasonText(reason)))
			}
			continue
		}

		recycled, recycleErr := env.Recycle([]string{target.path})
		if recycleErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("将旧安装包 %q 移入回收站失败: %v", target.path, recycleErr))
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: target.id, Reason: reasonRecycleFailed})
			logResult(env, target.path, 0, "failed", recycleErr.Error())
			continue
		}
		if recycled < 1 {
			report.Errors = append(report.Errors, fmt.Sprintf("旧安装包 %q 未能移入回收站", target.path))
			report.Skipped = append(report.Skipped, maintenance.SkippedItem{ID: target.id, Reason: reasonRecycleFailed})
			logResult(env, target.path, 0, "failed", "回收站未接受该文件")
			continue
		}

		report.Affected++
		report.FreedBytes += size
		m.forget(target.id)
		logResult(env, target.path, size, "recycled", "")
		if progress != nil {
			progress(maintenance.Progress{
				ScannedItems: report.Affected,
				ScannedBytes: report.FreedBytes,
				CurrentItem:  filepath.Base(target.path),
				Message:      "已将旧安装包移入回收站",
			})
		}
	}
	return report, nil
}

// Preview lists the installer files Execute would move to the Recycle Bin,
// including their size and modification time.
func (m *module) Preview(ctx context.Context, env *maintenance.Env, req maintenance.ExecuteRequest) (string, error) {
	if err := validateRequest(env, req); err != nil {
		return "", err
	}
	if len(req.ItemIDs) == 0 {
		return "未选择任何旧安装包。", nil
	}

	selected, unknown := m.lookup(req.ItemIDs)
	if len(unknown) > 0 {
		return "", fmt.Errorf("旧安装包: 条目 %q 不在本次扫描结果中", unknown[0])
	}
	if len(selected) == 0 {
		return "未选择任何旧安装包。", nil
	}

	roots, exclusions, cutoff := m.executionContext(env)
	type previewEntry struct {
		path    string
		bytes   int64
		modTime time.Time
	}
	var ready []previewEntry
	var skipped []string
	for _, target := range selected {
		reason, size, modTime := checkFile(env, exclusions, roots, cutoff, target.path)
		if reason != "" {
			skipped = append(skipped, fmt.Sprintf("- %s：%s", target.path, reasonText(reason)))
			continue
		}
		ready = append(ready, previewEntry{path: target.path, bytes: size, modTime: modTime})
	}

	lines := []string{}
	if len(ready) == 0 {
		lines = append(lines, "没有仍符合条件的旧安装包可供移入回收站。")
	} else {
		lines = append(lines, fmt.Sprintf("将把以下 %d 个旧安装包移入回收站：", len(ready)))
		for _, entry := range ready {
			lines = append(lines, fmt.Sprintf("- %s（大小 %s，修改于 %s）", entry.path, formatSize(entry.bytes), entry.modTime.Format(dateLayout)))
		}
	}
	if len(skipped) > 0 {
		lines = append(lines, "", "以下已选择项目不会移入回收站：")
		lines = append(lines, skipped...)
	}
	if len(ready) > 0 {
		lines = append(lines,
			"",
			"执行前会再次确认文件仍存在、扩展名受支持、未被修改且路径安全；不符合条件的项目会跳过。",
			"文件只会移入回收站，可在回收站中还原，不会永久删除。",
		)
	}
	return strings.Join(lines, "\n"), nil
}

// lookup resolves item IDs through the most recent scan, preserving request
// order and dropping duplicates. IDs that are not in the scan are returned
// separately so the caller can report them.
func (m *module) lookup(ids []string) (selected []selectedFile, unknown []string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	selected = make([]selectedFile, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		file, ok := m.scanned[id]
		if !ok {
			unknown = append(unknown, id)
			continue
		}
		selected = append(selected, selectedFile{id: id, path: file.path})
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
	m.scanned = map[string]scannedFile{}
	m.roots = nil
	m.exclusions = nil
	m.cutoff = time.Time{}
}

// executionContext returns the roots, exclusions and cutoff used by the scan,
// combined with the current Env exclusions so a path excluded before or after
// the scan is never recycled.
func (m *module) executionContext(env *maintenance.Env) (roots []string, exclusions []string, cutoff time.Time) {
	m.mu.Lock()
	roots = append([]string{}, m.roots...)
	exclusions = append([]string{}, m.exclusions...)
	cutoff = m.cutoff
	m.mu.Unlock()
	if env != nil {
		exclusions = append(exclusions, env.Exclusions...)
	}
	if cutoff.IsZero() {
		cutoff = ageCutoff(env, defaultOlderThanDays)
	}
	return roots, exclusions, cutoff
}

// validateRequest checks the module, action and options shared by Execute and
// Preview.
func validateRequest(env *maintenance.Env, req maintenance.ExecuteRequest) error {
	if env == nil {
		return errors.New("旧安装包: Env 不能为空")
	}
	if req.ModuleID != moduleID {
		return fmt.Errorf("旧安装包: 模块 ID %q 不匹配", req.ModuleID)
	}
	if req.Action != actionRecycle {
		return fmt.Errorf("旧安装包: 不支持动作 %q", req.Action)
	}
	if len(req.Options) > 0 {
		return errors.New("旧安装包: 不支持任何选项")
	}
	return nil
}

// resolveRoots validates and de-duplicates the scan roots. An empty request
// falls back to the user's Downloads folder. Invalid explicit roots are
// returned as warnings instead of silently falling back to defaults.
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

	if env == nil || strings.TrimSpace(env.Paths.UserProfile) == "" {
		return nil, warnings, false
	}
	add(filepath.Join(env.Paths.UserProfile, "Downloads"))
	return resolved, warnings, false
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

// walkRoot scans one root for old installer files. Missing or inaccessible
// roots become warnings; only cancellation is fatal.
func walkRoot(ctx context.Context, env *maintenance.Env, root string, cutoff time.Time, exclusions []string, result *maintenance.ModuleResult, add func(maintenance.Item, scannedFile)) error {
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
			if env.Policy != nil && env.Policy.IsSystemPath(path) {
				return filepath.SkipDir
			}
			return nil
		}
		if !installerExtensions[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		if safety.IsExcluded(exclusions, path) {
			return nil
		}
		if env.Policy != nil && env.Policy.IsSystemPath(path) {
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
		info, err := d.Info()
		if err != nil {
			addWarning(result, fmt.Sprintf("读取文件 %q 的信息失败: %v", path, err))
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if !info.ModTime().Before(cutoff) {
			return nil
		}
		add(makeItem(path, info), scannedFile{path: path})
		return nil
	})
	if walkErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("遍历旧安装包根目录 %q 失败: %w", root, walkErr)
	}
	return nil
}

// checkFile verifies a selected file still satisfies every scan condition. It
// returns an empty reason, the current size and modification time when the file
// may be recycled.
func checkFile(env *maintenance.Env, exclusions []string, roots []string, cutoff time.Time, path string) (string, int64, time.Time) {
	if safety.IsExcluded(exclusions, path) {
		return reasonExcluded, 0, time.Time{}
	}
	if !isUnderAnyRoot(path, roots) {
		return reasonOutsideRoot, 0, time.Time{}
	}
	if env != nil && env.Policy != nil && env.Policy.IsSystemPath(path) {
		return reasonProtected, 0, time.Time{}
	}

	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return reasonAlreadyGone, 0, time.Time{}
		}
		return reasonReadFailed, 0, time.Time{}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return reasonReparsePoint, 0, time.Time{}
	}
	if !info.Mode().IsRegular() {
		return reasonNotFile, 0, time.Time{}
	}
	if !installerExtensions[strings.ToLower(filepath.Ext(path))] {
		return reasonNotInstaller, 0, time.Time{}
	}

	// HasReparseComponent also detects an ancestor replaced by a junction or
	// mount point between scan and execute, not just a redirected leaf.
	reparse, err := safety.HasReparseComponent(path)
	if err != nil {
		return reasonReadFailed, 0, time.Time{}
	}
	if reparse {
		return reasonReparsePoint, 0, time.Time{}
	}
	if !info.ModTime().Before(cutoff) {
		return reasonNotOldEnough, 0, time.Time{}
	}
	return "", info.Size(), info.ModTime()
}

// makeItem builds the display item for one installer file.
func makeItem(path string, info os.FileInfo) maintenance.Item {
	modTime := info.ModTime()
	return maintenance.Item{
		ID:                itemID(path),
		Name:              filepath.Base(path),
		Detail:            fmt.Sprintf("旧安装包，大小 %s，修改于 %s", formatSize(info.Size()), modTime.Format(dateLayout)),
		Path:              path,
		Bytes:             info.Size(),
		Risk:              maintenance.RiskMedium,
		RequiresAdmin:     false,
		State:             "ready",
		SelectedByDefault: false,
	}
}

// itemID canonicalizes the path so short-name and long-name spellings of the
// same file produce the same stable ID. The lexical path is kept for scanning
// and recycling so callers see the path they selected.
func itemID(path string) string {
	idPath := path
	if canonical, err := safety.CanonicalPath(path); err == nil {
		idPath = canonical
	}
	return maintenance.StableID(moduleID, "file", strings.ToLower(filepath.Clean(idPath)))
}

// ageCutoff returns the modification-time boundary for the configured age.
func ageCutoff(env *maintenance.Env, days int) time.Time {
	if days <= 0 {
		days = defaultOlderThanDays
	}
	now := time.Now
	if env != nil && env.Now != nil {
		now = env.Now
	}
	return now().AddDate(0, 0, -days)
}

// formatSize renders a byte count with binary units for display.
func formatSize(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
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
		return "文件已不存在"
	case reasonNotFile:
		return "路径已不是普通文件"
	case reasonNotInstaller:
		return "文件扩展名不是受支持的安装包类型"
	case reasonNotOldEnough:
		return "文件修改时间不再早于阈值"
	case reasonReparsePoint:
		return "路径是重解析点/符号链接"
	case reasonReadFailed:
		return "无法读取文件"
	case reasonExcluded:
		return "路径被排除项覆盖"
	case reasonProtected:
		return "路径位于受保护的系统位置"
	case reasonOutsideRoot:
		return "路径不在本次扫描的目录内"
	default:
		return reason
	}
}

func addWarning(result *maintenance.ModuleResult, warning string) {
	result.Warnings = append(result.Warnings, warning)
}

func logResult(env *maintenance.Env, path string, bytes int64, result, reason string) {
	if env != nil && env.Logger != nil {
		env.Logger.LogClean(moduleID, path, bytes, result, reason)
	}
}

func emitProgress(progress func(maintenance.Progress), item maintenance.Item, count, bytes int64) {
	if progress == nil {
		return
	}
	progress(maintenance.Progress{
		ScannedItems: count,
		ScannedBytes: bytes,
		CurrentItem:  item.Name,
		Message:      item.Path,
	})
}
