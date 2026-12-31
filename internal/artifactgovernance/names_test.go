package artifactgovernance

import (
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/policy"
)

// Every ecosystem, with a package as an admin may type it and as the gate names
// it, on a mirror and in a hosted registry. An ecosystem whose names are
// case-sensitive, or have one spelling only, is stored as typed.
var gateNames = map[ecosystem.Ecosystem]struct{ typed, gate string }{
	ecosystem.NPM:       {"JSONStream", "JSONStream"},
	ecosystem.PyPI:      {"Flask_SQL..Alchemy", "flask-sql-alchemy"},
	ecosystem.Maven:     {"com.Example:My-Lib", "com.Example:My-Lib"},
	ecosystem.NuGet:     {"Newtonsoft.Json", "newtonsoft.json"},
	ecosystem.Go:        {"github.com/!azure/x", "github.com/Azure/x"},
	ecosystem.Cargo:     {"Inflector", "Inflector"},
	ecosystem.RubyGems:  {"RedCloth", "RedCloth"},
	ecosystem.Composer:  {"Monolog/Monolog", "monolog/monolog"},
	ecosystem.Terraform: {"HashiCorp/AWS", "hashicorp/aws"},
	ecosystem.Apt:       {"libssl3", "libssl3"},
	ecosystem.RPM:       {"ImageMagick", "ImageMagick"},
	ecosystem.Apk:       {"openssl", "openssl"},
	ecosystem.Docker:    {"alpine", "library/alpine"},
	ecosystem.Helm:      {"redis", "redis"},
	ecosystem.Homebrew:  {"openssl@3", "openssl@3"},
}

func TestCanonicalKey_IsTheNameTheGateUses(t *testing.T) {
	for _, d := range ecosystem.Descriptors() {
		names, ok := gateNames[d.ID]
		if !ok {
			t.Errorf("%s: no names here; add how the gate names its packages", d.ID)
			continue
		}
		for _, hosted := range []bool{false, true} {
			eco := StoredEcosystem(string(d.ID), hosted)
			if got, _ := CanonicalKey(eco, names.typed, ""); got != names.gate {
				t.Errorf("%s: %q is stored as %q, want %q", eco, names.typed, got, names.gate)
			}
			if got, _ := CanonicalKey(eco, names.gate, ""); got != names.gate {
				t.Errorf("%s: the gate's %q is not canonical: %q", eco, names.gate, got)
			}
			stored := buildOverride(setOverrideRequest{Ecosystem: eco, Name: names.typed, Decision: "block"}.canonical(), policy.Block, auth.Principal{})
			if _, found := ResolveOverride([]Override{stored}, string(d.ID), names.gate, "1.0.0"); !found {
				t.Errorf("%s: a block of %q does not match %q", eco, names.typed, names.gate)
			}
		}
	}
}

// NuGet requests carry the normalized version, whatever the package page shows.
func TestCanonicalKey_NuGetVersion(t *testing.T) {
	for typed, want := range map[string]string{
		"1.0": "1.0.0", "1.0.0-Beta1": "1.0.0-beta1", "1.2.3.0": "1.2.3", "1.2.3+Build": "1.2.3", "Not-A-Version": "not-a-version", "": "",
	} {
		if _, got := CanonicalKey("nuget", "x", typed); got != want {
			t.Errorf("version %q is stored as %q, want %q", typed, got, want)
		}
	}
}

// The same crate is served under any case or separator, so a block covers them
// all; an exception covers the name it was given.
func TestResolveOverride_CrateNameVariants(t *testing.T) {
	block := Override{Ecosystem: "cargo", Name: "Serde_Json", Decision: policy.Block}
	allow := Override{Ecosystem: "cargo", Name: "Serde_Json", Decision: policy.Allow}
	for _, name := range []string{"Serde_Json", "serde_json", "serde-json", "SERDE-JSON"} {
		if _, found := ResolveOverride([]Override{block}, "cargo", name, "1.0.0"); !found {
			t.Errorf("the block does not cover %q", name)
		}
		if _, found := ResolveOverride([]Override{allow}, "cargo", name, "1.0.0"); found != (name == "Serde_Json") {
			t.Errorf("exception for %q found = %v", name, found)
		}
	}
	if _, found := ResolveOverride([]Override{block}, "cargo", "serdejson", "1.0.0"); found {
		t.Error("the block covers another crate")
	}
}

func TestPlanRespelling(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Hour)
	row := func(id, tenant, eco, name, version string, d policy.Decision, age time.Duration, expires *time.Time) StoredOverride {
		return StoredOverride{ID: id, TenantID: tenant, Override: Override{Ecosystem: eco, Name: name, Version: version, Decision: d, SetAt: now.Add(-age), ExpiresAt: expires}}
	}
	changes := PlanRespelling([]StoredOverride{
		row("canonical", "t1", "pypi", "flask", "", policy.Block, 0, nil),
		row("renamed", "t1", "nuget", "Newtonsoft.Json", "13.0", policy.Block, 0, nil),
		row("hosted", "t1", "nuget-published", "Acme.Core", "", policy.Block, 0, nil),
		row("other tenant", "t2", "pypi", "Flask", "", policy.Block, 0, nil),
		// A block is kept over a newer exception that already has the name.
		row("old block", "t1", "composer", "Monolog/Monolog", "", policy.Block, time.Hour, nil),
		row("new allow", "t1", "composer", "monolog/monolog", "", policy.Allow, 0, nil),
		// Of two alike the newest, which is renamed.
		row("older", "t1", "pypi", "a_b", "", policy.Allow, time.Hour, nil),
		row("newer", "t1", "pypi", "A.B", "", policy.Allow, 0, nil),
		// An expired block does not take the place of an exception in force.
		row("expired", "t1", "pypi", "C_D", "", policy.Block, 0, &past),
		row("in force", "t1", "pypi", "c-d", "", policy.Allow, time.Hour, nil),
	})
	want := map[string]string{
		"renamed": "newtonsoft.json@13.0.0", "hosted": "acme.core@", "other tenant": "flask@",
		"old block": "monolog/monolog@", "new allow": "dropped",
		"older": "dropped", "newer": "a-b@", "expired": "dropped",
	}
	got := map[string]string{}
	for _, c := range changes {
		got[c.ID] = c.Name + "@" + c.Version
		if c.Dropped {
			got[c.ID] = "dropped"
		}
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %q, want %q", id, got[id], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
}

// A version's exception from one check leaves a block of the whole package in
// force; one from every check lifts it for that version.
func TestResolveOverride_NarrowExceptionUnderAPackageBlock(t *testing.T) {
	block := Override{Ecosystem: "npm", Name: "left-pad", Decision: policy.Block}
	for _, scope := range []string{policy.GateAdvisory, policy.GateMinAge, policy.GateLicense, policy.GateSignature, ScopeAll, ""} {
		exception := Override{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Decision: policy.Allow, Scope: scope, SetAt: time.Now()}
		got, _ := ResolveOverride([]Override{exception, block}, "npm", "left-pad", "1.3.0")
		want := policy.Block
		if scope == ScopeAll || scope == "" {
			want = policy.Allow
		}
		if got.Decision != want {
			t.Errorf("scope %q: %v, want %v", scope, got.Decision, want)
		}
	}
}
