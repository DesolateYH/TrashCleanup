package largefiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"trashcleanup/internal/safety"
)

const (
	DefaultThresholdBytes int64 = 100 * 1024 * 1024
	DefaultMaxResults           = 500
)

type Options struct {
	Roots          []string
	ThresholdBytes int64
	MaxResults     int
	Exclusions     []string
}

type File struct {
	Path    string    `json:"path"`
	Bytes   int64     `json:"bytes"`
	ModTime time.Time `json:"modTime"`
}

type Progress struct {
	ScannedFiles int64  `json:"scannedFiles"`
	ScannedBytes int64  `json:"scannedBytes"`
	CurrentPath  string `json:"currentPath"`
}

type Result struct {
	Files        []File `json:"files"`
	TotalBytes   int64  `json:"totalBytes"`
	ScannedFiles int64  `json:"scannedFiles"`
	Skipped      int64  `json:"skipped"`
	Canceled     bool   `json:"canceled"`
	DurationMS   int64  `json:"durationMs"`
}

func Scan(ctx context.Context, policy *safety.Policy, opts Options, onProgress func(Progress)) (Result, error) {
	start := time.Now()
	if opts.ThresholdBytes <= 0 {
		opts.ThresholdBytes = DefaultThresholdBytes
	}
	if opts.MaxResults <= 0 {
		opts.MaxResults = DefaultMaxResults
	}
	roots := opts.Roots
	if len(roots) == 0 {
		sysDrive := os.Getenv("SystemDrive")
		if sysDrive == "" {
			sysDrive = "C:"
		}
		roots = []string{sysDrive + `\`}
	}

	result := Result{Files: []File{}}
	var scannedBytes int64
	var lastEmit time.Time
	for _, root := range roots {
		canonical, err := safety.ExpandPath(root)
		if err != nil {
			return result, err
		}
		info, err := os.Stat(canonical)
		if err != nil {
			return result, err
		}
		if !info.IsDir() {
			return result, fmt.Errorf("%q 不是目录", root)
		}
		stats, err := safety.WalkFiles(ctx, canonical, policy, opts.Exclusions, func(path string, info os.FileInfo) error {
			result.ScannedFiles++
			scannedBytes += info.Size()
			if info.Size() >= opts.ThresholdBytes {
				result.Files = append(result.Files, File{Path: path, Bytes: info.Size(), ModTime: info.ModTime()})
			}
			if onProgress != nil {
				now := time.Now()
				if now.Sub(lastEmit) >= 100*time.Millisecond {
					lastEmit = now
					onProgress(Progress{
						ScannedFiles: result.ScannedFiles,
						ScannedBytes: scannedBytes,
						CurrentPath:  path,
					})
				}
			}
			return nil
		})
		result.Skipped += stats.Skipped
		if err != nil {
			if errors.Is(err, context.Canceled) {
				result.Canceled = true
				break
			}
			return result, err
		}
	}

	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Bytes > result.Files[j].Bytes })
	if len(result.Files) > opts.MaxResults {
		result.Files = result.Files[:opts.MaxResults]
	}
	for _, file := range result.Files {
		result.TotalBytes += file.Bytes
	}
	result.DurationMS = time.Since(start).Milliseconds()
	return result, nil
}
