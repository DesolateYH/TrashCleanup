package cleaner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"trashcleanup/internal/safety"
)

type Scanner struct {
	policy      *safety.Policy
	recycleInfo func() (RecycleBinInfo, error)
}

func NewScanner(policy *safety.Policy) *Scanner {
	return &Scanner{policy: policy, recycleInfo: QueryRecycleBin}
}

func (s *Scanner) Scan(ctx context.Context, rules []Rule, opts ScanOptions, onProgress func(Progress)) (ScanResult, error) {
	start := time.Now()
	result := ScanResult{Categories: []CategoryResult{}, Errors: []string{}}
	selected := map[string]bool{}
	if len(opts.Categories) == 0 {
		for _, category := range CategoryOrder {
			selected[category] = true
		}
	} else {
		for _, category := range opts.Categories {
			selected[category] = true
		}
	}

	var indexes []int
	for i, rule := range rules {
		if selected[rule.Category] {
			indexes = append(indexes, i)
		}
	}

	results := make([]RuleResult, len(rules))
	done := make([]bool, len(rules))
	type job struct{ index int }
	jobs := make(chan job)
	var wg sync.WaitGroup

	var progressMu sync.Mutex
	emit := func(p Progress) {
		if onProgress == nil {
			return
		}
		progressMu.Lock()
		defer progressMu.Unlock()
		onProgress(p)
	}

	workers := 4
	if len(indexes) < workers {
		workers = len(indexes)
	}
	if workers == 0 {
		workers = 1
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				results[j.index] = s.safeScanRule(ctx, rules[j.index], opts, emit)
				done[j.index] = true
			}
		}()
	}

feed:
	for _, index := range indexes {
		select {
		case jobs <- job{index: index}:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	result.Canceled = ctx.Err() != nil
	for _, category := range CategoryOrder {
		if !selected[category] {
			continue
		}
		cr := CategoryResult{ID: category, Name: CategoryNames[category], Rules: []RuleResult{}}
		hasRule := false
		for i, rule := range rules {
			if rule.Category != category {
				continue
			}
			hasRule = true
			if !done[i] {
				continue
			}
			cr.Rules = append(cr.Rules, results[i])
			cr.Bytes += results[i].Bytes
			cr.Files += results[i].Files
			if results[i].UnavailableReason == "requires_admin" {
				result.AdminRequired = true
			}
		}
		if !hasRule {
			continue
		}
		result.Categories = append(result.Categories, cr)
		result.TotalBytes += cr.Bytes
		result.TotalFiles += cr.Files
	}
	result.DurationMS = time.Since(start).Milliseconds()
	return result, nil
}

func (s *Scanner) safeScanRule(ctx context.Context, rule Rule, opts ScanOptions, emit func(Progress)) (result RuleResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = RuleResult{
				RuleID: rule.ID, Category: rule.Category, Name: rule.Name,
				Description: rule.Description, Action: rule.Action, Risk: rule.Risk,
				RequiresAdmin: rule.RequiresAdmin, RuleEnabled: rule.Enabled,
				Available: false, UnavailableReason: "internal_error",
				Entries: []Entry{}, Errors: []string{fmt.Sprintf("内部错误: %v", recovered)},
			}
		}
	}()
	return s.scanRule(ctx, rule, opts, emit)
}

func (s *Scanner) scanRule(ctx context.Context, rule Rule, opts ScanOptions, emit func(Progress)) RuleResult {
	result := RuleResult{
		RuleID: rule.ID, Category: rule.Category, Name: rule.Name,
		Description: rule.Description, Action: rule.Action, Risk: rule.Risk,
		RequiresAdmin: rule.RequiresAdmin, RuleEnabled: rule.Enabled,
		Available: true, Entries: []Entry{}, Errors: []string{},
	}
	if rule.RequiresAdmin && !opts.IsAdmin {
		result.Available = false
		result.UnavailableReason = "requires_admin"
		return result
	}
	if rule.Action == ActionEmptyRecycleBin {
		info, err := s.recycleInfo()
		if err != nil {
			result.Errors = appendError(result.Errors, err)
			return result
		}
		result.Bytes = info.Bytes
		result.Files = info.Items
		result.Entries = append(result.Entries, Entry{Path: "回收站", Name: "回收站", Bytes: info.Bytes, Files: info.Items})
		return result
	}

	paths, err := ExpandRulePaths(rule)
	if err != nil {
		result.Available = false
		result.UnavailableReason = "invalid_path"
		result.Errors = appendError(result.Errors, err)
		return result
	}

	var lastEmit time.Time
	for _, root := range paths {
		if ctx.Err() != nil {
			return result
		}
		if err := s.policy.ValidateRuleRoot(root, rule.Builtin); err != nil {
			result.Available = false
			result.UnavailableReason = "unsafe_path"
			result.Errors = appendError(result.Errors, fmt.Errorf("%s: %w", root, err))
			continue
		}
		info, err := os.Lstat(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			result.Skipped++
			result.Errors = appendError(result.Errors, fmt.Errorf("%s: %w", root, err))
			continue
		}
		if reparse, _ := safety.IsReparsePoint(root); reparse {
			result.Skipped++
			continue
		}
		// Mirror the cleaner: a globally excluded rule root (or a root under an
		// excluded ancestor) must not contribute to the scan total, otherwise
		// the scan preview and the actual cleanup disagree.
		if rootExcluded(rule, opts.Exclusions, root, info.IsDir()) {
			result.Skipped++
			continue
		}

		var rootBytes, rootFiles int64
		if !info.IsDir() {
			if !matchesRuleFile(rule, "", root) {
				continue
			}
			rootBytes = info.Size()
			rootFiles = 1
		} else {
			var skipped int64
			rootBytes, rootFiles, skipped = s.walkRoot(ctx, root, rule, opts.Exclusions, func(files, bytes int64, current string) {
				now := time.Now()
				if now.Sub(lastEmit) >= 100*time.Millisecond {
					lastEmit = now
					emit(Progress{
						Category: rule.Category, RuleID: rule.ID,
						ScannedFiles: files, ScannedBytes: bytes, CurrentPath: current,
					})
				}
			})
			result.Skipped += skipped
		}
		result.Bytes += rootBytes
		result.Files += rootFiles
		if rootBytes > 0 {
			result.Entries = append(result.Entries, Entry{
				Path: root, Name: filepath.Base(root), Bytes: rootBytes, Files: rootFiles, IsDir: info.IsDir(),
			})
		}
	}
	emit(Progress{
		Category: rule.Category, RuleID: rule.ID,
		ScannedFiles: result.Files, ScannedBytes: result.Bytes,
	})
	return result
}

func (s *Scanner) walkRoot(ctx context.Context, root string, rule Rule, exclusions []string, emit func(files, bytes int64, current string)) (int64, int64, int64) {
	var bytes, files, skipped int64
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if walkErr != nil {
			skipped++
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
			if reparse, _ := safety.IsReparsePoint(path); reparse {
				skipped++
				return filepath.SkipDir
			}
			if safety.MatchAny(exclusions, path) || safety.MatchRulePath(rule.Exclude, root, path) {
				return filepath.SkipDir
			}
			return nil
		}
		if safety.MatchAny(exclusions, path) || safety.MatchRulePath(rule.Exclude, root, path) {
			return nil
		}
		if !matchesRuleFile(rule, root, path) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			skipped++
			return nil
		}
		bytes += info.Size()
		files++
		emit(files, bytes, path)
		return nil
	})
	return bytes, files, skipped
}
