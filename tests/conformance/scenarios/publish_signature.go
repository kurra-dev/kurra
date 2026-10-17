package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

var needsHostedSignature = []engine.Capability{engine.CapPublish, engine.CapHostedSignature}

// registerSigningKey gives the hosted registry the key the adapter signs with.
func registerSigningKey(c *engine.Ctx, registryID string) {
	c.T.Helper()
	signer, ok := c.Adapter.(engine.HostedSigner)
	if !ok {
		c.T.Errorf("adapter %s has no signing key to give a hosted registry", c.Adapter.Name())
		c.T.FailNow()
	}
	c.Admin("POST", "/registries/"+registryID+"/signing-keys", map[string]any{
		"key_type": "openpgp", "label": "conformance", "public_key": signer.HostedSigningKey(),
	}, nil)
}

func publishSignatureScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "publish-signed-version-installs",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsHostedSignature,
			Description: "A version deployed with signatures that verify against a key registered on the hosted registry is committed and installs.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixturePublishedSigned)
				t := toHosted(c, ref.Name, false)
				registerSigningKey(c, t.Hosted.ID)

				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, ref))

				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "publish-bad-signature-is-refused",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsHostedSignature,
			Description: "A version whose signatures do not verify against the registry's key is refused when it is committed with 400, and does not install.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixturePublishedBadSignature)
				t := toHosted(c, ref.Name, false)
				registerSigningKey(c, t.Hosted.ID)

				run := c.RunRef(engine.OpPublish, ref)
				engine.RequireFailure(c.T, run)
				engine.RequireOutputContains(c.T, run, "HTTP 400")

				c.FreshClient()
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
		{
			Name:     "publish-signature-without-a-key-is-stored-unverified",
			Category: "publish",
			Profile:  "enterprise",
			Needs:    needsHostedSignature,
			// A registry with no key cannot judge a signature, so it keeps it
			// unverified rather than refusing the version. Whether it should
			// is an open decision, and this asserts what happens today.
			Description: "With no signing key registered, a deployed signature is stored unverified, even one that would not verify, and the version installs.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixturePublishedBadSignature)
				toHosted(c, ref.Name, false)

				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, ref))

				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "publish-require-signatures-refuses-an-unsigned-version",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       append([]engine.Capability{engine.CapRegistrySignature}, needsHostedSignature...),
			Description: "With the registry's signature policy set to require, a version deployed without signatures is refused and does not install; one with signatures that verify is committed.",
			Run: func(c *engine.Ctx) {
				unsigned := c.Fixture(engine.FixturePublished)
				signed := c.Fixture(engine.FixturePublishedSigned)
				t := toHosted(c, unsigned.Name, false)
				if status, id := reserve(c, t.Hosted.ID, signed.Name, false); id == "" {
					c.T.Errorf("reserve %s = %d", signed.Name, status)
					c.T.FailNow()
				}
				registerSigningKey(c, t.Hosted.ID)
				c.PatchRegistry(map[string]any{"settings": map[string]any{"signature_policy": "require"}})

				engine.RequireFailure(c.T, c.RunRef(engine.OpPublish, unsigned))
				c.FreshClient()
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, unsigned))
				engine.RequirePresence(c.T, c, unsigned, engine.Absent)

				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, signed))
				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, signed))
				engine.RequirePresence(c.T, c, signed, engine.Intact)
			},
		},
	}
}
