package safety

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExpandEnvSupportsWindowsPercentSyntax(t *testing.T) {
	t.Setenv("TRASH_TEST_DIR", `C:\Cache`)
	if got := ExpandEnv(`%TRASH_TEST_DIR%\Temp`); got != `C:\Cache\Temp` {
		t.Fatalf("ExpandEnv() = %q", got)
	}
	if got := ExpandEnv(`%TRASH_TEST_MISSING%\Temp`); got != `%TRASH_TEST_MISSING%\Temp` {
		t.Fatalf("missing variable should be preserved, got %q", got)
	}
}

func TestExpandPathExpandsEnvironment(t *testing.T) {
	t.Setenv("TRASH_TEST_DIR", `C:\Cache`)
	got, err := ExpandPath(`%TRASH_TEST_DIR%\Temp`)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Clean(`C:\Cache\Temp`)
	if got != want {
		t.Fatalf("ExpandPath() = %q, want %q", got, want)
	}
}

func TestExpandWildcardPath(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Profile A", "Profile B"} {
		if err := os.MkdirAll(filepath.Join(root, name, "Cache"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := ExpandWildcardPath(filepath.Join(root, "*", "Cache"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("got %d paths, want 2: %v", len(paths), paths)
	}
}

func TestMatchPath(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		target  string
		want    bool
	}{
		{"double star file", `**/*.tmp`, `C:/a/b.tmp`, true},
		{"double star root file", `**/*.tmp`, `b.tmp`, true},
		{"single star no separators", `*.tmp`, `a/b.tmp`, false},
		{"exclusion subtree", `**/keep/**`, `C:/x/keep/a.txt`, true},
		{"similar name not matched", `**/keep/**`, `C:/x/keeper/a.txt`, false},
		{"case insensitive windows", `c:/temp/*.tmp`, `C:\Temp\A.TMP`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchPath(tt.pattern, tt.target); got != tt.want {
				t.Fatalf("MatchPath(%q, %q) = %v, want %v", tt.pattern, tt.target, got, tt.want)
			}
		})
	}
}

func TestMatchPathUnicode(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		target  string
		want    bool
	}{
		{"chinese exact", `C:/缓存/文件.tmp`, `C:/缓存/文件.tmp`, true},
		{"chinese wildcard", `C:/缓存/*.tmp`, `C:/缓存/文件.tmp`, true},
		{"chinese double star", `**/缓存/**`, `C:/x/缓存/a.txt`, true},
		{"chinese similar name", `**/缓存/**`, `C:/x/缓存夹/a.txt`, false},
		{"emoji exact", `C:/缓存/😀.tmp`, `C:/缓存/😀.tmp`, true},
		{"emoji wildcard", `C:/缓存/*.tmp`, `C:/缓存/😀.tmp`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchPath(tt.pattern, tt.target); got != tt.want {
				t.Fatalf("MatchPath(%q, %q) = %v, want %v", tt.pattern, tt.target, got, tt.want)
			}
		})
	}
}

func TestMatchPathDoubleStarMatchesZeroDirectories(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		target  string
		want    bool
	}{
		{"zero directories", `C:/x/**/cache/**`, `C:/x/cache/a`, true},
		{"one directory", `C:/x/**/cache/**`, `C:/x/y/cache/a`, true},
		{"many directories", `C:/x/**/cache/**`, `C:/x/y/z/cache/a`, true},
		{"wrong branch", `C:/x/**/cache/**`, `C:/x/y/other/a`, false},
		{"subtree directory itself", `C:/x/**`, `C:/x`, true},
		{"subtree child", `C:/x/**`, `C:/x/a`, true},
		{"keep directory itself", `**/keep/**`, `C:/x/keep`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchPath(tt.pattern, tt.target); got != tt.want {
				t.Fatalf("MatchPath(%q, %q) = %v, want %v", tt.pattern, tt.target, got, tt.want)
			}
		})
	}
}

func TestNormalizePathNamespaceForms(t *testing.T) {
	want := `C:\Windows\System32`
	for _, input := range []string{
		`//?/C:/Windows/System32`,
		`//./C:/Windows/System32`,
		`\\?\C:\Windows\System32`,
		`\\.\C:\Windows\System32`,
	} {
		got, err := normalizePath(input)
		if err != nil {
			t.Fatalf("normalizePath(%q) error: %v", input, err)
		}
		if got != want {
			t.Fatalf("normalizePath(%q) = %q, want %q", input, got, want)
		}
		if strings.Contains(got, `\\?\`) || strings.Contains(got, `\\.\`) {
			t.Fatalf("namespace prefix survived normalization: %q", got)
		}
	}

	unc, err := normalizePath(`//?/UNC/server/share/dir`)
	if err != nil {
		t.Fatal(err)
	}
	if unc != `\\server\share\dir` {
		t.Fatalf("UNC normalization = %q", unc)
	}

	for _, input := range []string{
		`\\?\Volume{12345678-1234-1234-1234-123456789012}\Windows`,
		`\\.\PhysicalDrive0`,
		`\\?\GLOBALROOT\Device\HarddiskVolume1\Windows`,
	} {
		if got, err := normalizePath(input); err == nil {
			t.Fatalf("normalizePath(%q) = %q, want error", input, got)
		}
	}
}

func TestMatchPathDoubleStarSegmentBoundary(t *testing.T) {
	tests := []struct {
		pattern string
		target  string
		want    bool
	}{
		{`x**/y`, `xy`, false},
		{`x**/y`, `x/y`, true},
		{`x**/y`, `xabc/y`, true},
		{`**/y`, `y`, true},
		{`**/y`, `a/y`, true},
	}
	for _, tt := range tests {
		t.Run(tt.pattern+"_"+tt.target, func(t *testing.T) {
			if got := MatchPath(tt.pattern, tt.target); got != tt.want {
				t.Fatalf("MatchPath(%q, %q) = %v, want %v", tt.pattern, tt.target, got, tt.want)
			}
		})
	}
}

func TestMatchRulePathUsesRelativeAndAbsolute(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "logs", "a.log")
	if !MatchRulePath([]string{"logs/*.log"}, root, target) {
		t.Fatal("relative pattern should match")
	}
	if !MatchRulePath([]string{filepath.Join(root, "**", "*.log")}, root, target) {
		t.Fatal("absolute pattern should match")
	}
}
