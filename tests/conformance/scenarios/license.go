package scenarios

import (
	"context"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

var needsLicense = []engine.Capability{engine.CapLicense}

// licensePolicy sets the tenant's license policy and removes it when the
// scenario ends.
func licensePolicy(c *engine.Ctx, mode string, expressions ...string) {
	c.T.Helper()
	licensePolicyUnknown(c, mode, "", expressions...)
}

// licensePolicyUnknown is licensePolicy with the policy's unknown_action set
// ("" leaves it to the default).
func licensePolicyUnknown(c *engine.Ctx, mode, unknownAction string, expressions ...string) {
	c.T.Helper()
	body := map[string]any{"mode": mode, "expressions": expressions}
	if unknownAction != "" {
		body["unknown_action"] = unknownAction
	}
	c.Admin("PUT", "/license-policy", body, nil)
	c.Cleanup(func(ctx context.Context) error {
		_, err := c.Stack.Admin(ctx, "DELETE", "/license-policy", nil, nil)
		return err
	})
}

func licenseScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "license-deny-list-refuses-a-denied-license",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "With a deny-list, a version whose license is on it is refused with the reason, before its bytes are fetched, and is listed as refused by the license gate.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Licenses(map[string]string{ref.Name: "GPL-3.0-only"})
				licensePolicy(c, "deny", "GPL-3.0-only")

				run := require451(c, artifactResource(ref), "GPL-3.0-only")
				if !c.Adapter.Supports(engine.CapLicenseFromFile) {
					engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(artifactResource(ref)))
				}
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
				requireBlockedEntry(c, ref.Name, "license", "active")
			},
		},
		{
			Name:        "license-deny-list-allows-other-licenses",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "A version under a license the deny-list does not name installs.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Licenses(map[string]string{ref.Name: "MIT"})
				licensePolicy(c, "deny", "GPL-3.0-only")

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "license-allow-list-refuses-anything-else",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "With an allow-list, a license it does not name is refused and one it names installs.",
			Run: func(c *engine.Ctx) {
				allowed := c.Fixture(engine.FixtureSimple)
				refused := c.Fixture(engine.FixtureLarge)
				c.Licenses(map[string]string{allowed.Name: "MIT", refused.Name: "AGPL-3.0-only"})
				licensePolicy(c, "allow", "MIT", "Apache-2.0")

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, allowed))
				engine.RequirePresence(c.T, c, allowed, engine.Intact)
				c.FreshClient()
				require451(c, artifactResource(refused), "AGPL-3.0-only")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, refused))
				engine.RequirePresence(c.T, c, refused, engine.Absent)
			},
		},
		{
			Name:        "license-compound-license-is-judged-by-its-parts",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "With a deny-list, a license that joins a denied one with AND is refused, and one that offers it as an OR alternative installs.",
			Run: func(c *engine.Ctx) {
				both := c.Fixture(engine.FixtureSimple)
				either := c.Fixture(engine.FixtureLarge)
				c.Licenses(map[string]string{both.Name: "MIT AND GPL-3.0-only", either.Name: "MIT OR GPL-3.0-only"})
				licensePolicy(c, "deny", "GPL-3.0-only")

				require451(c, artifactResource(both), "GPL-3.0-only")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, both))
				engine.RequirePresence(c.T, c, both, engine.Absent)

				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, either))
				engine.RequirePresence(c.T, c, either, engine.Intact)
			},
		},
		{
			Name:        "license-unknown-is-refused-by-default",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "A version whose license cannot be read is refused under the default policy, in allow mode and in deny mode.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Licenses(map[string]string{ref.Name: "not an spdx license"})
				licensePolicy(c, "allow", "MIT")
				require451(c, artifactResource(ref), "license")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)

				licensePolicy(c, "deny", "GPL-3.0-only")
				c.FreshClient()
				require451(c, artifactResource(ref), "license")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "license-unknown-allowed-when-chosen",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "A policy with unknown_action allow lets a version whose license cannot be read through.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Licenses(map[string]string{ref.Name: "not an spdx license"})
				licensePolicyUnknown(c, "allow", "allow", "MIT")

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "license-policy-tightened-after-caching",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "A policy set after a package was cached stops it being served at once.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Licenses(map[string]string{ref.Name: "GPL-3.0-only"})
				if c.Adapter.Supports(engine.CapLicenseFromFile) {
					// The license is remembered only from a file read under a policy.
					licensePolicy(c, "deny", "AGPL-3.0-only")
				}
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))

				licensePolicy(c, "deny", "GPL-3.0-only")
				require451(c, artifactResource(ref), "GPL-3.0-only")
				c.FreshClient()
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "license-exception-lets-a-package-through",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "An exception for one package, scoped to the license gate, lets it through a deny-list that would refuse it.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Licenses(map[string]string{ref.Name: "GPL-3.0-only"})
				licensePolicy(c, "deny", "GPL-3.0-only")
				require451(c, artifactResource(ref), "GPL-3.0-only")

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "license"})
				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "license-policy-removed",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "Removing the policy lets a package it refused through at once.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Licenses(map[string]string{ref.Name: "GPL-3.0-only"})
				licensePolicy(c, "deny", "GPL-3.0-only")
				require451(c, artifactResource(ref), "GPL-3.0-only")

				c.Admin("DELETE", "/license-policy", nil, nil)
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).Artifact}), 200)
				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "license-policy-validated",
			Category:    "license",
			Profile:     "enterprise-public",
			Needs:       needsLicense,
			Description: "A policy with an unknown mode or unknown_action, no licenses, an entry that is not an SPDX license, or an entry that joins licenses is rejected.",
			Run: func(c *engine.Ctx) {
				for _, body := range []map[string]any{
					{"mode": "maybe", "expressions": []string{"MIT"}},
					{"mode": "deny", "expressions": []string{"MIT"}, "unknown_action": "warn"},
					{"mode": "deny", "expressions": []string{}},
					{"mode": "deny", "expressions": []string{"GPL-3.0-only OR AGPL-3.0-only"}},
					{"mode": "deny", "expressions": []string{"not a license ((("}},
				} {
					status, err := c.Stack.Admin(c.Ctx, "PUT", "/license-policy", body, nil)
					if err == nil || status != 422 {
						c.T.Errorf("PUT license-policy %v = %d (%v), want 422", body, status, err)
						c.T.FailNow()
					}
				}
			},
		},
	}
}
