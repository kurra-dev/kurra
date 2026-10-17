package scenarios

import (
	"net/url"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
)

var needsSignature = []engine.Capability{engine.CapRegistrySignature}

// needsUnsigned is for a scenario that installs a package nothing signs,
// which a protocol that cannot carry an unsigned package does not have.
var needsUnsigned = []engine.Capability{engine.CapRegistrySignature, engine.CapUnsignedPackage}

// signaturePolicy is the tenant setting that turns the registry signature
// policy on for every ecosystem.
func signaturePolicy(mode string) map[string]any {
	return map[string]any{"signature_policy": mode}
}

func signatureScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "signature-policy-off-by-default",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       needsSignature,
			Description: "With no signature policy set, a package its registry does not sign installs.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "signature-require-refuses-an-unsigned-package",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       needsUnsigned,
			Description: "With the policy set to require, a package the registry does not sign is refused with the reason, never takes its real name in the cache, and is listed as refused by the signature gate.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Settings(signaturePolicy("require"))

				require451(c, artifactResource(ref), "signature")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
				requireBlockedEntry(c, ref.Name, "signature", "active")
			},
		},
		{
			Name:        "signature-warn-serves-an-unsigned-package",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       needsUnsigned,
			Description: "With the policy set to warn, a package the registry does not sign is served.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Settings(signaturePolicy("warn"))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "signature-require-applies-to-cached-packages",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       needsUnsigned,
			Description: "A package cached before the policy was tightened is refused on its next download.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				c.Settings(signaturePolicy("require"))

				require451(c, artifactResource(ref), "signature")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "signature-require-accepts-a-verified-package",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       []engine.Capability{engine.CapRegistrySignature, engine.CapSignedPackage},
			Description: "With the policy set to require, a package whose signature verifies installs.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSigned)
				c.Settings(signaturePolicy("require"))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "signature-require-refuses-an-invalid-signature",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       []engine.Capability{engine.CapRegistrySignature, engine.CapBadSignature},
			Description: "With the policy set to require, a package whose signature does not verify is refused.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureBadSignature)
				c.Settings(signaturePolicy("require"))

				if c.Adapter.Supports(engine.CapVerifiesBeforeStoring) {
					// The check is made before the file is stored, whatever the
					// policy, and a failure is a bad gateway.
					engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).Artifact}), 502)
					return
				}
				require451(c, artifactResource(ref), "signature")
				requireBlockedEntry(c, ref.Name, "signature", "active")
			},
		},
		{
			Name:        "signature-warn-serves-an-invalid-signature",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       []engine.Capability{engine.CapRegistrySignature, engine.CapBadSignature},
			Description: "With the policy set to warn, a package whose signature does not verify is still served.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureBadSignature)
				c.Settings(signaturePolicy("warn"))

				want := 200
				if c.Adapter.Supports(engine.CapVerifiesBeforeStoring) {
					want = 502 // refused whatever the policy
				}
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).Artifact}), want)
			},
		},
		{
			Name:        "signature-require-refuses-a-package-of-an-index-that-fails-its-signature",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       []engine.Capability{engine.CapRegistrySignature, engine.CapSignedPackage, engine.CapIndexSignature},
			Description: "With the policy set to require, a package whose own signature verifies is refused when the index that lists it does not match its signature.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSigned)
				c.IndexSignature(fixture.IndexBad)
				c.Settings(signaturePolicy("require"))

				require451(c, artifactResource(ref), "signature")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
				requireBlockedEntry(c, ref.Name, "signature", "active")
			},
		},
		{
			Name:        "signature-warn-serves-a-package-of-an-index-that-fails-its-signature",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       []engine.Capability{engine.CapRegistrySignature, engine.CapSignedPackage, engine.CapIndexSignature},
			Description: "With the policy set to warn, a package of an index that does not match its signature is still served. The file is asked for directly: a client may refuse such an index itself.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSigned)
				c.IndexSignature(fixture.IndexBad)
				c.Settings(signaturePolicy("warn"))

				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).Artifact}), 200)
			},
		},
		{
			Name:        "signature-require-accepts-a-package-a-verified-index-lists",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       []engine.Capability{engine.CapRegistrySignature, engine.CapUnsignedPackage, engine.CapIndexVouches},
			Description: "With the policy set to require, a package that carries no signature installs when the index that lists it verifies and holds its checksum.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureIndexSigned)
				c.IndexSignature(fixture.IndexGood)
				c.Settings(signaturePolicy("require"))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "signature-override-for-one-ecosystem",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       needsUnsigned,
			Description: "A per-ecosystem override tightens the tenant-wide policy for its ecosystem, and never loosens it.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				eco := ecosystem(c)

				c.Settings(map[string]any{"signature_policy": "off", "signature_policy_overrides": map[string]any{eco: "require"}})
				require451(c, artifactResource(ref), "signature")

				c.Settings(map[string]any{"signature_policy": "require", "signature_policy_overrides": map[string]any{eco: "off"}})
				require451(c, artifactResource(ref), "signature")

				c.Settings(map[string]any{"signature_policy": "off", "signature_policy_overrides": map[string]any{eco: "warn"}})
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "signature-refusal-is-audited",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       needsUnsigned,
			Description: "A download refused by the signature policy is recorded in the audit log, naming the package.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Settings(signaturePolicy("require"))
				require451(c, artifactResource(ref), "signature")

				eventually(c, "an artifact.signature_blocked audit event for "+ref.Name, func() bool {
					var out struct {
						Data []struct {
							Artifact string `json:"artifact"`
						} `json:"data"`
					}
					c.Admin("GET", "/audit-events?"+url.Values{"action": {"artifact.signature_blocked"}, "limit": {"50"}}.Encode(), nil, &out)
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
			Name:        "signature-settings-validated",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       needsSignature,
			Description: "A policy that is not off, warn or require is refused when saved, as is an override for an ecosystem with a bad value.",
			Run: func(c *engine.Ctx) {
				c.RequireSettingsRefused(map[string]any{"signature_policy": "sometimes"}, 422)
				c.RequireSettingsRefused(map[string]any{"signature_policy_overrides": map[string]any{ecosystem(c): "sometimes"}}, 422)
			},
		},
	}
}
