package scenarios

import (
	"context"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

func governanceScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "governance-block-version",
			Category:    "governance",
			Profile:     "enterprise",
			Description: "A manually blocked version is refused with 451, is not fetched from the upstream, and shows in the blocked-packages index.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				res := artifactResource(ref)
				setGovernance(c, governanceEntry{Name: ref.Name, Version: ref.Version, Decision: "block", Reason: "conformance block"})

				run := require451(c, res, "blocked by kurra policy")
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(res))
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
				requireBlockedEntry(c, ref.Name, "governance", "active")
			},
		},
		{
			Name:     "governance-block-keeps-the-version-listed",
			Category: "governance",
			Profile:  "enterprise",
			Needs:    needsAge, // a package that has versions to list
			Description: "Blocking a package's newest version: the client to resolve it is refused, " +
				"and the package's listing still names the version, so the refusal and its reason are what a client sees.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureMultiVersion)
				newer := ref.At(ref.Releases[1])
				setGovernance(c, governanceEntry{Name: ref.Name, Version: ref.Releases[1].Version, Decision: "block"})

				first := c.RunRef(engine.OpInstall, ref)
				engine.RequireFailure(c.T, first)
				engine.RequireProxyRequest(c.T, first, artifact(c, newer.Resources[0]).Status(451))

				listing := c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).Metadata, Body: true})
				engine.RequireHTTPStatus(c.T, listing, 200)
				for _, rel := range ref.Releases {
					engine.RequireBodyContains(c.T, listing, rel.Version)
				}
				if c.Spec.Ecosystem == "npm" {
					// npm marks the version deprecated with the refusal, which keeps ranges
					// on an allowed release while an exact pin reaches the download.
					engine.RequireBodyContains(c.T, listing, `"deprecated":"Access is denied`)
				}
			},
		},
		{
			Name:        "governance-block-all-versions",
			Category:    "governance",
			Profile:     "enterprise",
			Needs:       needsAge, // a package that has versions to refuse
			Description: "A block with no version refuses every version of the package.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureMultiVersion)
				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "block"})
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				for _, rel := range ref.Releases {
					require451(c, engine.Resource{Artifact: rel.Artifact}, "")
				}
			},
		},
		{
			Name:        "governance-release-version",
			Category:    "governance",
			Profile:     "enterprise",
			Description: "Clearing a block on one version takes effect at once: the version that was refused installs.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				setGovernance(c, governanceEntry{Name: ref.Name, Version: ref.Version, Decision: "block"})
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				requireBlockedEntry(c, ref.Name, "governance", "active")

				clearGovernance(c, ref.Name, ref.Version)
				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "governance-release-whole-package",
			Category:    "governance",
			Profile:     "enterprise",
			Description: "Clearing a whole-package block takes effect at once, and the blocked-packages index stops listing the package as active.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "block"})
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				requireBlockedEntry(c, ref.Name, "governance", "active")

				clearGovernance(c, ref.Name, "")
				for _, e := range blockedEntries(c, ref.Name) {
					c.T.Logf("index after release: %+v", e)
				}
				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
				for _, e := range blockedEntries(c, ref.Name) {
					if e.Status == "active" {
						c.T.Errorf("the index still lists %s as actively blocked after the block was cleared: %+v", ref.Name, e)
						c.T.FailNow()
					}
				}
			},
		},
		{
			Name:        "governance-block-applies-to-cached-artifacts",
			Category:    "governance",
			Profile:     "enterprise",
			Description: "Blocking an artifact that is already cached stops it being served.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "block"})
				run := require451(c, artifactResource(ref), "")
				if c.Adapter.Supports(engine.CapVersionFromMetadata) {
					// The version is read from the metadata, which may be revalidated;
					// the file itself must not be fetched again.
					engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(artifactResource(ref)))
				} else {
					engine.RequireNoUpstreamRequest(c.T, run)
				}
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "governance-block-reaches-dependants",
			Category:    "governance",
			Profile:     "enterprise",
			Description: "Blocking a dependency stops its dependants installing, while unrelated packages are unaffected.",
			Run: func(c *engine.Ctx) {
				dep := c.Fixture(engine.FixtureSimple)
				setGovernance(c, governanceEntry{Name: dep.Name, Decision: "block"})

				engine.RequireFailure(c.T, c.Run(engine.OpInstall, engine.FixtureTransitive))
				c.FreshClient()
				other := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, other)
				engine.RequirePresence(c.T, c, other.Ref, engine.Intact)
			},
		},
		{
			Name:        "governance-block-expires",
			Category:    "governance",
			Profile:     "enterprise",
			Needs:       needsAge, // an exception to the minimum release age
			Serial:      true,
			Description: "An exception with an expiry stops applying once it has passed.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureFresh)
				res := artifactResource(ref)
				c.Settings(minAge)

				// Long enough for the slowest client to finish its install.
				until := time.Now().Add(20 * time.Second).UTC().Format(time.RFC3339)
				c.Admin("POST", "/artifacts/governance", map[string]any{
					"ecosystem": ecosystem(c), "name": ref.Name, "decision": "allow", "scope": "min_age",
					"reason": "short-lived exception", "expires_at": until,
				}, nil)
				c.Cleanup(func(ctx context.Context) error {
					_, err := c.Stack.Admin(ctx, "DELETE", governancePath(c, ref.Name, ""), nil, nil)
					return err
				})

				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))

				c.Sleep(22 * time.Second)
				require451(c, res, "7 days")
			},
		},
		{
			Name:        "governance-block-enforced-with-stored-direct-fetch-mode",
			Category:    "governance",
			Profile:     "enterprise",
			Description: "A tenant whose fetch_mode still says the retired direct is served by the fill, so a manually blocked package is refused before its bytes are fetched.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Settings(map[string]any{"fetch_mode": "direct"})
				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "block"})
				run := require451(c, artifactResource(ref), "")
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(artifactResource(ref)))
			},
		},
		{
			Name:        "governance-invalid-entries-rejected",
			Category:    "governance",
			Profile:     "enterprise",
			Description: "Malformed governance entries are refused rather than stored.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
				for name, body := range map[string]map[string]any{
					"unknown decision": {"ecosystem": ecosystem(c), "name": ref.Name, "decision": "maybe"},
					"unknown scope":    {"ecosystem": ecosystem(c), "name": ref.Name, "decision": "allow", "scope": "vibes"},
					"expiry in past":   {"ecosystem": ecosystem(c), "name": ref.Name, "decision": "allow", "expires_at": past},
					"no name":          {"ecosystem": ecosystem(c), "decision": "block"},
				} {
					status, err := c.AdminStatus("POST", "/artifacts/governance", body, nil)
					if err == nil || (status != 400 && status != 422) {
						c.T.Errorf("%s: POST = %d (%v), want a 4xx refusal", name, status, err)
						c.T.FailNow()
					}
				}
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
			},
		},
	}
}
