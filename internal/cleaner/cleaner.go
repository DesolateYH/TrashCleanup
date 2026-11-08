package cleaner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"trashcleanup/internal/config"
	"trashcleanup/internal/safety"
)

type Cleaner struct {
	policy       *safety.Policy
	logger       *config.Logger
	recycleInfo  func() (RecycleBinInfo, error)
	emptyRecycle func() error
	isReparse    func(string) (bool, error)
}

func NewCleaner(policy *safety.Policy, logger *config.Logger) *Cleaner {
	return &Cleaner{
		policy: policy, logger: logger,
		recycleInfo: QueryRecycleBin, emptyRecycle: EmptyRecycleBin,
		isReparse: safety.IsReparsePoint,
	}
}

func (c *Cleaner) Clean(ctx context.Context, rules []Rule, ruleIDs []string, opts CleanOptions) (CleanReport, error) {
	start := time.Now()
	report := CleanReport{Skipped: []SkippedItem{}, Errors: []string{}}
	byID := map[string]Rule{}
	for _, rule := range rules {
		byID[rule.ID] = rule
	}

	var chosen []Rule
	seen := map[string]bool{}
	for _, id := range ruleIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		rule, ok := byID[id]
		if !ok {
			report.Errors = appendError(report.Errors, fmt.Errorf("未知规则: %s", id))
			continue
		}
		if !rule.Enabled {
			report.Errors = appendError(report.Errors, fmt.Errorf("规则已禁用: %s", rule.Name))
			continue
		}
		if rule.RequiresAdmin && !opts.IsAdmin {
			report.Errors = appendError(report.Errors, fmt.Errorf("需要管理员权限: %s", rule.Name))
			continue
		}
		chosen = append(chosen, rule)
	}
	if len(chosen) == 0 {
		report.DurationMS = time.Since(start).Milliseconds()
		return report, errors.New("没有可清理的规则")
	}

	for _, rule := range chosen {
		if ctx.Err() != nil {
			report.Canceled = true
			break
		}
		if rule.Action == ActionEmptyRecycleBin {
			c.emptyBin(rule, &report)
			continue
		}
		c.cleanRule(ctx, rule, opts, &report)
	}
	report.DurationMS = time.Since(start).Milliseconds()
	return report, nil
}

func (c *Cleaner) emptyBin(rule Rule, report *CleanReport) {
	before, err := c.recycleInfo()
	if err != nil {
		report.Errors = appendError(report.Errors, err)
		return
	}
	if before.Items == 0 {
		c.log(rule.ID, "回收站", 0, "skipped", "回收站为空")
		return
	}
	if err := c.emptyRecycle(); err != nil {
		report.Errors = appendError(report.Errors, err)
		c.log(rule.ID, "回收站", 0, "failed", err.Error())
		return
	}
	after, err := c.recycleInfo()
	if err != nil {
		after = RecycleBinInfo{}
	}
	freed := before.Bytes - after.Bytes
	if freed < 0 {
		freed = 0
	}
	report.FreedBytes += freed
	report.DeletedEntries++
	c.log(rule.ID, "回收站", freed, "deleted", "")
}

func (c *Cleaner) cleanRule(ctx context.Context, rule Rule, opts CleanOptions, report *CleanReport) {
	paths, err := ExpandRulePaths(rule)
	if err != nil {
		report.Errors = appendError(report.Errors, err)
		return
	}
	for _, root := range paths {
		if ctx.Err() != nil {
			report.Canceled = true
			return
		}
		if err := c.policy.ValidateRuleRoot(root, rule.Builtin); err != nil {
			report.Errors = appendError(report.Errors, fmt.Errorf("%s: %w", root, err))
			c.log(rule.ID, root, 0, "blocked", err.Error())
			continue
		}
		info, err := os.Lstat(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			report.Errors = appendError(report.Errors, fmt.Errorf("%s: %w", root, err))
			continue
		}
		reparse, err := c.isReparse(root)
		if err != nil {
			c.skip(rule, root, 0, "无法检查重解析点: "+err.Error(), report)
			continue
		}
		if reparse {
			c.skip(rule, root, 0, "重解析点/符号链接", report)
			continue
		}
		if rootExcluded(rule, opts.Exclusions, root, info.IsDir()) {
			c.skip(rule, root, 0, "排除项", report)
			continue
		}
		if !info.IsDir() {
			if !matchesRuleFile(rule, "", root) {
				continue
			}
			c.deleteTarget(rule, root, root, info.Size(), true, report)
			continue
		}

		files, dirs := c.collectTargets(ctx, root, rule, opts.Exclusions, report)
		for _, file := range files {
			if ctx.Err() != nil {
				report.Canceled = true
				return
			}
			fi, err := os.Lstat(file)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				c.skip(rule, file, 0, err.Error(), report)
				continue
			}
			c.deleteTarget(rule, root, file, fi.Size(), false, report)
		}
		if rule.DeleteMode == DeleteContents {
			sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
			for _, dir := range dirs {
				c.removeDir(rule, dir, report)
			}
		}
	}
}

// rootExcluded reports whether the rule root itself is covered by a global
// exclusion (including an excluded ancestor directory) or by the rule's own
// exclude patterns. File roots also match on their base name so an exact-file
// rule cannot bypass an exclusion.
func rootExcluded(rule Rule, exclusions []string, root string, isDir bool) bool {
	if safety.IsExcluded(exclusions, root) {
		return true
	}
	if !isDir && safety.MatchAny(exclusions, filepath.Base(root)) {
		return true
	}
	if len(rule.Exclude) == 0 {
		return false
	}
	if safety.MatchAny(rule.Exclude, root) || safety.MatchRulePath(rule.Exclude, root, root) {
		return true
	}
	return !isDir && safety.MatchAny(rule.Exclude, filepath.Base(root))
}

func (c *Cleaner) collectTargets(ctx context.Context, root string, rule Rule, exclusions []string, report *CleanReport) (files, dirs []string) {
	unreadable := map[string]bool{}
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			// Record the failure instead of silently pretending the subtree
			// was clean; unreadable directories are never descended into.
			unreadable[path] = true
			c.skip(rule, path, 0, "无法访问: "+err.Error(), report)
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
			reparse, err := c.isReparse(path)
			if err != nil {
				// Fail closed: never descend into a directory whose reparse
				// attribute cannot be queried.
				c.skip(rule, path, 0, "无法检查重解析点: "+err.Error(), report)
				return filepath.SkipDir
			}
			if reparse {
				return filepath.SkipDir
			}
			if safety.MatchAny(exclusions, path) || safety.MatchRulePath(rule.Exclude, root, path) {
				return filepath.SkipDir
			}
			if rule.DeleteMode == DeleteContents {
				dirs = append(dirs, path)
			}
			return nil
		}
		if safety.MatchAny(exclusions, path) || safety.MatchRulePath(rule.Exclude, root, path) {
			return nil
		}
		if !matchesRuleFile(rule, root, path) {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if len(unreadable) > 0 {
		// A directory that was queued before its ReadDir failed must not be
		// removed or reported a second time.
		filtered := dirs[:0]
		for _, dir := range dirs {
			if !unreadable[dir] {
				filtered = append(filtered, dir)
			}
		}
		dirs = filtered
	}
	if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
		report.Errors = appendError(report.Errors, fmt.Errorf("遍历 %s: %w", root, walkErr))
		c.log(rule.ID, root, 0, "failed", walkErr.Error())
	}
	return files, dirs
}

func (c *Cleaner) removeDir(rule Rule, dir string, report *CleanReport) {
	if err := os.Remove(dir); err != nil {
		// A directory that still holds skipped files is expected; only
		// unexpected removal failures are reported.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ERROR_DIR_NOT_EMPTY) {
			return
		}
		c.skip(rule, dir, 0, err.Error(), report)
	}
}

func (c *Cleaner) deleteTarget(rule Rule, root, target string, size int64, standalone bool, report *CleanReport) {
	var err error
	if standalone {
		err = c.policy.ValidateExactTarget(target)
	} else {
		err = c.policy.ValidateDeleteTarget(target, root)
	}
	if err != nil {
		c.skip(rule, target, size, err.Error(), report)
		return
	}
	if err := os.Remove(target); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		c.skip(rule, target, size, err.Error(), report)
		return
	}
	report.FreedBytes += size
	report.DeletedFiles++
	report.DeletedEntries++
	c.log(rule.ID, target, size, "deleted", "")
}

func (c *Cleaner) skip(rule Rule, path string, size int64, reason string, report *CleanReport) {
	appendSkipped(report, path, reason, size)
	c.log(rule.ID, path, size, "skipped", reason)
}

func (c *Cleaner) log(ruleID, path string, size int64, result, reason string) {
	if c.logger != nil {
		c.logger.LogClean(ruleID, path, size, result, reason)
	}
}
