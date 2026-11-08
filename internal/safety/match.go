package safety

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

var windowsEnvPattern = regexp.MustCompile(`%([^%]+)%`)

func ExpandEnv(value string) string {
	return windowsEnvPattern.ReplaceAllStringFunc(value, func(token string) string {
		name := token[1 : len(token)-1]
		if resolved, ok := os.LookupEnv(name); ok {
			return resolved
		}
		return token
	})
}

// stripWindowsPrefix removes Windows extended-length and device path prefixes so
// that aliases like `\\?\C:\Windows` and `\\.\C:\Windows` are inspected as the
// regular `C:\Windows` path.
func stripWindowsPrefix(value string) string {
	if len(value) >= 8 && strings.EqualFold(value[:8], `\\?\UNC\`) {
		return `\\` + value[8:]
	}
	if len(value) >= 4 && (value[:4] == `\\?\` || value[:4] == `\\.\`) {
		return value[4:]
	}
	return value
}

func normalizePath(value string) (string, error) {
	expanded := strings.TrimSpace(ExpandEnv(value))
	if expanded == "" {
		return "", fmt.Errorf("路径为空")
	}
	abs, err := filepath.Abs(stripWindowsPrefix(expanded))
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func ExpandPath(pattern string) (string, error) {
	return normalizePath(pattern)
}

func ExpandWildcardPath(pattern string) ([]string, error) {
	if !strings.ContainsAny(pattern, "*?") {
		p, err := ExpandPath(pattern)
		if err != nil {
			return nil, err
		}
		return []string{p}, nil
	}
	abs, err := ExpandPath(pattern)
	if err != nil {
		return nil, err
	}
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs, vol)
	rest = strings.TrimPrefix(rest, string(filepath.Separator))
	segments := strings.Split(rest, string(filepath.Separator))
	current := []string{vol + string(filepath.Separator)}
	for _, segment := range segments {
		if segment == "" {
			continue
		}
		if !strings.ContainsAny(segment, "*?") {
			for i := range current {
				current[i] = filepath.Join(current[i], segment)
			}
			continue
		}
		var next []string
		for _, base := range current {
			entries, err := os.ReadDir(base)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if MatchSegment(segment, entry.Name()) {
					next = append(next, filepath.Join(base, entry.Name()))
				}
			}
		}
		current = next
	}
	return current, nil
}

func normalizeMatch(s string) string {
	s = filepath.ToSlash(s)
	if runtime.GOOS == "windows" {
		s = strings.ToLower(s)
	}
	return s
}

func MatchSegment(pattern, name string) bool {
	ok, err := path.Match(normalizeMatch(pattern), normalizeMatch(name))
	return err == nil && ok
}

func globToRegexp(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	runes := []rune(glob)
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '*':
			if i+1 < len(runes) && runes[i+1] == '*' {
				if i+2 < len(runes) && runes[i+2] == '/' {
					// `**/` also matches zero directories.
					b.WriteString("(?:.*/)?")
					i += 2
				} else {
					b.WriteString(".*")
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(runes[i])))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

var globCache sync.Map

func globToRegexpCached(glob string) (*regexp.Regexp, error) {
	if cached, ok := globCache.Load(glob); ok {
		return cached.(*regexp.Regexp), nil
	}
	compiled, err := globToRegexp(glob)
	if err != nil {
		return nil, err
	}
	globCache.Store(glob, compiled)
	return compiled, nil
}

func MatchPath(pattern, target string) bool {
	pat := normalizeMatch(pattern)
	tgt := normalizeMatch(target)
	if pat == "" {
		return false
	}
	if re, err := globToRegexpCached(pat); err == nil && re.MatchString(tgt) {
		return true
	}
	if strings.HasSuffix(pat, "/**") {
		prefix := strings.TrimSuffix(pat, "/**")
		if prefix != "" {
			if re, err := globToRegexpCached(prefix); err == nil && re.MatchString(tgt) {
				return true
			}
		}
	}
	return false
}

func MatchAny(patterns []string, target string) bool {
	for _, pattern := range patterns {
		if MatchPath(ExpandEnv(pattern), target) {
			return true
		}
	}
	return false
}

func MatchRulePath(patterns []string, root, target string) bool {
	if len(patterns) == 0 {
		return false
	}
	rel, relErr := filepath.Rel(root, target)
	relSlash := ""
	if relErr == nil {
		relSlash = filepath.ToSlash(rel)
	}
	absSlash := filepath.ToSlash(target)
	for _, pattern := range patterns {
		expanded := ExpandEnv(pattern)
		if expanded == "" {
			continue
		}
		if relSlash != "" && MatchPath(expanded, relSlash) {
			return true
		}
		if MatchPath(expanded, absSlash) {
			return true
		}
	}
	return false
}
