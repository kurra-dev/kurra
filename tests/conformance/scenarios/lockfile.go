package scenarios

import (
	"strings"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

var needsLockfile = []engine.Capability{engine.CapLockfile}

// proxyBase is the URL clients use for the scenario's registry, no trailing
// slash.
func proxyBase(c *engine.Ctx) string {
	return c.URLFor(c.Registry.Slug, "")
}

func lockfileScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "lockfile-install",
			Category:    "lockfile",
			Needs:       needsLockfile,
			Description: "A clean machine installs exactly what a lockfile names, fetching every artifact through the proxy.",
			Run: func(c *engine.Ctx) {
				first := c.Run(engine.OpInstall, engine.FixtureTransitive)
				engine.RequireSuccess(c.T, first)

				c.FreshClientKeepingProject()
				ci := c.Run(engine.OpCI, engine.FixtureTransitive)
				engine.RequireSuccess(c.T, ci)
				for _, r := range first.Ref.Resources {
					engine.RequireProxyRequest(c.T, ci, artifact(c, r).Status(200))
				}
				engine.RequirePresence(c.T, c, first.Ref, engine.Intact)
			},
		},
		{
			Name:        "lockfile-urls-name-the-proxy",
			Category:    "lockfile",
			Needs:       []engine.Capability{engine.CapLockfile, engine.CapLockfileURLs},
			Description: "The lockfile a client writes records download URLs on the proxy, never the upstream's own address.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureTransitive)
				engine.RequireSuccess(c.T, run)
				lock := c.ClientFile(c.Adapter.ProjectFiles()[1])
				if !strings.Contains(lock, proxyBase(c)) {
					c.T.Errorf("the lockfile does not record URLs on the proxy (%s):\n%.600s", proxyBase(c), lock)
					c.T.FailNow()
				}
				for _, leaked := range append([]string{"fixture"}, c.Adapter.DirectHosts()...) {
					if strings.Contains(lock, leaked) {
						c.T.Errorf("the lockfile records the upstream address %q:\n%.600s", leaked, lock)
						c.T.FailNow()
					}
				}
			},
		},
		{
			Name:        "lockfile-with-public-registry-urls-stays-on-the-proxy",
			Category:    "lockfile",
			Needs:       []engine.Capability{engine.CapLockfile, engine.CapLockfileRepoint},
			Description: "A lockfile written against the public registry still installs through the proxy: the client does not follow its URLs to the Internet.",
			Run: func(c *engine.Ctx) {
				first := c.Run(engine.OpInstall, engine.FixtureTransitive)
				engine.RequireSuccess(c.T, first)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpRepointLockfile, engine.Ref{}))
				if lock := c.ClientFile(c.Adapter.ProjectFiles()[1]); !strings.Contains(lock, c.Adapter.DirectHosts()[0]) {
					c.T.Errorf("setup: the lockfile was not repointed at the public registry:\n%.600s", lock)
					c.T.FailNow()
				}

				c.FreshClientKeepingProject()
				ci := c.Run(engine.OpCI, engine.FixtureTransitive)
				engine.RequireSuccess(c.T, ci)
				for _, r := range first.Ref.Resources {
					engine.RequireProxyRequest(c.T, ci, artifact(c, r).Status(200))
				}
				engine.RequirePresence(c.T, c, first.Ref, engine.Intact)
			},
		},
	}
}
