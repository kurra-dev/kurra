package tenancy

import (
	"strings"
	"testing"
)

func TestDeriveSlug(t *testing.T) {
	for _, tc := range []struct{ in, prefix string }{
		{"Platform Team", "platform-team-"},
		{"  --Acme__Corp!!  ", "acme-corp-"},
		{"日本語", "org-"},
		{"", "org-"},
		{strings.Repeat("a", 100), strings.Repeat("a", 40) + "-"},
		{strings.Repeat("a", 39) + " b", strings.Repeat("a", 39) + "-"},
	} {
		got := DeriveSlug(tc.in)
		if !strings.HasPrefix(got, tc.prefix) || !ValidSlug(got) {
			t.Errorf("DeriveSlug(%q) = %q, want prefix %q and a valid slug", tc.in, got, tc.prefix)
		}
	}
	if DeriveSlug("x") == DeriveSlug("x") {
		t.Error("two derivations of the same name must differ")
	}
}

func TestValidSlug(t *testing.T) {
	for s, want := range map[string]bool{
		"a": true, "my-team": true, "a1-b2": true, "": false, "-a": false, "a-": false,
		"A": false, "a_b": false, "a b": false, strings.Repeat("a", 63): true, strings.Repeat("a", 64): false,
	} {
		if got := ValidSlug(s); got != want {
			t.Errorf("ValidSlug(%q) = %v, want %v", s, got, want)
		}
	}
}
