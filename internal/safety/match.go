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

// stripWindowsPrefix removes the extended-length/device prefix Windows APIs
// return from GetFinalPathNameByHandleW. Input is trusted (drive or UNC paths
// produced by the OS), so unsupported namespaces are not expected here.
func stripWindowsPrefix(value string) string {
	if len(value) >= 8 && strings.EqualFold(value[:8], `\\?\UNC\`) {
		return `\\` + value[8:]
	}
	if len(value) >= 4 && (value[:4] == `\\?\` || value[:4] == `\\.\`) {
		return value[4:]
	}
	return value
}

// trimNamespacePrefixes removes supported Windows namespace prefixes
// (`\\?\C:\...`, `\\.\C:\...`, `\\?\UNC\server\share...`) in a loop and
// rejects unsupported device/volume namespaces instead of silently turning
// them into relative paths.
func trimNamespacePrefixes(value string) (string, error) {
	for {
		if len(value) < 4 {
			return value, nil
		}
		prefix := value[:4]
		if prefix != `\\?\` && prefix != `\\.\` {
			return value, nil
		}
		rest := value[4:]
		if prefix == `\\?\` && len(rest) > 4 && strings.EqualFold(rest[:4], `UNC\`) {
			return `\\` + rest[4:], nil
		}
		if len(rest) >= 3 && isASCIIAlpha(rest[0]) && rest[1] == ':' && rest[2] == '\\' {
			value = rest
			continue
		}
		return "", fmt.Errorf("不支持的路径命名空间: %q", value)
	}
}

func isASCIIAlpha(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}

func normalizePath(value string) (string, error) {
	expanded := ExpandEnv(value)
	trimmed := strings.TrimSpace(expanded)
	if trimmed == "" {
		return "", fmt.Errorf("路径为空")
	}
	if runtime.GOOS == "windows" {
		// Windows accepts forward slashes; normalizing first makes
		// `//?/...` and `//./...` behave like `\\?\...` and `\\.\...`.
		expanded = strings.ReplaceAll(expanded, "/", `\`)
		// Inspect the untrimmed form: a trailing space is itself a Win32 alias
		// and must be rejected instead of being silently resolved by trimming.
		if err := rejectWin32AliasComponents(expanded); err != nil {
			return "", err
		}
		trimmed = strings.ReplaceAll(trimmed, "/", `\`)
	}
	cleaned, err := trimNamespacePrefixes(trimmed)
	if err != nil {
		return "", err
	}
	// Check before filepath.Abs: on Windows Abs calls GetFullPathName, which
	// can silently rewrite an alias component (`real.` -> `real`) before the
	// post-clean check below sees it.
	if err := rejectWin32AliasComponents(cleaned); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(cleaned)
	if err != nil {
		return "", err
	}
	// filepath.Abs may re-materialize a `\\?\` prefix; strip/validate again.
	abs, err = trimNamespacePrefixes(abs)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if err := rejectWin32AliasComponents(abs); err != nil {
		return "", err
	}
	if !filepath.IsAbs(abs) || filepath.VolumeName(abs) == "" {
		return "", fmt.Errorf("路径 %q 不是带卷的绝对路径", value)
	}
	return abs, nil
}

// rejectWin32AliasComponents rejects path components whose name ends with a
// dot or a space. Win32 silently trims those suffixes when resolving names, so
// `C:\Windows.\System32` reaches `C:\Windows\System32` while evading lexical
// protection checks. Legitimate paths cannot normally carry such names, so
// failing closed here closes the verified alias bypass without a handle query
// per path.
func rejectWin32AliasComponents(value string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	for _, segment := range strings.Split(value, string(filepath.Separator)) {
		if segment == "" || segment == "." || segment == ".." {
			continue
		}
		if strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " ") {
			return fmt.Errorf("路径包含 Win32 别名组件（以点或空格结尾）: %q", value)
		}
	}
	return nil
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

// NormalizePattern normalizes an exclusion/include glob pattern so that
// patterns written with a trailing separator or environment variable behave
// like the paths they describe: `%VAR%` is expanded, surrounding whitespace is
// trimmed, filepath.Clean removes trailing separators (and `.`/`..`
// components), separators become slashes, and Windows matching is lowercased.
// Glob tokens (`*`, `?`, brackets) are preserved. Empty input yields "".
func NormalizePattern(pattern string) string {
	pattern = strings.TrimSpace(ExpandEnv(pattern))
	if pattern == "" {
		return ""
	}
	pattern = filepath.ToSlash(filepath.Clean(pattern))
	if runtime.GOOS == "windows" {
		pattern = strings.ToLower(pattern)
	}
	return pattern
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
				// `**/` only has zero-directory semantics at a segment
				// boundary; inside a segment (e.g. `x**/y`) it stays `.*`.
				if i+2 < len(runes) && runes[i+2] == '/' && (i == 0 || runes[i-1] == '/') {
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
	pat := NormalizePattern(pattern)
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
		if MatchPath(pattern, target) {
			return true
		}
	}
	return false
}

// IsExcluded reports whether target or any of its ancestors matches one of
// the exclusion patterns. Matching ancestors means excluding a directory also
// protects every path beneath it, and a pattern written with a trailing
// separator still protects that directory.
func IsExcluded(patterns []string, target string) bool {
	if len(patterns) == 0 {
		return false
	}
	cleaned := filepath.Clean(target)
	if cleaned == "" || cleaned == "." {
		return false
	}
	for {
		if MatchAny(patterns, cleaned) {
			return true
		}
		parent := filepath.Dir(cleaned)
		if parent == cleaned {
			return false
		}
		cleaned = parent
	}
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
		expanded := NormalizePattern(pattern)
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
