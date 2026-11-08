package safety

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

type WalkStats struct {
	Scanned int64
	Skipped int64
}

func WalkFiles(ctx context.Context, root string, policy *Policy, exclusions []string, fn func(path string, info os.FileInfo) error) (WalkStats, error) {
	var stats WalkStats
	if IsExcluded(exclusions, root) {
		return stats, fmt.Errorf("遍历根目录 %q 被排除项覆盖", root)
	}
	reparse, err := HasReparseComponent(root)
	if err != nil {
		return stats, fmt.Errorf("检查遍历根目录 %q 失败: %w", root, err)
	}
	if reparse {
		return stats, fmt.Errorf("遍历根目录 %q 或其上级目录是重解析点/符号链接", root)
	}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if walkErr != nil {
			stats.Skipped++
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
			reparse, err := IsReparsePoint(path)
			if err != nil {
				// Fail closed: do not descend into a directory whose
				// attributes cannot be queried.
				stats.Skipped++
				return filepath.SkipDir
			}
			if reparse {
				stats.Skipped++
				return filepath.SkipDir
			}
			if policy.IsSystemPath(path) || MatchAny(exclusions, path) {
				return filepath.SkipDir
			}
			return nil
		}
		if policy.IsSystemPath(path) || MatchAny(exclusions, path) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			stats.Skipped++
			return nil
		}
		stats.Scanned++
		return fn(path, info)
	})
	if ctx.Err() != nil {
		return stats, ctx.Err()
	}
	return stats, err
}
