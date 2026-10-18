package scenarios

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/sigstoretest"
)

var needsHostedAttestation = []engine.Capability{engine.CapPublish, engine.CapHostedAttestation}

// trustTheSuitesSigstore makes the organization's trust root the one of the
// suite's own Sigstore that signs FixturePublishedAttested, and nothing else, so
// a bundle verifies only if it came from there.
func trustTheSuitesSigstore(c *engine.Ctx) {
	c.T.Helper()
	trusted, _, err := sigstoretest.Shared()
	if err != nil {
		c.T.Errorf("make the suite's Sigstore: %v", err)
		c.T.FailNow()
	}
	raw, err := trusted.TrustedRootJSON()
	if err != nil {
		c.T.Errorf("make its trust root: %v", err)
		c.T.FailNow()
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		c.T.Errorf("read its trust root: %v", err)
		c.T.FailNow()
	}
	if err := c.Stack.PatchOrgSettings(c.Ctx, map[string]any{"provenance_trust_root": doc}); err != nil {
		c.T.Errorf("set the organization's trust root: %v", err)
		c.T.FailNow()
	}
}

// attestationOutcome is what the registry kept about a published package's
// build attestation: whether it verified, and the trust root that verified it.
type attestationOutcome struct {
	Status    string
	TrustRoot string
}

// hostedAttestation reads the build attestation the registry kept for the one
// file it holds for name, from its package detail.
func hostedAttestation(c *engine.Ctx, name string) attestationOutcome {
	c.T.Helper()
	var versions struct {
		Data []struct {
			Version string `json:"version"`
			Path    string `json:"path"`
		} `json:"data"`
	}
	c.Admin("GET", "/artifacts/versions?"+url.Values{"ecosystem": {ecosystem(c)}, "name": {name}, "hosted": {"true"}}.Encode(), nil, &versions)
	if len(versions.Data) == 0 {
		c.T.Errorf("the hosted registry holds no file of %s", name)
		c.T.FailNow()
	}
	// A version of some ecosystems is several files; the attestation is the
	// jar's.
	v := versions.Data[0]
	for _, row := range versions.Data {
		if strings.HasSuffix(row.Path, ".jar") {
			v = row
		}
	}
	var detail struct {
		Attestations struct {
			Status string `json:"status"`
			SLSA   *struct {
				TrustRoot string `json:"trust_root"`
			} `json:"slsa"`
		} `json:"attestations"`
	}
	c.Admin("GET", "/artifacts/lookup?"+url.Values{
		"ecosystem": {ecosystem(c)}, "name": {name}, "hosted": {"true"}, "version": {v.Version}, "path": {v.Path},
	}.Encode(), nil, &detail)
	out := attestationOutcome{Status: detail.Attestations.Status}
	if detail.Attestations.SLSA != nil {
		out.TrustRoot = detail.Attestations.SLSA.TrustRoot
	}
	return out
}

func attestations(mode string) map[string]any {
	return map[string]any{"settings": map[string]any{"attestations": mode}}
}

func publishAttestationScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "publish-attestation-verifies-against-the-orgs-trust-root",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsHostedAttestation,
			Description: "A build attestation published with a package, signed by the authority the organization's trust root names, verifies: the version is committed and installs, and the package detail says it verified against the organization's trust root.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixturePublishedAttested)
				toHosted(c, ref.Name, false)
				trustTheSuitesSigstore(c)
				c.PatchRegistry(attestations("require-valid"))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, ref))

				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)

				org, err := c.Stack.OrgID(c.Ctx)
				if err != nil {
					c.T.Errorf("the organization's id: %v", err)
					c.T.FailNow()
				}
				got := hostedAttestation(c, ref.Name)
				if got.Status != "verified" || got.TrustRoot != "org:"+org {
					c.T.Errorf("the attestation is %q against trust root %q, want verified against %q", got.Status, got.TrustRoot, "org:"+org)
				}
			},
		},
		{
			Name:        "publish-attestation-from-another-authority-is-refused",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsHostedAttestation,
			Description: "With the registry set to require valid attestations, a package whose attestation was signed by an authority the organization's trust root does not name is refused with 400, and does not install.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixturePublishedBadAttestation)
				toHosted(c, ref.Name, false)
				trustTheSuitesSigstore(c)
				c.PatchRegistry(attestations("require-valid"))

				run := c.RunRef(engine.OpPublish, ref)
				engine.RequireFailure(c.T, run)
				engine.RequireOutputContains(c.T, run, "HTTP 400")

				c.FreshClient()
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
		{
			Name:        "publish-attestation-from-another-authority-is-recorded-as-failed",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsHostedAttestation,
			Description: "With the registry set to accept attestations, a package whose attestation does not verify is still published, and the package detail records the attestation as failed.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixturePublishedBadAttestation)
				toHosted(c, ref.Name, false)
				trustTheSuitesSigstore(c)
				c.PatchRegistry(attestations("accept"))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, ref))

				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)

				if got := hostedAttestation(c, ref.Name); got.Status != "failed" {
					c.T.Errorf("the attestation is %q, want failed", got.Status)
				}
			},
		},
		{
			Name:        "publish-attestation-needs-the-orgs-trust-root",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsHostedAttestation,
			Description: "With no trust root set, an organization trusts Sigstore's public instance only, so an attestation from the suite's authority does not verify, and a registry that requires valid ones refuses the package.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixturePublishedAttested)
				toHosted(c, ref.Name, false)
				c.PatchRegistry(attestations("require-valid"))

				run := c.RunRef(engine.OpPublish, ref)
				engine.RequireFailure(c.T, run)
				engine.RequireOutputContains(c.T, run, "HTTP 400")
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
		{
			Name:        "publish-require-valid-attestations-refuses-a-package-without-one",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsHostedAttestation,
			Description: "With the registry set to require valid attestations, a package published without one is refused, and does not install.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixturePublished)
				toHosted(c, ref.Name, false)
				trustTheSuitesSigstore(c)
				c.PatchRegistry(attestations("require-valid"))

				engine.RequireFailure(c.T, c.RunRef(engine.OpPublish, ref))
				c.FreshClient()
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
	}
}
