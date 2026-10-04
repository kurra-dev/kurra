package aptpackage

import (
	"errors"
	"testing"
)

func TestPoolPath(t *testing.T) {
	tests := []struct{ name, version, arch, want string }{
		{"hello", "1.0-1", "amd64", "pool/h/hello/hello_1.0-1_amd64.deb"},
		{"libfoo1", "2.3", "arm64", "pool/libf/libfoo1/libfoo1_2.3_arm64.deb"},
		{"lib", "1", "all", "pool/l/lib/lib_1_all.deb"},
		{"g++", "4:12.2.0-3", "amd64", "pool/g/g++/g++_4:12.2.0-3_amd64.deb"},
	}
	for _, tt := range tests {
		if got := PoolPath(tt.name, tt.version, tt.arch); got != tt.want {
			t.Errorf("PoolPath(%q, %q, %q) = %q, want %q", tt.name, tt.version, tt.arch, got, tt.want)
		}
	}
}

func TestVersionKey_IgnoresSpellingDifferences(t *testing.T) {
	a, err := VersionKey("1.0-1", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	b, err := VersionKey("0:1.00-01", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Errorf("keys differ: %q and %q", a, b)
	}
	c, _ := VersionKey("1.0-1", "arm64")
	if a == c {
		t.Error("architectures share a key")
	}
	if _, err := VersionKey("not a version", "amd64"); err == nil {
		t.Error("an invalid version has a key")
	}
}

func TestNewerListedError(t *testing.T) {
	err := error(&NewerListedError{Suite: "stable", Version: "2.0"})
	if !errors.Is(err, ErrNewerListed) {
		t.Fatal("not ErrNewerListed")
	}
	var typed *NewerListedError
	if !errors.As(err, &typed) || typed.Version != "2.0" {
		t.Fatalf("As = %v", typed)
	}
}

func TestKeys_LiveUnderTheRegistryPrefix(t *testing.T) {
	if got := PoolKey("reg", "abc"); got != "reg/apt/pool/sha256/abc" {
		t.Errorf("PoolKey = %q", got)
	}
	if got := IndexKey("reg", "abc"); got != "reg/apt/index/sha256/abc" {
		t.Errorf("IndexKey = %q", got)
	}
}
