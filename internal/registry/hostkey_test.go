package registry

import "testing"

// Case, HTTPS's default port, a trailing dot, punycode and the public aliases
// all come to one key; another port, a path-free label and an IPv6 literal
// keep theirs.
func TestHostKey(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"ghcr.io", "ghcr.io"},
		{"GHCR.io", "ghcr.io"},
		{"ghcr.io:443", "ghcr.io"},
		{"ghcr.io.", "ghcr.io"},
		{"Ghcr.IO.:443", "ghcr.io"},
		{"ghcr.io:8443", "ghcr.io:8443"},
		{"ghcr.io.:8443", "ghcr.io:8443"},
		{"bücher.example", "xn--bcher-kva.example"},
		{"BÜCHER.example:443", "xn--bcher-kva.example"},
		{"xn--bcher-kva.example", "xn--bcher-kva.example"},
		{"registry-1.docker.io", "docker.io"},
		{"index.docker.io", "docker.io"},
		{"Registry-1.Docker.IO:443", "docker.io"},
		{"docker.io", "docker.io"},
		{"registry.yarnpkg.com", "registry.npmjs.org"},
		{"registry.npmjs.org.", "registry.npmjs.org"},
		{"[::1]:443", "[::1]"},
		{"[::1]:5000", "[::1]:5000"},
		{"npm", "npm"},
		{"api.nuget.org search", "api.nuget.org search"},
	} {
		if got := HostKey(tc.in); got != tc.want {
			t.Errorf("HostKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if !IsAliasedHost("docker.io") || IsAliasedHost("ghcr.io") {
		t.Error("IsAliasedHost answers outside the alias table")
	}
}

// An already canonical key costs no allocation.
func TestHostKey_CanonicalAllocatesNothing(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { _ = HostKey("ghcr.io:8443") }); n != 0 {
		t.Fatalf("allocations = %v, want 0", n)
	}
}
