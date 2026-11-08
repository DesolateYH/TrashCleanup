package safety

import (
	"os"
	"path/filepath"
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
