package scenarios

import (
	"testing"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

func TestAllScenariosAreWellFormed(t *testing.T) {
	categories := map[string]bool{
		"install": true, "cache": true, "failures": true, "auth": true, "security": true,
		"delivery": true, "age": true, "governance": true, "advisory": true,
		"reputation": true, "reservations": true, "settings": true,
		"lockfile": true, "audit": true, "publish": true, "catalog": true, "license": true, "signature": true, "attestation": true, "tenancy": true,
	}
	seen := map[string]bool{}
	for _, s := range All() {
		if s.Name == "" || s.Run == nil || s.Description == "" {
			t.Errorf("scenario %+v is missing a name, description or Run", s.Name)
		}
		if seen[s.Name] {
			t.Errorf("duplicate scenario name %q", s.Name)
		}
		seen[s.Name] = true
		if !categories[s.Category] {
			t.Errorf("%s: unknown category %q", s.Name, s.Category)
		}
	}
}

func TestEveryScenarioNamesARealProfile(t *testing.T) {
	for _, s := range All() {
		if _, ok := stack.ProfileByName(s.Profile); !ok {
			t.Errorf("%s: unknown stack profile %q", s.Name, s.Profile)
		}
	}
}

func TestEnterpriseFeaturesRunOnTheEnterpriseBuild(t *testing.T) {
	for _, s := range All() {
		p, _ := stack.ProfileByName(s.Profile)
		switch s.Category {
		case "age", "governance", "advisory", "reputation", "reservations", "publish":
			if !p.Enterprise {
				t.Errorf("%s (%s) needs an enterprise-licensed feature but runs on profile %q", s.Name, s.Category, p.Name)
			}
		}
	}
}

func TestAdvisoryScenariosUseThePublicUpstreamProfile(t *testing.T) {
	for _, s := range All() {
		if s.Category != "advisory" {
			continue
		}
		if p, _ := stack.ProfileByName(s.Profile); !p.PublicUpstream {
			t.Errorf("%s: advisory checks only run for the public upstream, but profile %q is not one", s.Name, s.Profile)
		}
	}
}

func TestRequiredScenariosExist(t *testing.T) {
	want := []string{
		"install-package", "install-transitive-dependencies", "cache-miss", "cache-hit",
		"upstream-404", "upstream-500", "upstream-503", "upstream-timeout",
		"authenticated-install", "no-direct-internet-access", "repeat-install",
		"offline-cache", "partial-download", "checksum-failure", "redirect",
		"connection-reset", "scoped-package", "metadata", "tls-untrusted-ca",
		"delivery-redirect", "delivery-proxy-by-default", "delivery-presign-expiry",
		"min-age-blocks-fresh-release", "governance-block-version", "advisory-blocks-vulnerable-version",
		"typosquat-blocks-close-lookalike", "reservation-shadows-mirror", "ecosystem-disabled",
	}
	have := map[string]bool{}
	for _, s := range All() {
		have[s.Name] = true
	}
	for _, name := range want {
		if !have[name] {
			t.Errorf("missing scenario %q", name)
		}
	}
}

func TestOnlyTheBypassControlMayGoDirect(t *testing.T) {
	for _, s := range All() {
		if s.AllowDirect && s.Name != "canary-detects-bypass" {
			t.Errorf("%s is exempt from the no-direct-access invariant", s.Name)
		}
	}
}

func TestTimingSensitiveScenariosRunSerially(t *testing.T) {
	serial := map[string]bool{}
	for _, s := range All() {
		serial[s.Name] = s.Serial
	}
	for _, name := range []string{"upstream-timeout", "slow-response", "governance-block-expires", "concurrent-misses-fetch-upstream-once", "fetch-mode-direct-is-the-fill"} {
		if !serial[name] {
			t.Errorf("%s should be Serial", name)
		}
	}
}

func TestCapabilityNeedsAreKnown(t *testing.T) {
	known := map[engine.Capability]bool{
		engine.CapAuth: true, engine.CapScoped: true, engine.CapLockfile: true,
		engine.CapIntegrity: true, engine.CapView: true, engine.CapReleaseTime: true, engine.CapPublisherReleaseTime: true,
		engine.CapRedirectDelivery: true, engine.CapTyposquat: true,
		engine.CapAuthBasic: true, engine.CapAudit: true, engine.CapAdvisory: true, engine.CapMetadataURLs: true, engine.CapValidatesMetadata: true, engine.CapUpstreamRefusalStatus: true, engine.CapAuthChallenge: true, engine.CapListingMarker: true, engine.CapLockfileURLs: true, engine.CapLockfileRepoint: true, engine.CapUnpublish: true, engine.CapHeadArtifact: true, engine.CapLicense: true, engine.CapRegistrySignature: true, engine.CapExactReservations: true, engine.CapAttestation: true, engine.CapRetries429: true, engine.CapBadAttestation: true, engine.CapBadSignature: true, engine.CapSignedPackage: true, engine.CapDenialAsNotFound: true, engine.CapPing: true, engine.CapPublish: true, engine.CapFallsBack: true, engine.CapThrottleAs503: true, engine.CapRepeatsLookups: true, engine.CapUnsignedPackage: true, engine.CapVerifiesBeforeStoring: true, engine.CapNoRevalidation: true, engine.CapNameJudgedOnFiles: true, engine.CapTokenChallenge: true, engine.CapUpstreamRefusalAs403: true, engine.CapImmutableVersions: true, engine.CapVersionFromMetadata: true, engine.CapIndexSignature: true, engine.CapIndexVouches: true, engine.CapHostedSignature: true, engine.CapHostedAttestation: true, engine.CapOrgTrustRoot: true, engine.CapReferrerSignature: true, engine.CapNotationSignature: true,
	}
	for _, s := range All() {
		for _, n := range s.Needs {
			if !known[n] {
				t.Errorf("%s needs unknown capability %q", s.Name, n)
			}
		}
	}
}
