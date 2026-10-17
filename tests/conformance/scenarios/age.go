package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

var needsAge = []engine.Capability{engine.CapReleaseTime}

// minAge is the policy the age scenarios switch on: nothing published within
// the last week may be used.
var minAge = map[string]any{"min_age_days": 7}

func ageScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "min-age-off-by-default",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "With no policy set, a version published an hour ago installs.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureFresh)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "min-age-blocks-fresh-release",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "A version younger than the minimum age cannot be installed, and its bytes are never fetched from the upstream.",
			Run: func(c *engine.Ctx) {
				c.Settings(minAge)
				run := c.Run(engine.OpInstall, engine.FixtureFresh)
				engine.RequireFailure(c.T, run)
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(artifactResource(run.Ref)))
				engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
			},
		},
		{
			Name:        "min-age-refusal-response",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "Asking for a too-new artifact directly is refused with 451 and says how long the policy requires.",
			Run: func(c *engine.Ctx) {
				c.Settings(minAge)
				ref := c.Fixture(engine.FixtureFresh)
				run := require451(c, artifactResource(ref), "7 days")
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(artifactResource(ref)))
				requireBlockedEntry(c, ref.Name, "min_age", "active")
			},
		},
		{
			Name:        "min-age-allows-old-release",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "A version older than the minimum age installs normally while the policy is on.",
			Run: func(c *engine.Ctx) {
				c.Settings(minAge)
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "min-age-threshold",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "A three-day-old version is held back by a 7-day policy and released by a 2-day one.",
			Run: func(c *engine.Ctx) {
				c.Settings(minAge)
				blocked := c.Run(engine.OpInstall, engine.FixtureAged)
				engine.RequireFailure(c.T, blocked)

				c.Settings(map[string]any{"min_age_days": 2})
				c.FreshClient()
				allowed := c.Run(engine.OpInstall, engine.FixtureAged)
				engine.RequireSuccess(c.T, allowed)
				engine.RequirePresence(c.T, c, allowed.Ref, engine.Intact)
			},
		},
		{
			Name:     "min-age-too-new-latest-version",
			Category: "age",
			Profile:  "enterprise",
			Needs:    needsAge,
			Description: "When the newest version is too new, the package's listing still names it. Where the format can mark it with the reason " +
				"the client resolves the newest version that is old enough; elsewhere the client picks it and the download is refused with the reason.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureMultiVersion)
				older, newer := ref.At(ref.Releases[0]), ref.At(ref.Releases[1])

				baseline := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, baseline)
				engine.RequirePresence(c.T, c, newer, engine.Intact)

				c.Settings(minAge)
				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)

				listing := c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).Metadata, Body: true})
				engine.RequireHTTPStatus(c.T, listing, 200)
				for _, rel := range ref.Releases {
					engine.RequireBodyContains(c.T, listing, rel.Version)
				}

				if c.Adapter.Supports(engine.CapListingMarker) {
					// The version is marked deprecated or yanked with the reason, which
					// keeps a range on an old enough release.
					engine.RequireSuccess(c.T, run)
					engine.RequirePresence(c.T, c, older, engine.Intact)
					engine.RequireBodyContains(c.T, listing, "Access is denied")
					return
				}
				engine.RequireFailure(c.T, run)
				engine.RequireProxyRequest(c.T, run, artifact(c, artifactResource(newer)).Status(451))
				engine.RequirePresence(c.T, c, newer, engine.Absent)
				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, older))
				engine.RequirePresence(c.T, c, older, engine.Intact)
			},
		},
		{
			Name:        "min-age-applies-to-cached-artifacts",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "Tightening the policy takes effect on artifacts already in the cache.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureFresh)
				c.Settings(minAge)
				require451(c, artifactResource(ref), "7 days")
				run := c.Run(engine.OpInstall, engine.FixtureFresh)
				engine.RequireFailure(c.T, run)
			},
		},
		{
			Name:        "min-age-unknown-release-time",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "A version with no publication date is refused unless min_age_unknown_action is allow.",
			Run: func(c *engine.Ctx) {
				c.Settings(minAge)
				blocked := c.Run(engine.OpInstall, engine.FixtureNoReleaseTime)
				engine.RequireFailure(c.T, blocked)

				c.Settings(map[string]any{"min_age_unknown_action": "allow"})
				c.FreshClient()
				allowed := c.Run(engine.OpInstall, engine.FixtureNoReleaseTime)
				engine.RequireSuccess(c.T, allowed)
				engine.RequirePresence(c.T, c, allowed.Ref, engine.Intact)
			},
		},
		{
			Name:        "min-age-per-ecosystem-override",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "min_age_overrides sets a stricter minimum for one ecosystem than the tenant-wide default.",
			Run: func(c *engine.Ctx) {
				c.Settings(map[string]any{"min_age_days": 0, "min_age_overrides": map[string]any{ecosystem(c): 7}})
				run := c.Run(engine.OpInstall, engine.FixtureFresh)
				engine.RequireFailure(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
			},
		},
		{
			Name:        "min-age-exception",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "An exception scoped to the age gate lets one too-new package through; an exception for a different gate does not.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureFresh)
				c.Settings(minAge)

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "advisory"})
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "min_age"})
				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "min-age-enforced-in-direct-fetch-mode",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "Streaming straight from the upstream (fetch_mode=direct) does not let a too-new version past the age policy.",
			Run: func(c *engine.Ctx) {
				c.Settings(map[string]any{"min_age_days": 7, "fetch_mode": "direct"})
				ref := c.Fixture(engine.FixtureFresh)
				run := require451(c, artifactResource(ref), "7 days")
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(artifactResource(ref)))
			},
		},
		{
			Name:        "min-age-invalid-settings-rejected",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "Nonsensical age settings are refused when saved.",
			Run: func(c *engine.Ctx) {
				c.RequireSettingsRefused(map[string]any{"min_age_days": -1}, 422)
				c.RequireSettingsRefused(map[string]any{"min_age_unknown_action": "maybe"}, 422)
				c.RequireSettingsRefused(map[string]any{"min_age_security_fix_bypass": "sometimes"}, 422)
			},
		},
	}
}
