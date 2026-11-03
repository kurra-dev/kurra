package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

var (
	needsAge = []engine.Capability{engine.CapReleaseTime}
	// needsFirstSeen is for the ecosystems whose release dates the publisher
	// states, which kurra also counts from when the registry first saw them.
	needsFirstSeen = []engine.Capability{engine.CapReleaseTime, engine.CapPublisherReleaseTime}
)

// minAge is the policy the age scenarios switch on: nothing published within
// the last week may be used.
var minAge = map[string]any{"min_age_days": 7}

// firstSeenOff is the organization setting that leaves the upstream's own
// release date to decide while first-seen times are still recorded.
var firstSeenOff = map[string]any{"min_age_first_seen": "off"}

// withoutFirstSeen adds the setting that turns the first-seen floor off to an
// organization patch, for an adapter whose release dates are floored. A
// scenario about the upstream's own date would otherwise find every version
// on a fresh mirror held for its first week.
func withoutFirstSeen(c *engine.Ctx, set map[string]any) map[string]any {
	if !c.Adapter.Supports(engine.CapPublisherReleaseTime) {
		return set
	}
	out := map[string]any{}
	for k, v := range set {
		out[k] = v
	}
	for k, v := range firstSeenOff {
		out[k] = v
	}
	return out
}

// ageFloorOff turns the first-seen floor off for the scenario, where the
// adapter has one.
func ageFloorOff(c *engine.Ctx) {
	c.T.Helper()
	if !c.Adapter.Supports(engine.CapPublisherReleaseTime) {
		return
	}
	patchOrgSettings(c, firstSeenOff)
}

// patchOrgSettings sets organization settings for the scenario.
func patchOrgSettings(c *engine.Ctx, set map[string]any) {
	c.T.Helper()
	if err := c.Stack.PatchOrgSettings(c.Ctx, set); err != nil {
		c.T.Errorf("set the organization's settings %v: %v", set, err)
		c.T.FailNow()
	}
}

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
			Description: "A version older than the minimum age installs normally while the policy is on. Where the registry's dates are the publisher's, the organization's first-seen floor is off.",
			Run: func(c *engine.Ctx) {
				ageFloorOff(c)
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
			Description: "A three-day-old version is held back by a 7-day policy and released by a 2-day one. Where the registry's dates are the publisher's, the organization's first-seen floor is off.",
			Run: func(c *engine.Ctx) {
				ageFloorOff(c)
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
				ageFloorOff(c)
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
			Name:        "min-age-enforced-with-stored-direct-fetch-mode",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "A tenant whose fetch_mode still says the retired direct is served by the fill, so a too-new version is refused by the age policy before its bytes are fetched.",
			Run: func(c *engine.Ctx) {
				c.Settings(map[string]any{"min_age_days": 7, "fetch_mode": "direct"})
				ref := c.Fixture(engine.FixtureFresh)
				run := require451(c, artifactResource(ref), "7 days")
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(artifactResource(ref)))
			},
		},
		{
			Name:        "min-age-first-seen-holds-an-old-release",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsFirstSeen,
			Description: "Where the publisher states the release date, a version the registry has not served before is held for the minimum age however old the upstream says it is, and its bytes are never fetched.",
			Run: func(c *engine.Ctx) {
				c.Settings(minAge)
				ref := c.Fixture(engine.FixtureSimple)
				run := require451(c, artifactResource(ref), "first seen here")
				engine.RequireBodyContains(c.T, run, "policy requires 7 days")
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(artifactResource(ref)))

				c.FreshClient()
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
		{
			Name:        "min-age-first-seen-observe-mode",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsFirstSeen,
			Description: "With min_age_first_seen off the upstream's date alone decides but first-seen times are still recorded: turning it back on holds a version already installed, for the minimum age counted from its first use.",
			Run: func(c *engine.Ctx) {
				ageFloorOff(c)
				c.Settings(minAge)
				ref := c.Fixture(engine.FixtureSimple)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))

				patchOrgSettings(c, map[string]any{"min_age_first_seen": "enforce"})
				c.FreshClient()
				require451(c, artifactResource(ref), "first seen here")
			},
		},
		{
			Name:        "min-age-tenant-cannot-turn-off-first-seen",
			Category:    "age",
			Profile:     "enterprise",
			Needs:       needsAge,
			Description: "min_age_first_seen is an organization setting: a tenant that sets it is refused with a 422.",
			Run: func(c *engine.Ctx) {
				c.RequireSettingsRefused(map[string]any{"min_age_first_seen": "off"}, 422)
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
