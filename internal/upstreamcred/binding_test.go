package upstreamcred

import (
	"strings"
	"testing"
)

func TestCanonicalUpstream(t *testing.T) {
	for _, tc := range [][2]string{
		{"https://registry.example.com", "https://registry.example.com"},
		{"https://registry.example.com/", "https://registry.example.com"},
		{"https://registry.example.com:443/repo/", "https://registry.example.com/repo"},
		{"http://registry.example.com:80", "http://registry.example.com"},
		{"https://registry.example.com:8443/a/b", "https://registry.example.com:8443/a/b"},
		{"HTTPS://Registry.Example.COM/Repo", "https://registry.example.com/Repo"},
		{"https://registry.example.com./repo", "https://registry.example.com/repo"},
		{"https://registry.example.com../repo", "https://registry.example.com/repo"},
		{"https://[::1]:8080/x", "https://[::1]:8080/x"},
		{"https://[2001:DB8::1]/x", "https://[2001:db8::1]/x"},
		{"https://h.example.com/artifactory/api/npm/a", "https://h.example.com/artifactory/api/npm/a"},
		{"https://h.example.com/a-b_c.d~e+f@g:h!i$j", "https://h.example.com/a-b_c.d~e+f@g:h!i$j"},
	} {
		got, err := CanonicalUpstream(tc[0])
		if err != nil || got != tc[1] {
			t.Errorf("CanonicalUpstream(%q) = %q, %v; want %q", tc[0], got, err, tc[1])
		}
	}
	for _, in := range []string{
		"", "registry.example.com", "ftp://registry.example.com", "file:///etc/passwd",
		"https://u@registry.example.com", "https://u:p@registry.example.com",
		"https://registry.example.com?x=1", "https://registry.example.com/?", "https://registry.example.com/a#b",
		"https://registry.example.com//a", "https://registry.example.com/a//b", "https://registry.example.com/a//",
		"https://registry.example.com/a/../b", "https://registry.example.com/./a", "https://registry.example.com/a/..",
		"https://registry.example.com/%2e%2e/a", "https://registry.example.com/a%2fb", "https://registry.example.com/%7Efoo",
		"https://registry.example.com/repo-a/..;/repo-b", "https://registry.example.com/repo;x=y",
		"https://registry.example.com/a\\b", "https://registry.example.com/a b", "https://registry.example.com/a\x00",
		"https://münchen.de", "https://registry.example.com/é", "https://[fe80::1%25eth0]/",
		"https://", "https:///a",
	} {
		if got, err := CanonicalUpstream(in); err == nil {
			t.Errorf("CanonicalUpstream(%q) = %q, want an error", in, got)
		}
	}
	// A stray port spelling fails closed rather than matching the default.
	if got, _ := CanonicalUpstream("https://registry.example.com:0443"); got == "https://registry.example.com" {
		t.Errorf("leading-zero port canonicalised to the default port: %q", got)
	}
}

func TestBoundTo(t *testing.T) {
	prefix := "https://Registry.Example.com:443/artifactory/api/npm/repo-a/"
	const base = "/artifactory/api/npm/"
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://registry.example.com" + base + "repo-a", true},
		{"https://registry.example.com" + base + "repo-a/", true},
		{"https://REGISTRY.example.com." + base + "repo-a/x", true},
		{"https://registry.example.com:443" + base + "repo-a/x", true},
		{"https://registry.example.com" + base + "repo-a-evil", false},
		{"https://registry.example.com" + base + "repo-b", false},
		{"https://registry.example.com" + base + "repo-a/../repo-b", false},
		{"https://registry.example.com" + base + "repo-a/..;/repo-b", false},
		{"https://registry.example.com" + base + "repo-a/%2e%2e/repo-b", false},
		{"https://registry.example.com" + base + "repo-a/%7Efoo", false},
		{"https://registry.example.com" + base + "repo-a?x=1", false},
		{"https://registry.example.com" + base + "repo-a#f", false},
		{"https://registry.example.com/Artifactory/api/npm/repo-a", false},
		{"https://registry.example.com/artifactory", false},
		{"http://registry.example.com" + base + "repo-a", false},
		{"https://registry.example.com:8443" + base + "repo-a", false},
		{"https://user@registry.example.com" + base + "repo-a", false},
		{"https://registry.example.com.evil.com" + base + "repo-a", false},
		{"https://sub.registry.example.com" + base + "repo-a", false},
		{"https://registry.example.com@evil.com" + base + "repo-a", false},
	} {
		if got := BoundTo([]string{prefix}, tc.url); got != tc.want {
			t.Errorf("BoundTo(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}

	if !BoundTo([]string{"https://host.example.com"}, "https://host.example.com/any/path/at/all") {
		t.Error("a host-only entry should cover every path")
	}
	if BoundTo(nil, "https://host.example.com") || BoundTo([]string{}, "https://host.example.com") {
		t.Error("an empty list should match nothing")
	}
	// A backfilled raw entry still matches; an entry that cannot be read never does.
	if !BoundTo([]string{"https://H.example.com:443/repo/"}, "https://h.example.com/repo/x") {
		t.Error("a raw backfilled entry should match")
	}
	if BoundTo([]string{"https://h.example.com/repo?x=1"}, "https://h.example.com/repo") {
		t.Error("an invalid entry matched")
	}
	if BoundTo([]string{"https://h.example.com"}, "") {
		t.Error("an empty url matched")
	}
}

func TestNormalizeAllowed(t *testing.T) {
	got, err := NormalizeAllowed([]string{"https://b.example.com/", "HTTPS://a.example.com:443", " https://b.example.com "})
	if err != nil || strings.Join(got, " ") != "https://a.example.com https://b.example.com" {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, in := range [][]string{nil, {}, {"nope"}, {"https://a.example.com", "https://a.example.com/?q"}} {
		if _, err := NormalizeAllowed(in); err == nil {
			t.Errorf("NormalizeAllowed(%v): want an error", in)
		}
	}
	many := make([]string, MaxAllowedUpstreams+1)
	for i := range many {
		many[i] = "https://h" + string(rune('a'+i)) + ".example.com"
	}
	if _, err := NormalizeAllowed(many); err == nil {
		t.Error("more than the maximum was accepted")
	}
	if _, err := NormalizeAllowed(many[:MaxAllowedUpstreams]); err != nil {
		t.Errorf("exactly the maximum was refused: %v", err)
	}
}

func TestSameAllowedAndWidens(t *testing.T) {
	if !SameAllowed([]string{"https://a.example.com/", "https://b.example.com:443"}, []string{"https://b.example.com", "https://A.example.com"}) {
		t.Error("equal sets in different spellings should be the same")
	}
	if SameAllowed([]string{"https://a.example.com"}, []string{"https://a.example.com/x"}) {
		t.Error("a narrower entry is not the same")
	}
	old := []string{"https://a.example.com/repo", "https://b.example.com"}
	for _, tc := range []struct {
		name   string
		next   []string
		widens bool
	}{
		{"narrower path", []string{"https://a.example.com/repo/team"}, false},
		{"drop one", []string{"https://b.example.com"}, false},
		{"same", []string{"https://b.example.com", "https://a.example.com/repo"}, false},
		{"wider path", []string{"https://a.example.com"}, true},
		{"sibling path", []string{"https://a.example.com/other"}, true},
		{"new host", []string{"https://c.example.com"}, true},
		{"added to the old", []string{"https://a.example.com/repo", "https://b.example.com", "https://c.example.com"}, true},
		{"scheme downgrade", []string{"http://b.example.com"}, true},
		{"other port", []string{"https://b.example.com:8443"}, true},
		{"narrower and a new", []string{"https://a.example.com/repo/x", "https://c.example.com"}, true},
	} {
		if got := Widens(old, tc.next); got != tc.widens {
			t.Errorf("Widens(%s) = %v, want %v", tc.name, got, tc.widens)
		}
	}
}
