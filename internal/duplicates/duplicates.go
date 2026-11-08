package duplicates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

// canonicalRoots normalizes roots with safety.CanonicalPath and drops any root
// that duplicates or is nested inside another requested root, so overlapping
// request roots cannot enumerate the same file twice. The containment check is
// order-independent: the outermost root wins regardless of request order.
// filepath.Rel compares Windows path components case-insensitively.
func canonicalRoots(roots []string) ([]string, error) {
	canonical := make([]string, 0, len(roots))
	seen := make(map[string]bool, len(roots))
	for _, root := range roots {
		normalized, err := safety.CanonicalPath(root)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(normalized)
		if seen[key] {
			continue
		}
		seen[key] = true
		canonical = append(canonical, normalized)
	}
	accepted := make([]string, 0, len(canonical))
	for i, candidate := range canonical {
		covered := false
		for j, other := range canonical {
			if i != j && pathWithin(candidate, other) {
				covered = true
				break
			}
		}
		if !covered {
			accepted = append(accepted, candidate)
		}
	}
	return accepted, nil
}

func pathWithin(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	rel = strings.ToLower(rel)
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// canonicalExclusions normalizes exclusion entries so they match the canonical
// paths returned by WalkFiles (e.g. 8.3 short names become long names). Blank
// entries are dropped, and an entry that cannot be normalized keeps its
// original form.
func canonicalExclusions(exclusions []string) []string {
	out := make([]string, 0, len(exclusions))
	for _, exclusion := range exclusions {
		if strings.TrimSpace(exclusion) == "" {
			continue
		}
		canonical, err := safety.CanonicalPath(exclusion)
		if err != nil {
			out = append(out, exclusion)
			continue
		}
		out = append(out, canonical)
	}
	return out
}

func firstPath(group Group) string {
	if len(group.Files) == 0 {
		return ""
	}
	return group.Files[0].Path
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
	roots, err := canonicalRoots(roots)
	if err != nil {
		return result, err
	}
	exclusions := canonicalExclusions(opts.Exclusions)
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

	for _, canonical := range roots {
		info, err := os.Stat(canonical)
		if err != nil {
			return result, err
		}
		if !info.IsDir() {
			return result, fmt.Errorf("%q 不是目录", canonical)
		}
		_, err = safety.WalkFiles(ctx, canonical, policy, exclusions, func(path string, info os.FileInfo) error {
			if info.Size() < opts.MinSizeBytes {
				return nil
			}
			result.ScannedFiles++
			bySize[info.Size()] = append(bySize[info.Size()], path)
			emit(result.ScannedFiles, 0, path)
			return nil
		})
		if err != nil {
			// A canceled or expired context returns a partial result rather
			// than a fatal error. context.DeadlineExceeded surfaces through
			// ctx.Err(); WalkFiles only returns it once the context is done.
			if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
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
		gi, gj := result.Groups[i], result.Groups[j]
		wasteI := gi.Size * int64(len(gi.Files)-1)
		wasteJ := gj.Size * int64(len(gj.Files)-1)
		if wasteI != wasteJ {
			return wasteI > wasteJ
		}
		if gi.Size != gj.Size {
			return gi.Size > gj.Size
		}
		if gi.Hash != gj.Hash {
			return gi.Hash < gj.Hash
		}
		return firstPath(gi) < firstPath(gj)
	})
	result.DurationMS = time.Since(start).Milliseconds()
	return result, nil
}
