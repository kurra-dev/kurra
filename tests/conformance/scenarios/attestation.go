package scenarios

import (
	"net/url"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

var needsAttestation = []engine.Capability{engine.CapAttestation}

// attestationPolicy is the tenant settings that put the build attestation
// policy on for every ecosystem, with the packages that must have one.
func attestationPolicy(mode string, scope ...string) map[string]any {
	s := map[string]any{"attestation_policy": mode}
	if scope != nil {
		s["attestation_scope"] = scope
	}
	return s
}

func attestationScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "attestation-policy-off-by-default",
			Category:    "attestation",
			Profile:     "enterprise-public",
			Needs:       needsAttestation,
			Description: "With no attestation policy set, a package that publishes no build attestation installs.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "attestation-require-leaves-a-package-outside-the-scope-alone",
			Category:    "attestation",
			Profile:     "enterprise-public",
			Needs:       needsAttestation,
			Description: "A missing attestation is a failure only for a package in the policy's scope, because most packages publish none.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Settings(attestationPolicy("require", "some-other-package"))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "attestation-require-refuses-a-missing-attestation-in-scope",
			Category:    "attestation",
			Profile:     "enterprise-public",
			Needs:       needsAttestation,
			Description: "With the policy set to require, a package in scope that publishes no attestation is refused with the reason, and is listed as refused by the attestation gate.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Settings(attestationPolicy("require", ref.Name))

				require451(c, artifactResource(ref), "attestation")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
				requireBlockedEntry(c, ref.Name, "attestation", "active")
			},
		},
		{
			Name:        "attestation-warn-serves-a-missing-attestation",
			Category:    "attestation",
			Profile:     "enterprise-public",
			Needs:       needsAttestation,
			Description: "With the policy set to warn, a package in scope that publishes no attestation is served.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Settings(attestationPolicy("warn", ref.Name))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "attestation-require-refuses-an-attestation-that-fails",
			Category:    "attestation",
			Profile:     "enterprise-public",
			Needs:       []engine.Capability{engine.CapAttestation, engine.CapBadAttestation},
			Description: "An attestation that does not verify is a failure for any package, in scope or not.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureBadAttestation)
				c.Settings(attestationPolicy("require", "some-other-package"))

				require451(c, artifactResource(ref), "attestation")
				requireBlockedEntry(c, ref.Name, "attestation", "active")
			},
		},
		{
			Name:        "attestation-require-accepts-a-signature-the-orgs-trust-root-vouches-for",
			Category:    "attestation",
			Profile:     "enterprise",
			Needs:       []engine.Capability{engine.CapAttestation, engine.CapOrgTrustRoot},
			Description: "A package whose attestation was made by the Sigstore the organization's trust root names is served under require, besides what Sigstore's public instance vouches for.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureAttested)
				trustTheSuitesSigstore(c)
				c.Settings(attestationPolicy("require", ref.Name))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "attestation-require-refuses-a-signature-no-trust-root-vouches-for",
			Category:    "attestation",
			Profile:     "enterprise",
			Needs:       []engine.Capability{engine.CapAttestation, engine.CapOrgTrustRoot},
			Description: "The same package, with no trust root set by the organization, has an attestation only a private Sigstore vouches for, which Sigstore's public instance does not, so require refuses it.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureAttested)
				c.Settings(attestationPolicy("require", ref.Name))

				require451(c, artifactResource(ref), "attestation")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
		{
			Name:        "attestation-require-applies-to-cached-packages",
			Category:    "attestation",
			Profile:     "enterprise-public",
			Needs:       needsAttestation,
			Description: "A package cached before the policy was tightened is refused on its next download.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				c.Settings(attestationPolicy("require", ref.Name))

				require451(c, artifactResource(ref), "attestation")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "attestation-override-for-one-ecosystem",
			Category:    "attestation",
			Profile:     "enterprise-public",
			Needs:       needsAttestation,
			Description: "A per-ecosystem override tightens the tenant-wide policy for its ecosystem, and never loosens it.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				eco := ecosystem(c)
				overrides := func(mode string) map[string]any { return map[string]any{eco: mode} }

				c.Settings(map[string]any{"attestation_policy": "off", "attestation_policy_overrides": overrides("require"), "attestation_scope": []string{ref.Name}})
				require451(c, artifactResource(ref), "attestation")

				c.Settings(map[string]any{"attestation_policy": "require", "attestation_policy_overrides": overrides("off")})
				require451(c, artifactResource(ref), "attestation")

				c.Settings(map[string]any{"attestation_policy": "off", "attestation_policy_overrides": overrides("warn")})
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "attestation-refusal-is-audited",
			Category:    "attestation",
			Profile:     "enterprise-public",
			Needs:       needsAttestation,
			Description: "A download refused by the attestation policy is recorded in the audit log, naming the package.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Settings(attestationPolicy("require", ref.Name))
				require451(c, artifactResource(ref), "attestation")

				eventually(c, "an artifact.attestation_blocked audit event for "+ref.Name, func() bool {
					var out struct {
						Data []struct {
							Artifact string `json:"artifact"`
						} `json:"data"`
					}
					c.Admin("GET", "/audit-events?"+url.Values{"action": {"artifact.attestation_blocked"}, "limit": {"50"}}.Encode(), nil, &out)
					for _, e := range out.Data {
						if containsFold(e.Artifact, ref.Name) {
							return true
						}
					}
					return false
				})
			},
		},
		{
			Name:        "attestation-settings-validated",
			Category:    "attestation",
			Profile:     "enterprise-public",
			Needs:       needsAttestation,
			Description: "A policy that is not off, warn or require is refused when saved, as is a scope that is not a list of patterns.",
			Run: func(c *engine.Ctx) {
				c.RequireSettingsRefused(map[string]any{"attestation_policy": "sometimes"}, 422)
				c.RequireSettingsRefused(map[string]any{"attestation_scope": "everything"}, 422)
			},
		},
	}
}
