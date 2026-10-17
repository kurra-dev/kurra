package scenarios

import (
	"strings"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

var needsLookalikes = []engine.Capability{engine.CapTyposquat}

// securityWarning is the header kurra adds to a response it let through but
// thinks suspicious.
const securityWarning = "X-Kurra-Security-Warning"

func typosquatScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "typosquat-blocks-close-lookalike",
			Category:    "reputation",
			Profile:     "enterprise",
			Needs:       needsLookalikes,
			Description: "A name one edit from a very popular package is refused outright, before anything is fetched from the upstream.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureLookalike)
				res := artifactResource(ref)

				listing := c.HTTP(engine.HTTPRequest{Path: judged(c, res), Body: true})
				engine.RequireHTTPStatus(c.T, listing, 403)
				engine.RequireBodyContains(c.T, listing, "popular package")
				engine.RequireNoUpstreamRequest(c.T, listing)

				tarball := c.HTTP(engine.HTTPRequest{Path: res.Artifact, Body: true})
				engine.RequireHTTPStatus(c.T, tarball, 403)
				engine.RequireNoUpstreamRequest(c.T, tarball)

				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
		{
			Name:        "typosquat-warns-near-lookalike",
			Category:    "reputation",
			Profile:     "enterprise",
			Needs:       needsLookalikes,
			Description: "A name two edits from a popular package is served, with a security warning header explaining why it looks suspicious.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureNearLookalike)
				listing := c.HTTP(engine.HTTPRequest{Path: judged(c, artifactResource(ref)), Body: true})
				engine.RequireHTTPStatus(c.T, listing, 200)
				if w := listing.HTTP.Header(securityWarning); !strings.Contains(w, "popular package") {
					c.T.Errorf("%s = %q, want a reason naming the popular package", securityWarning, w)
					c.T.FailNow()
				}

				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "typosquat-ignores-unrelated-names",
			Category:    "reputation",
			Profile:     "enterprise",
			Needs:       needsLookalikes,
			Description: "A name that merely shares a prefix with a popular package is served with no warning.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureUnrelatedName)
				listing := c.HTTP(engine.HTTPRequest{Path: judged(c, artifactResource(ref)), Body: true})
				engine.RequireHTTPStatus(c.T, listing, 200)
				engine.RequireHeader(c.T, listing, securityWarning, "")
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "typosquat-exception",
			Category:    "reputation",
			Profile:     "enterprise",
			Needs:       needsLookalikes,
			Description: "A reputation exception lets one flagged name through; an exception for a different gate does not.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureLookalike)
				res := artifactResource(ref)
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: judged(c, res)}), 403)

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "min_age"})
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: judged(c, res)}), 403)

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "reputation"})
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: judged(c, res)}), 200)
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
	}
}
