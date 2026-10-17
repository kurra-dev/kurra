package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// otherTenant creates a second tenant of the organization with a token of its
// own, both gone when the scenario ends.
func otherTenant(c *engine.Ctx) (tenant *stack.OtherTenant, tok stack.Token) {
	c.T.Helper()
	tenant, err := c.Stack.CreateTenant(c.Ctx, "other-"+c.Tag())
	if err != nil {
		c.T.Errorf("create a second tenant: %v", err)
		c.T.FailNow()
	}
	tok, err = tenant.CreateToken(c.Ctx, "other")
	if err != nil {
		c.T.Errorf("mint a token in the second tenant: %v", err)
		c.T.FailNow()
	}
	return tenant, tok
}

func tenancyScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "tenant-isolation-token-is-refused",
			Category:    "tenancy",
			Profile:     "enterprise",
			Needs:       []engine.Capability{engine.CapAuth},
			Description: "Another tenant's token cannot read this tenant's registry, cached content included, and the attempt does not reach the upstream.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				res := artifactResource(ref)
				_, tok := otherTenant(c)

				c.WithToken(tok)
				c.FreshClient()
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireFailure(c.T, run)
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(res))
				engine.RequireNoProxyRequest(c.T, run, artifact(c, res).Status(200))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
		{
			Name:        "tenant-isolation-cache-is-not-shared",
			Category:    "tenancy",
			Profile:     "enterprise",
			Description: "A second tenant mirroring the same upstream under the same name does not read the first tenant's cached copy: its first fetch is a miss that reaches the upstream.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				res := artifactResource(ref)
				tenant, tok := otherTenant(c)
				eco, _ := c.Adapter.Mirror()
				// A registry addressed by hostname has a slug of its own: the
				// name it answers to is not the tenant's to choose twice.
				slug := c.Registry.Slug
				if _, ok := c.Adapter.(engine.HostAddressed); ok {
					slug = "other-" + c.Tag()
				}
				reg, err := tenant.CreateMirror(c.Ctx, c.Stack, eco, slug, c.UpstreamURL(), engine.MirrorSettingsOf(c.Adapter))
				if err != nil {
					c.T.Errorf("create the second tenant's mirror: %v", err)
					c.T.FailNow()
				}

				c.UseRegistry(reg, tok)
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequireCacheMiss(c.T, run, artifact(c, res))
				engine.RequireUpstreamRequest(c.T, run, upstreamArtifact(res))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "min-age-org-floor-applies",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "A minimum age the organization sets applies to a tenant that set none, and an older version still installs.",
			Run: func(c *engine.Ctx) {
				if err := c.Stack.PatchOrgSettings(c.Ctx, minAge); err != nil {
					c.T.Errorf("set the organization's floor: %v", err)
					c.T.FailNow()
				}
				blocked := c.Run(engine.OpInstall, engine.FixtureFresh)
				engine.RequireFailure(c.T, blocked)
				engine.RequireNoUpstreamRequest(c.T, blocked, upstreamArtifact(artifactResource(blocked.Ref)))

				c.FreshClient()
				allowed := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, allowed)
				engine.RequirePresence(c.T, c, allowed.Ref, engine.Intact)
			},
		},
		{
			Name:        "min-age-org-floor-raises-a-looser-tenant",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "A tenant minimum below the organization's floor is raised to it: a three-day-old version the tenant allows is held back once the floor is seven days.",
			Run: func(c *engine.Ctx) {
				c.Settings(map[string]any{"min_age_days": 2})
				allowed := c.Run(engine.OpInstall, engine.FixtureAged)
				engine.RequireSuccess(c.T, allowed)

				if err := c.Stack.PatchOrgSettings(c.Ctx, minAge); err != nil {
					c.T.Errorf("set the organization's floor: %v", err)
					c.T.FailNow()
				}
				c.FreshClient()
				blocked := c.Run(engine.OpInstall, engine.FixtureAged)
				engine.RequireFailure(c.T, blocked)
			},
		},
		{
			Name:        "min-age-tenant-cannot-loosen-the-org-floor",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "A tenant setting below the organization's floor is refused with a 422 naming the field, and a stricter one is accepted.",
			Run: func(c *engine.Ctx) {
				if err := c.Stack.PatchOrgSettings(c.Ctx, minAge); err != nil {
					c.T.Errorf("set the organization's floor: %v", err)
					c.T.FailNow()
				}
				c.RequireSettingsRefused(map[string]any{"min_age_days": 1}, 422)
				c.Settings(map[string]any{"min_age_days": 14})
			},
		},
	}
}
