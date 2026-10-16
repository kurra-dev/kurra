package controlcoverage_test

import (
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/controlcoverage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/apk"
	"github.com/kurra-dev/kurra/internal/registry/apt"
	"github.com/kurra-dev/kurra/internal/registry/cargo"
	"github.com/kurra-dev/kurra/internal/registry/composer"
	"github.com/kurra-dev/kurra/internal/registry/gomod"
	"github.com/kurra-dev/kurra/internal/registry/helmrepo"
	"github.com/kurra-dev/kurra/internal/registry/maven"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/registry/nuget"
	"github.com/kurra-dev/kurra/internal/registry/oci"
	"github.com/kurra-dev/kurra/internal/registry/pypi"
	"github.com/kurra-dev/kurra/internal/registry/rpm"
	"github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/registry/terraform"
)

// adapters are the adapters that serve each ecosystem. Helm has two: classic
// chart repositories and OCI charts.
func adapters() map[string][]registry.Adapter {
	return map[string][]registry.Adapter{
		registries.NPM:       {npm.NewForUpstream("", nil)},
		registries.PyPI:      {pypi.NewForUpstream("", nil)},
		registries.Maven:     {maven.NewForUpstream("", nil)},
		registries.NuGet:     {nuget.NewForUpstream("", nil)},
		registries.Go:        {gomod.NewForUpstream("", nil)},
		registries.Cargo:     {cargo.NewForUpstream("", nil)},
		registries.RubyGems:  {rubygems.NewForUpstream("", nil)},
		registries.Composer:  {composer.NewForUpstream("", nil)},
		registries.Terraform: {terraform.NewForUpstream("", nil)},
		registries.Apt:       {apt.NewForUpstream("", nil)},
		registries.RPM:       {rpm.NewForUpstream("", nil)},
		registries.Apk:       {apk.NewForUpstream("", nil)},
		registries.Docker:    {oci.New(registries.Docker, "")},
		registries.Helm:      {helmrepo.NewForUpstream("", nil), oci.New(registries.Helm, "")},
	}
}

func hasReleaseTimes(a registry.Adapter) bool {
	_, ok := a.(registry.ReleaseTimeAdapter)
	return ok
}

// scheme is what a content verifier compares a file with, "" for an adapter
// that is not one.
func scheme(a registry.Adapter) string {
	if v, ok := a.(registry.ContentVerifier); ok {
		return v.VerificationScheme()
	}
	return ""
}

// checksSignature is whether the registry signature policy governs a: the
// adapter reads signed metadata, or checks a file against a signature or a
// checksum database.
func checksSignature(a registry.Adapter) bool {
	if _, ok := a.(registry.SignatureAdapter); ok {
		return true
	}
	s := scheme(a)
	return s == registry.SchemeSignature || s == registry.SchemeChecksumDatabase
}

// checksAttestation is whether the build attestation policy governs a.
func checksAttestation(a registry.Adapter) bool {
	if _, ok := a.(registry.AttestationVerifier); ok {
		return true
	}
	return scheme(a) == registry.SchemeAttestation
}

// levelOf is Covered when every adapter of the ecosystem has the capability,
// NotCovered when none does, and Partial when some do.
func levelOf(as []registry.Adapter, has func(registry.Adapter) bool) controlcoverage.Level {
	n := 0
	for _, a := range as {
		if has(a) {
			n++
		}
	}
	switch n {
	case 0:
		return controlcoverage.NotCovered
	case len(as):
		return controlcoverage.Covered
	}
	return controlcoverage.Partial
}

// The adapters decide who a control covers, and the table must say so: a
// change to an adapter that is not followed by a change to the table fails
// here.
func TestAdapterCapabilitiesMatchTheTable(t *testing.T) {
	for _, tc := range []struct {
		control controlcoverage.Control
		has     func(registry.Adapter) bool
	}{
		{controlcoverage.MinimumAge, hasReleaseTimes},
		{controlcoverage.RegistrySignature, checksSignature},
		{controlcoverage.BuildAttestation, checksAttestation},
	} {
		for eco, as := range adapters() {
			want := levelOf(as, tc.has)
			if got := controlcoverage.For(eco, tc.control).Level; got != want {
				t.Errorf("%s %s: the table says %q, the adapters say %q", eco, tc.control, got, want)
			}
		}
	}
}

// holdsToDigest is whether the cache gateway reads a digest for a from the
// registry's metadata and holds the fetched bytes to it.
func holdsToDigest(a registry.Adapter) bool {
	switch a.(type) {
	case registry.DigestAdapter, registry.DigestLookupAdapter:
		return true
	}
	return false
}

// An adapter that publishes digests to the gateway means the table cannot say
// its ecosystem has no digest check, and an ecosystem the table says has none
// has no such adapter. The ecosystems whose handler sets the digest on the
// artifact itself cannot be read off an adapter; each has a mirror test that
// refuses a mismatch (TestCargoDownload_CksumMismatchIs502AndNotCached and its
// RubyGems, OCI and Helm counterparts), and a new one is added here only with
// such a test.
func TestDigestAdaptersMatchTheTable(t *testing.T) {
	setByHandler := []string{registries.Cargo, registries.RubyGems, registries.Docker, registries.Helm}
	for eco, as := range adapters() {
		held := levelOf(as, holdsToDigest) != controlcoverage.NotCovered
		listed := controlcoverage.Applies(eco, controlcoverage.DigestCheck)
		switch {
		case held && !listed:
			t.Errorf("%s: an adapter publishes digests to the gateway, but the table says no digest check covers it", eco)
		case listed && !held && !slices.Contains(setByHandler, eco):
			t.Errorf("%s: the table says a digest check covers it, but no adapter publishes digests and its handler is not known to set one", eco)
		}
	}
}

// Advisory blocking covers npm through its own advisories and every
// ecosystem the OSV index holds.
func TestAdvisoryCoverageIsNPMAndTheOSVIndex(t *testing.T) {
	want := slices.Clone(advisory.OSVIndexedEcosystems)
	want = append(want, registries.NPM)
	for _, eco := range registries.Ecosystems {
		if got := controlcoverage.Applies(eco, controlcoverage.Advisory); got != slices.Contains(want, eco) {
			t.Errorf("%s: advisory coverage is %v, but the OSV index and npm say %v", eco, got, !got)
		}
	}
}

func TestTableIsComplete(t *testing.T) {
	for _, eco := range registries.Ecosystems {
		if !controlcoverage.Known(eco) {
			t.Fatalf("%s is not known", eco)
		}
		for _, c := range controlcoverage.Controls {
			e := controlcoverage.For(eco, c)
			switch e.Level {
			case controlcoverage.Covered:
			case controlcoverage.Partial, controlcoverage.NotCovered:
				if e.Detail == "" {
					t.Errorf("%s %s is %s with no detail: say which part, or why not", eco, c, e.Level)
				}
			default:
				t.Errorf("%s %s has no coverage", eco, c)
			}
		}
	}
	if controlcoverage.Known("cobol") || controlcoverage.Applies("cobol", controlcoverage.Advisory) {
		t.Error("an ecosystem the table does not list must not be covered")
	}
	for _, c := range controlcoverage.Controls {
		if c.Name() == string(c) {
			t.Errorf("control %s has no display name", c)
		}
	}
}

func TestHostedTableIsComplete(t *testing.T) {
	for _, eco := range registries.Ecosystems {
		for _, c := range controlcoverage.HostedControls {
			e := controlcoverage.ForHosted(eco, c)
			switch e.Level {
			case controlcoverage.Covered, controlcoverage.Partial, controlcoverage.NotCovered:
			default:
				t.Errorf("%s %s has no hosted coverage", eco, c)
			}
			if e.Detail == "" {
				t.Errorf("%s %s: say what a hosted registry checks, or why not", eco, c)
			}
		}
	}
	for _, c := range controlcoverage.HostedControls {
		if !slices.Contains(controlcoverage.Controls, c) {
			t.Errorf("hosted control %s is not a control", c)
		}
	}
	doc := controlcoverage.Snapshot()
	if len(doc.Hosted) != len(registries.Ecosystems) || len(doc.Hosted[0].Controls) != len(controlcoverage.HostedControls) {
		t.Errorf("the snapshot has %d hosted rows of %d controls", len(doc.Hosted), len(doc.Hosted[0].Controls))
	}
}

func TestCoveredBy(t *testing.T) {
	got := controlcoverage.CoveredBy(controlcoverage.MinimumAge)
	want := []string{"npm", "pypi", "maven", "nuget", "go", "cargo", "rubygems", "composer", "terraform", "apt", "rpm", "apk", "helm"}
	if !slices.Equal(got, want) {
		t.Fatalf("minimum age covers %v, want %v", got, want)
	}
}
