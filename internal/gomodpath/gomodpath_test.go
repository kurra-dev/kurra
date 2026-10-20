package gomodpath

import (
	"testing"

	"golang.org/x/mod/module"
)

func TestRoundTrip(t *testing.T) {
	for _, tc := range []struct{ canonical, escaped string }{
		{"github.com/Azure/x", "github.com/!azure/x"},
		{"github.com/BurntSushi/toml", "github.com/!burnt!sushi/toml"},
		{"golang.org/x/mod", "golang.org/x/mod"},
		{"v1.0.0-RC1", "v1.0.0-!r!c1"},
		{"v1.2.3+incompatible", "v1.2.3+incompatible"},
		{"v0.0.0-20200101000000-abcdef123456", "v0.0.0-20200101000000-abcdef123456"},
		{"v1#x%2Fy", "v1#x%2!fy"},
		{"", ""},
	} {
		if got := Escape(tc.canonical); got != tc.escaped {
			t.Errorf("Escape(%q) = %q, want %q", tc.canonical, got, tc.escaped)
		}
		if got, ok := Unescape(tc.escaped); !ok || got != tc.canonical {
			t.Errorf("Unescape(%q) = %q, %v, want %q", tc.escaped, got, ok, tc.canonical)
		}
		if got := Canonical(tc.escaped); got != tc.canonical {
			t.Errorf("Canonical(%q) = %q, want %q", tc.escaped, got, tc.canonical)
		}
		if got := Canonical(tc.canonical); got != tc.canonical {
			t.Errorf("Canonical(%q) = %q, want it unchanged", tc.canonical, got)
		}
		if got := Escape(tc.escaped); got != tc.escaped {
			t.Errorf("Escape(%q) = %q, want it unchanged", tc.escaped, got)
		}
	}
}

func TestCaseStaysDistinct(t *testing.T) {
	if Canonical("github.com/!azure/x") == Canonical("github.com/azure/x") {
		t.Error("Azure and azure must be different modules")
	}
	if Escape("github.com/Azure/x") == Escape("github.com/azure/x") {
		t.Error("Azure and azure must have different escaped keys")
	}
}

func TestMalformedIsUnchanged(t *testing.T) {
	for _, s := range []string{"foo!", "!A", "!", "!!a", "a!b/!", "Foo!a", "!a!A", "café!a", "!1"} {
		if got := Canonical(s); got != s {
			t.Errorf("Canonical(%q) = %q, want it unchanged", s, got)
		}
		if _, ok := Unescape(s); ok {
			t.Errorf("Unescape(%q) ok, want malformed", s)
		}
	}
	for _, s := range []string{"A", "café"} {
		if _, ok := Unescape(s); ok {
			t.Errorf("Unescape(%q) ok, want malformed (uppercase or non-ASCII)", s)
		}
	}
}

func TestAgreesWithModule(t *testing.T) {
	for _, v := range []string{"v1.0.0", "v1.0.0-RC1", "v1.0.0-!r!c1", "v0.0.0-20200101000000-ABCDEF", "master", "Master", "v1#x%2fy"} {
		want, err := module.EscapeVersion(v)
		if err != nil {
			// "!" in the unescaped spelling is invalid; Escape leaves it alone.
			continue
		}
		if got := Escape(v); got != want {
			t.Errorf("Escape(%q) = %q, module.EscapeVersion = %q", v, got, want)
		}
		if got, ok := Unescape(want); !ok || got != v {
			t.Errorf("Unescape(%q) = %q, %v, want %q", want, got, ok, v)
		}
		wantU, err := module.UnescapeVersion(want)
		if err != nil || wantU != v {
			t.Errorf("module.UnescapeVersion(%q) = %q, %v", want, wantU, err)
		}
	}
}

func TestIdempotent(t *testing.T) {
	for _, s := range []string{"github.com/!azure/x", "github.com/Azure/x", "v1.0.0-!r!c1", "foo!", "", "!a!A"} {
		c := Canonical(s)
		if Canonical(c) != c {
			t.Errorf("Canonical not idempotent on %q: %q then %q", s, c, Canonical(c))
		}
		e := Escape(s)
		if Escape(e) != e {
			t.Errorf("Escape not idempotent on %q", s)
		}
	}
}
