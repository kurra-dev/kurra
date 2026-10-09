package scenarios

import (
	"strings"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

func installScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "install-package",
			Category:    "install",
			Description: "A package installs through the proxy, and every request reaches the proxy and the upstream.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				requireFetched(c, run, true)
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "install-transitive-dependencies",
			Category:    "install",
			Description: "Dependencies of a package are resolved and fetched through the proxy.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureTransitive)
				engine.RequireSuccess(c.T, run)
				requireFetched(c, run, true)
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "scoped-package",
			Category:    "install",
			Needs:       []engine.Capability{engine.CapScoped},
			Description: "A namespaced package installs through the proxy.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureScoped)
				engine.RequireSuccess(c.T, run)
				requireFetched(c, run, true)
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "metadata",
			Category:    "install",
			Needs:       []engine.Capability{engine.CapView},
			Description: "Reading package metadata fetches metadata only, never the artifact.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpView, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				res := artifactResource(run.Ref)
				engine.RequireProxyRequest(c.T, run, meta(c, res).Status(200))
				engine.RequireNoProxyRequest(c.T, run, artifact(c, res))
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(res))
				if !strings.Contains(run.Exec.Stdout, "1.0.0") {
					c.T.Errorf("metadata output lacks the version:\n%s", run.Describe())
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "multiple-packages",
			Category:    "install",
			Description: "Two independent installs in one project both go through the proxy.",
			Run: func(c *engine.Ctx) {
				a := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, a)
				b := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, b)
				requireFetched(c, b, true)
				engine.RequirePresence(c.T, c, a.Ref, engine.Intact)
				engine.RequirePresence(c.T, c, b.Ref, engine.Intact)
			},
		},
	}
}
