package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

var needsNotation = []engine.Capability{engine.CapRegistrySignature, engine.CapNotationSignature}

// notationScenarios are the signatures Notation attaches to an image as an OCI
// referrer. They are judged as the registry signature: one by a certificate
// registered on the mirror is accepted, one by any other is not.
func notationScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "notation-signature-require-accepts-a-signer-the-mirror-trusts",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       needsNotation,
			Description: "With the signature policy set to require, an image carrying a Notation signature whose certificate chain contains a certificate registered on the mirror installs.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureNotationSigned)
				c.Settings(signaturePolicy("require"))

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "notation-signature-require-refuses-a-signer-the-mirror-does-not-trust",
			Category:    "signature",
			Profile:     "enterprise-public",
			Needs:       needsNotation,
			Description: "With the signature policy set to require, an image whose Notation signature is by a certificate the mirror does not hold is refused.",
			Run: func(c *engine.Ctx) {
				// The mirror is given the CA of the trusted signer, not of this one.
				ref := c.Fixture(engine.FixtureNotationOther)
				c.Settings(signaturePolicy("require"))

				require451(c, artifactResource(ref), "signature")
				requireBlockedEntry(c, ref.Name, "signature", "active")
			},
		},
	}
}
