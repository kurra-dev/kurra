package controlcoverage_test

import (
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/controlcoverage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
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
func adapters() map[ecosystem.Ecosystem][]registry.Adapter {
	return map[ecosystem.Ecosystem][]registry.Adapter{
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
		registries.Docker:    {oci.New(string(registries.Docker), "")},
		registries.Helm:      {helmrepo.NewForUpstream("", nil), oci.New(string(registries.Helm), "")},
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

// formsNotYetChecked are the controls an adapter does check, for one form of
// what the ecosystem offers, while other forms are not checked yet, so the table
// says covered in part where the adapters, which cannot tell forms apart, say
// covered. Each entry goes when its issue is done.
var formsNotYetChecked = map[string]string{}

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
			got := controlcoverage.For(string(eco), tc.control).Level
			if _, partial := formsNotYetChecked[string(eco)+"/"+string(tc.control)]; partial && want == controlcoverage.Covered && got == controlcoverage.Partial {
				continue
			}
			if got != want {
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
// such a test. Go is held to the checksum database's hash rather than a digest
// its upstream publishes, and refuses a mismatch in its own way
// (TestMirror_RefusesAModuleTheChecksumDatabaseNamesAnotherHashFor).
func TestDigestAdaptersMatchTheTable(t *testing.T) {
	setByHandler := []ecosystem.Ecosystem{registries.Cargo, registries.RubyGems, registries.Docker, registries.Helm, registries.Go}
	for eco, as := range adapters() {
		held := levelOf(as, holdsToDigest) != controlcoverage.NotCovered
		listed := controlcoverage.Applies(string(eco), controlcoverage.DigestCheck)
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
	want = append(want, string(registries.NPM))
	for _, eco := range ecosystem.Names() {
		if got := controlcoverage.Applies(eco, controlcoverage.Advisory); got != slices.Contains(want, eco) {
			t.Errorf("%s: advisory coverage is %v, but the OSV index and npm say %v", eco, got, !got)
		}
	}
}

func TestTableIsComplete(t *testing.T) {
	for _, eco := range ecosystem.Names() {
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
			requireCause(t, eco+" "+string(c), e)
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
	for _, eco := range ecosystem.Names() {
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
			requireCause(t, "hosted "+eco+" "+string(c), e)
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

// requireCause holds an entry to the rule on causes: a control that does not run
// says whose limit that is, a covered one has no limit to name, and a partial
// one may name the cause of the part that is not covered.
func requireCause(t *testing.T, what string, e controlcoverage.Entry) {
	t.Helper()
	switch e.Cause {
	case controlcoverage.EcosystemLacks, controlcoverage.KurraLacks:
		if e.Level == controlcoverage.Covered {
			t.Errorf("%s is covered but names a cause (%s): a covered entry has no limit; say what is unchecked in its detail", what, e.Cause)
		}
	case "":
		if e.Level == controlcoverage.NotCovered {
			t.Errorf("%s is not covered and does not say whether the ecosystem lacks the mechanism or kurra does not use it", what)
		}
	default:
		t.Errorf("%s has the unknown cause %q", what, e.Cause)
	}
}

// Needs describe what a control that runs depends on, so an entry that does not
// run has none, and each is one the legend explains.
func TestNeedsAreOnlyOnEntriesThatRun(t *testing.T) {
	known := map[controlcoverage.Need]bool{
		controlcoverage.NeedsKeys: true, controlcoverage.NeedsPublicUpstream: true, controlcoverage.NeedsEnterprise: true,
	}
	check := func(what string, e controlcoverage.Entry) {
		if len(e.Needs) > 0 && e.Level == controlcoverage.NotCovered {
			t.Errorf("%s does not run but lists needs %v", what, e.Needs)
		}
		for _, n := range e.Needs {
			if !known[n] || n.Name() == string(n) {
				t.Errorf("%s needs %q, which the legend does not explain", what, n)
			}
		}
	}
	for _, eco := range ecosystem.Names() {
		for _, c := range controlcoverage.Controls {
			check(eco+" "+string(c), controlcoverage.For(eco, c))
		}
		for _, c := range controlcoverage.HostedControls {
			check("hosted "+eco+" "+string(c), controlcoverage.ForHosted(eco, c))
		}
	}
}

// What a check needs was read from each ecosystem's page and the verifiers: the
// attestations of the three ecosystems that publish them exist only on the
// public registry, a signature is judged against keys the tenant registers where
// the upstream publishes none, and a hosted registry's attestation check is part
// of the enterprise build.
func TestNeedsOfSignatureAndAttestationEntries(t *testing.T) {
	for _, tc := range []struct {
		hosted    bool
		ecosystem ecosystem.Ecosystem
		control   controlcoverage.Control
		want      []controlcoverage.Need
	}{
		{false, registries.NPM, controlcoverage.BuildAttestation, []controlcoverage.Need{controlcoverage.NeedsPublicUpstream}},
		{false, registries.PyPI, controlcoverage.BuildAttestation, []controlcoverage.Need{controlcoverage.NeedsPublicUpstream}},
		{false, registries.RubyGems, controlcoverage.BuildAttestation, []controlcoverage.Need{controlcoverage.NeedsPublicUpstream}},
		{false, registries.Maven, controlcoverage.RegistrySignature, []controlcoverage.Need{controlcoverage.NeedsKeys}},
		{false, registries.Apt, controlcoverage.RegistrySignature, []controlcoverage.Need{controlcoverage.NeedsKeys}},
		{false, registries.RPM, controlcoverage.RegistrySignature, []controlcoverage.Need{controlcoverage.NeedsKeys}},
		{false, registries.Apk, controlcoverage.RegistrySignature, []controlcoverage.Need{controlcoverage.NeedsKeys}},
		{false, registries.Docker, controlcoverage.BuildAttestation, nil},
		{false, registries.NPM, controlcoverage.RegistrySignature, nil},
		{true, registries.NPM, controlcoverage.BuildAttestation, []controlcoverage.Need{controlcoverage.NeedsEnterprise}},
		{true, registries.PyPI, controlcoverage.BuildAttestation, []controlcoverage.Need{controlcoverage.NeedsEnterprise}},
		{true, registries.Maven, controlcoverage.BuildAttestation, []controlcoverage.Need{controlcoverage.NeedsEnterprise}},
		{true, registries.Maven, controlcoverage.RegistrySignature, []controlcoverage.Need{controlcoverage.NeedsKeys}},
		{true, registries.Terraform, controlcoverage.RegistrySignature, []controlcoverage.Need{controlcoverage.NeedsKeys}},
	} {
		got := controlcoverage.For(string(tc.ecosystem), tc.control)
		if tc.hosted {
			got = controlcoverage.ForHosted(string(tc.ecosystem), tc.control)
		}
		if !slices.Equal(got.Needs, tc.want) {
			t.Errorf("hosted=%v %s %s: needs %v, want %v", tc.hosted, tc.ecosystem, tc.control, got.Needs, tc.want)
		}
	}
}

// The ecosystem's own documentation settles whether it offers a mechanism, so
// the cause of each of these was checked against it and is held here. An
// ecosystem that gains a mechanism, or a kurra that gains the check, changes
// the entry and this list together.
func TestCausesOfSignatureAndAttestationEntries(t *testing.T) {
	const eco, kurra = controlcoverage.EcosystemLacks, controlcoverage.KurraLacks
	for _, tc := range []struct {
		hosted    bool
		ecosystem ecosystem.Ecosystem
		control   controlcoverage.Control
		want      controlcoverage.Cause
		why       string
	}{
		{false, registries.PyPI, controlcoverage.RegistrySignature, eco, "PyPI removed publisher PGP signatures in 2023 and has not deployed signed metadata (PEP 458)"},
		{false, registries.RubyGems, controlcoverage.RegistrySignature, kurra, "a gem can carry its author's signature, which kurra does not check"},
		{false, registries.Maven, controlcoverage.BuildAttestation, "", "a mirror judges the .sigstore.json bundle beside a file"},
		{false, registries.NuGet, controlcoverage.BuildAttestation, eco, "NuGet's protocol carries no build attestation"},
		{false, registries.Cargo, controlcoverage.BuildAttestation, eco, "crates.io publishes no attestation"},
		{false, registries.Composer, controlcoverage.RegistrySignature, eco, "Packagist publishes nothing to verify"},
		{false, registries.Go, controlcoverage.BuildAttestation, eco, "the module system has no attestation"},
		{false, registries.Terraform, controlcoverage.BuildAttestation, eco, "the provider and module protocols carry none"},
		{false, registries.Apt, controlcoverage.BuildAttestation, eco, "apt has no attestation"},
		{false, registries.Docker, controlcoverage.RegistrySignature, "", "a mirror checks cosign key signatures and Notation signatures"},
		{false, registries.Helm, controlcoverage.RegistrySignature, "", "a mirror reads a chart's provenance file, classic or OCI"},
		{false, registries.Helm, controlcoverage.BuildAttestation, eco, "a classic chart repository publishes no attestation"},
		{true, registries.NPM, controlcoverage.RegistrySignature, eco, "an npm publish carries no publisher signature"},
		{true, registries.RubyGems, controlcoverage.RegistrySignature, kurra, "a gem's author signature is not checked at publish"},
		{true, registries.RubyGems, controlcoverage.BuildAttestation, kurra, "gem push --attestation sends bundles a hosted registry does not verify"},
		{true, registries.NuGet, controlcoverage.RegistrySignature, kurra, "a .nupkg's author signature is not checked at publish"},
		{true, registries.Docker, controlcoverage.BuildAttestation, kurra, "attestations pushed with an image are not judged"},
		{true, registries.Cargo, controlcoverage.RegistrySignature, eco, "a crate is published without a signature"},
	} {
		got := controlcoverage.For(string(tc.ecosystem), tc.control)
		where := "mirror"
		if tc.hosted {
			got = controlcoverage.ForHosted(string(tc.ecosystem), tc.control)
			where = "hosted"
		}
		if got.Cause != tc.want {
			t.Errorf("%s %s %s: cause %q, want %q (%s)", where, tc.ecosystem, tc.control, got.Cause, tc.want, tc.why)
		}
	}
}

// The snapshot the API sends carries the cause, so a client can tell a gap from
// a mechanism that does not exist.
func TestSnapshotCarriesTheCause(t *testing.T) {
	doc := controlcoverage.Snapshot()
	var found bool
	for _, row := range doc.Data {
		if row.Ecosystem != registries.Docker {
			continue
		}
		for _, c := range row.Controls {
			if c.Control == string(controlcoverage.Advisory) {
				found = true
				if c.Level != string(controlcoverage.NotCovered) || c.Cause != string(controlcoverage.KurraLacks) {
					t.Errorf("docker advisory blocking = %s/%s, want not_covered/kurra", c.Level, c.Cause)
				}
			}
		}
	}
	if !found {
		t.Fatal("the snapshot has no docker advisory blocking")
	}
}

func TestCoveredBy(t *testing.T) {
	got := controlcoverage.CoveredBy(controlcoverage.MinimumAge)
	want := []string{"npm", "pypi", "maven", "nuget", "go", "cargo", "rubygems", "composer", "terraform", "apt", "rpm", "apk", "helm"}
	if !slices.Equal(got, want) {
		t.Fatalf("minimum age covers %v, want %v", got, want)
	}
}
