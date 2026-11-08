package duplicates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"trashcleanup/internal/safety"
)

const DefaultMinSizeBytes int64 = 1024 * 1024

type Options struct {
	Roots        []string
	MinSizeBytes int64
	Exclusions   []string
}

type FileRef struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

type Group struct {
	Size  int64     `json:"size"`
	Hash  string    `json:"hash"`
	Files []FileRef `json:"files"`
}

type Progress struct {
	ScannedFiles int64  `json:"scannedFiles"`
	HashedFiles  int64  `json:"hashedFiles"`
	CurrentPath  string `json:"currentPath"`
}

type Result struct {
	Groups         []Group `json:"groups"`
	DuplicateBytes int64   `json:"duplicateBytes"`
	ScannedFiles   int64   `json:"scannedFiles"`
	Unreadable     int64   `json:"unreadable"`
	Canceled       bool    `json:"canceled"`
	DurationMS     int64   `json:"durationMs"`
}

func hashFile(path string, limit int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var reader io.Reader = f
	if limit > 0 {
		reader = io.LimitReader(f, limit)
	}
	if _, err := io.Copy(h, reader); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func Scan(ctx context.Context, policy *safety.Policy, opts Options, onProgress func(Progress)) (Result, error) {
	start := time.Now()
	if opts.MinSizeBytes <= 0 {
		opts.MinSizeBytes = DefaultMinSizeBytes
	}
	roots := opts.Roots
	if len(roots) == 0 {
		sysDrive := os.Getenv("SystemDrive")
		if sysDrive == "" {
			sysDrive = "C:"
		}
		roots = []string{sysDrive + `\`}
	}

	result := Result{Groups: []Group{}}
	bySize := map[int64][]string{}
	var lastEmit time.Time
	emit := func(scanned, hashed int64, path string) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if now.Sub(lastEmit) < 100*time.Millisecond {
			return
		}
		lastEmit = now
		onProgress(Progress{ScannedFiles: scanned, HashedFiles: hashed, CurrentPath: path})
	}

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
		_, err = safety.WalkFiles(ctx, canonical, policy, opts.Exclusions, func(path string, info os.FileInfo) error {
			if info.Size() < opts.MinSizeBytes {
				return nil
			}
			result.ScannedFiles++
			bySize[info.Size()] = append(bySize[info.Size()], path)
			emit(result.ScannedFiles, 0, path)
			return nil
		})
		if err != nil {
			if errors.Is(err, context.Canceled) {
				result.Canceled = true
				break
			}
			return result, err
		}
	}
	if result.Canceled {
		result.DurationMS = time.Since(start).Milliseconds()
		return result, nil
	}

	type partialKey struct {
		size int64
		hash string
	}
	partials := map[partialKey][]string{}
	var hashed int64
	for size, paths := range bySize {
		if len(paths) < 2 {
			continue
		}
		for _, path := range paths {
			if ctx.Err() != nil {
				result.Canceled = true
				result.DurationMS = time.Since(start).Milliseconds()
				return result, nil
			}
			sum, err := hashFile(path, 64*1024)
			if err != nil {
				result.Unreadable++
				continue
			}
			hashed++
			key := partialKey{size: size, hash: sum}
			partials[key] = append(partials[key], path)
			emit(result.ScannedFiles, hashed, path)
		}
	}

	for key, paths := range partials {
		if len(paths) < 2 {
			continue
		}
		full := map[string][]string{}
		for _, path := range paths {
			if ctx.Err() != nil {
				result.Canceled = true
				result.DurationMS = time.Since(start).Milliseconds()
				return result, nil
			}
			sum, err := hashFile(path, 0)
			if err != nil {
				result.Unreadable++
				continue
			}
			full[sum] = append(full[sum], path)
			emit(result.ScannedFiles, hashed, path)
		}
		for sum, same := range full {
			if len(same) < 2 {
				continue
			}
			files := make([]FileRef, 0, len(same))
			for _, path := range same {
				files = append(files, FileRef{Path: path, Bytes: key.size})
			}
			result.Groups = append(result.Groups, Group{Size: key.size, Hash: sum, Files: files})
			result.DuplicateBytes += key.size * int64(len(same)-1)
		}
	}

	sort.Slice(result.Groups, func(i, j int) bool {
		wasteI := result.Groups[i].Size * int64(len(result.Groups[i].Files)-1)
		wasteJ := result.Groups[j].Size * int64(len(result.Groups[j].Files)-1)
		if wasteI == wasteJ {
			return result.Groups[i].Size > result.Groups[j].Size
		}
		return wasteI > wasteJ
	})
	result.DurationMS = time.Since(start).Milliseconds()
	return result, nil
}
