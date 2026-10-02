package composerpackage

import (
	"strings"
	"testing"
)

func TestParseVersion(t *testing.T) {
	cases := []struct {
		in, key string
		dev     bool
		ok      bool
	}{
		{"1.0.0", "1.0.0.0", false, true},
		{"v2.3", "2.3.0.0", false, true},
		{"1.2.3.4", "1.2.3.4", false, true},
		{"1.0.0-beta2", "1.0.0.0-beta2", false, true},
		{"1.0.0-b2", "1.0.0.0-beta2", false, true},
		{"1.0.0-RC1", "1.0.0.0-RC1", false, true},
		{"1.0.0-stable", "1.0.0.0", false, true},
		{"1.0.0-p1", "1.0.0.0-patch1", false, true},
		{"1.0.0+build.5", "1.0.0.0", false, true},
		{"dev-main", "dev-main", true, true},
		{"dev-feature/x", "dev-feature/x", true, true},
		{"2.x-dev", "2.9999999.9999999.9999999-dev", true, true},
		{"1.0.0-dev", "1.0.0.0-dev", true, true},
		{"master", "", false, false},
		{"not a version", "", false, false},
		{"1.0.0/../x", "", false, false},
		{"1.0.0/", "", false, false},
		{"a//b", "", false, false},
		{"1.0.0?x=1", "", false, false},
		{"", "", false, false},
	}
	for _, tc := range cases {
		key, dev, err := ParseVersion(tc.in)
		if (err == nil) != tc.ok || key != tc.key || dev != tc.dev {
			t.Errorf("ParseVersion(%q) = (%q, %v, %v), want (%q, %v, ok=%v)", tc.in, key, dev, err, tc.key, tc.dev, tc.ok)
		}
	}
}

func TestParseName(t *testing.T) {
	good := []string{"acme/widgets", "a/b", "acme-corp/my.pkg", "acme/my_pkg", "acme/a--b", "acme/x1"}
	for _, n := range good {
		if _, _, err := ParseName(n); err != nil {
			t.Errorf("ParseName(%q): %v", n, err)
		}
	}
	bad := []string{"", "acme", "Acme/widgets", "acme/Widgets", "acme/", "/widgets", "acme/wid gets", "acme/a/b", "-acme/x", "acme/-x", "acme/x-", "acme/x___y", "acme/x---y"}
	for _, n := range bad {
		if _, _, err := ParseName(n); err == nil {
			t.Errorf("ParseName(%q) accepted", n)
		}
	}
	if v, p, err := ParseName("acme/widgets"); err != nil || v != "acme" || p != "widgets" {
		t.Fatalf("ParseName split = %q %q %v", v, p, err)
	}
	if _, _, err := ParseName("a/" + strings.Repeat("x", MaxNameLen)); err == nil {
		t.Error("an over-long name was accepted")
	}
}

func TestBlobKeyIsUnderTheRegistryPrefix(t *testing.T) {
	got := BlobKey("reg-1", "abc")
	if want := "reg-1/composer/blobs/sha256/abc"; got != want {
		t.Fatalf("BlobKey = %q, want %q", got, want)
	}
}
