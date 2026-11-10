//go:build windows

package maintenance

import "testing"

func TestPathIsWithin(t *testing.T) {
	cases := []struct {
		child, parent string
		want          bool
	}{
		{`C:\a\b\c`, `C:\a\b`, true},
		{`C:\a\b`, `C:\a\b`, true},
		{`c:\a\b\c`, `C:\A\B`, true},  // case-insensitive
		{`C:\a\b\c`, `C:\a\b\`, true}, // trailing separator on parent
		{`C:\a\bc`, `C:\a\b`, false},  // not a component boundary
		{`C:\a\b2`, `C:\a\b`, false},  // sibling with shared prefix
		{`C:\a`, `C:\a\b`, false},     // child shorter than parent
		{`C:\a\b\c`, `C:\x`, false},   // different tree
	}
	for _, c := range cases {
		if got := pathIsWithin(c.child, c.parent); got != c.want {
			t.Errorf("pathIsWithin(%q, %q) = %v, want %v", c.child, c.parent, got, c.want)
		}
	}
}
