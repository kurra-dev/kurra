package cargopackage_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func TestValidateName(t *testing.T) {
	valid := []string{"serde", "Serde", "left-pad", "left_pad", "a", "a1", "x-y_z9", strings.Repeat("a", 64)}
	for _, name := range valid {
		if err := cargopackage.ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", name, err)
		}
	}
	invalid := map[string]string{
		"":                      "empty",
		strings.Repeat("a", 65): "longer than 64",
		"1abc":                  "digit first",
		"-abc":                  "hyphen first",
		"_abc":                  "underscore first",
		"foo bar":               "space",
		"foo.bar":               "dot",
		"foo/bar":               "slash",
		"../etc":                "traversal",
		"café":                  "non-ASCII letter",
		"букв":                  "non-ASCII only",
		"std":                   "standard crate",
		"Core":                  "standard crate, any case",
		"proc_macro":            "standard crate with an underscore",
		"proc-macro":            "standard crate with a hyphen",
		"test":                  "standard crate",
		"fn":                    "keyword",
		"match":                 "keyword",
		"nul":                   "Windows device name",
		"CON":                   "Windows device name, any case",
		"com1":                  "Windows device name",
		"lpt9":                  "Windows device name",
	}
	for name, why := range invalid {
		if err := cargopackage.ValidateName(name); err == nil {
			t.Errorf("ValidateName(%q) accepted a name that is %s", name, why)
		}
	}
	// A reserved word inside a longer name is fine.
	for _, name := range []string{"std-ext", "fnord", "test2", "com10", "nuls"} {
		if err := cargopackage.ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", name, err)
		}
	}
}

func TestNameKey_FoldsCaseAndSeparators(t *testing.T) {
	for _, same := range [][]string{
		{"foo-bar", "foo_bar", "Foo_Bar", "FOO-BAR", "foo_Bar"},
		{"serde", "Serde", "SERDE"},
	} {
		want := cargopackage.NameKey(same[0])
		for _, s := range same[1:] {
			if got := cargopackage.NameKey(s); got != want {
				t.Errorf("NameKey(%q) = %q, want %q (same crate as %q)", s, got, want, same[0])
			}
		}
	}
	if cargopackage.NameKey("foo-bar") == cargopackage.NameKey("foobar") {
		t.Error("foo-bar and foobar must be different crates")
	}
}

func TestParseVersion(t *testing.T) {
	for _, v := range []string{"0.1.0", "1.0.0", "1.2.3-alpha.1", "1.0.0+build5", "10.20.30-rc.1+meta"} {
		if _, err := cargopackage.ParseVersion(v); err != nil {
			t.Errorf("ParseVersion(%q) = %v, want nil", v, err)
		}
	}
	for _, v := range []string{"", "1", "1.0", "v1.0.0", "01.0.0", "1.0.0.0", "latest", "1.0.0/../x", "../1.0.0", "1.0.0 "} {
		if _, err := cargopackage.ParseVersion(v); err == nil {
			t.Errorf("ParseVersion(%q) accepted an invalid version", v)
		}
	}
	a, _ := cargopackage.ParseVersion("1.0.0+a")
	b, _ := cargopackage.ParseVersion("1.0.0+b")
	c, _ := cargopackage.ParseVersion("1.0.0")
	if a != b || a != c {
		t.Errorf("build metadata must not change the key: %q %q %q", a, b, c)
	}
	pre, _ := cargopackage.ParseVersion("1.0.0-rc.1")
	if pre == c {
		t.Error("a prerelease is a different version")
	}
}

func TestBlobKey_UnderRegistryPrefix(t *testing.T) {
	key := cargopackage.BlobKey("reg-1", "abc123")
	if want := registries.StoragePrefix("reg-1") + "cargo/blobs/sha256/abc123"; key != want {
		t.Fatalf("BlobKey = %q, want %q", key, want)
	}
	if !strings.HasPrefix(key, registries.StoragePrefix("reg-1")) {
		t.Fatalf("%q is outside the registry's storage prefix", key)
	}
}

type purgeRecorder struct {
	cargopackage.Store
	tenant, registry string
}

func (p *purgeRecorder) DeleteRegistryRows(_ context.Context, tenantID, registryID string) (int, error) {
	p.tenant, p.registry = tenantID, registryID
	return 1, nil
}

func TestPurgeHook_DeletesTheRegistrysRows(t *testing.T) {
	rec := &purgeRecorder{}
	hook := cargopackage.NewPurgeHook(rec)
	if hook.Ecosystem() != string(ecosystem.Cargo) {
		t.Fatalf("hook ecosystem = %q, want cargo", hook.Ecosystem())
	}
	if err := hook.PurgeRegistry(context.Background(), registries.Registry{ID: "r1", TenantID: "t1", Ecosystem: ecosystem.Cargo}); err != nil {
		t.Fatal(err)
	}
	if rec.tenant != "t1" || rec.registry != "r1" {
		t.Fatalf("rows deleted for %q/%q, want t1/r1", rec.tenant, rec.registry)
	}
}
