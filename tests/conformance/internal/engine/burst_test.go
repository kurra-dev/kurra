package engine

import "testing"

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                   `'plain'`,
		"with space":              `'with space'`,
		"it's":                    `'it'\''s'`,
		`%{http_code} %header{x}`: `'%{http_code} %header{x}'`,
		"$(rm -rf /)":             `'$(rm -rf /)'`,
		"":                        `''`,
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
