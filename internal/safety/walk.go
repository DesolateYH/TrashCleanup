package safety

import (
	"context"
	"os"
	"path/filepath"
)

type WalkStats struct {
	Scanned int64
	Skipped int64
}

func WalkFiles(ctx context.Context, root string, policy *Policy, exclusions []string, fn func(path string, info os.FileInfo) error) (WalkStats, error) {
	var stats WalkStats
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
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
			if reparse, _ := IsReparsePoint(path); reparse {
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
