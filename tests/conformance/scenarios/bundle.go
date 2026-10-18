package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

var needsBundle = []engine.Capability{engine.CapReferrerSignature}

// bundleScenarios are the signatures that newer cosign attaches to an image as
// an OCI referrer, in the bundle format, which a mirror finds through the
// referrers API. They are judged as the signatures of the legacy form are: one
// made with a registered key is the registry signature, and a keyless one is the
// build attestation.
func bundleScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "bundle-signature-require-accepts-a-bundle-signed-with-a-registered-key",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       append([]engine.Capability{engine.CapRegistrySignature}, needsBundle...),
			Description: "With the signature policy set to require, an image whose signature is a bundle attached as a referrer, made with a key registered on the mirror, installs.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureBundleSigned)
				c.Settings(signaturePolicy("require"))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "bundle-signature-require-refuses-a-bundle-signed-by-another-key",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       append([]engine.Capability{engine.CapRegistrySignature}, needsBundle...),
			Description: "With the signature policy set to require, an image whose bundle was made with a key the mirror does not hold is refused.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureBundleWrongKey)
				c.Settings(signaturePolicy("require"))

				require451(c, artifactResource(ref), "signature")
				requireBlockedEntry(c, ref.Name, "signature", "active")
			},
		},
		{
			Name:        "bundle-attestation-require-accepts-a-bundle-the-orgs-trust-root-vouches-for",
			Category:    "attestation",
			Profile:     "enterprise",
			Needs:       append([]engine.Capability{engine.CapAttestation, engine.CapOrgTrustRoot}, needsBundle...),
			Description: "An image whose keyless signature is a bundle attached as a referrer, made by the Sigstore the organization's trust root names, is served under require.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureBundleAttested)
				trustTheSuitesSigstore(c)
				c.Settings(attestationPolicy("require", ref.Name))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "bundle-attestation-require-refuses-a-bundle-no-trust-root-vouches-for",
			Category:    "attestation",
			Profile:     "enterprise",
			Needs:       append([]engine.Capability{engine.CapAttestation, engine.CapOrgTrustRoot}, needsBundle...),
			Description: "The same image, with no trust root set by the organization, has a bundle only a private Sigstore vouches for, which Sigstore's public instance does not, so require refuses it.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureBundleAttested)
				c.Settings(attestationPolicy("require", ref.Name))

				require451(c, artifactResource(ref), "attestation")
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
	}
}
