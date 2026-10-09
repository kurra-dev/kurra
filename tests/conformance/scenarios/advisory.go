package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
)

// advisoryPolicy is the advisory-blocking configuration the scenarios start
// from: block high and critical findings, checking before a version is first
// cached.
func advisoryPolicy(extra map[string]any) map[string]any {
	s := map[string]any{
		"advisory_block_enabled":    true,
		"advisory_block_severity":   "high",
		"advisory_block_first_pull": true,
	}
	for k, v := range extra {
		s[k] = v
	}
	return s
}

// advisoryFor reports one advisory of the given severity against a package.
func advisoryFor(name string, id int, severity string) map[string][]fixture.Advisory {
	return map[string][]fixture.Advisory{name: {{
		ID: id, Title: "conformance advisory", Severity: severity,
		URL: "https://advisories.example/" + name, VulnerableVersions: ">=0.0.0",
	}}}
}

// advisoryScenario builds a scenario that serves one advisory for the simple
// package, applies settings, and runs check.
func advisoryScenario(name, description string, severity string, settings map[string]any, check func(c *engine.Ctx, ref engine.Ref)) *engine.Scenario {
	return &engine.Scenario{
		Name:        name,
		Category:    "advisory",
		Profile:     "enterprise-public",
		Description: description,
		Run: func(c *engine.Ctx) {
			ref := c.Fixture(engine.FixtureSimple)
			c.Advisories(advisoryFor(ref.Name, 1001, severity))
			c.Settings(settings)
			check(c, ref)
		},
	}
}

func advisoryScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		advisoryScenario("advisory-blocks-vulnerable-version",
			"A version with a high-severity advisory is refused before it is first cached, and its bytes are never fetched.",
			"high", advisoryPolicy(nil),
			func(c *engine.Ctx, ref engine.Ref) {
				res := artifactResource(ref)
				run := require451(c, res, "")
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(res))
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
				entry := requireBlockedEntry(c, ref.Name, "advisory", "active")
				if len(entry.ReferenceIDs) == 0 {
					c.T.Errorf("the blocked-packages entry does not name the advisory: %+v", entry)
					c.T.FailNow()
				}
			}),
		advisoryScenario("advisory-below-threshold-allowed",
			"An advisory less severe than the configured threshold does not block.",
			"moderate", advisoryPolicy(nil),
			func(c *engine.Ctx, ref engine.Ref) {
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			}),
		advisoryScenario("advisory-threshold-critical",
			"Raising the threshold to critical lets a high-severity finding through.",
			"high", advisoryPolicy(map[string]any{"advisory_block_severity": "critical"}),
			func(c *engine.Ctx, ref engine.Ref) {
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			}),
		advisoryScenario("advisory-threshold-low-blocks-moderate",
			"Lowering the threshold to low makes a moderate finding block.",
			"moderate", advisoryPolicy(map[string]any{"advisory_block_severity": "low"}),
			func(c *engine.Ctx, ref engine.Ref) {
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			}),
		advisoryScenario("advisory-blocking-disabled",
			"With advisory blocking off, a critical advisory does not stop the install.",
			"critical", advisoryPolicy(map[string]any{"advisory_block_enabled": false}),
			func(c *engine.Ctx, ref engine.Ref) {
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			}),
		advisoryScenario("advisory-first-pull-check-off",
			"Without first-pull checking, a vulnerable version is not refused on its first download.",
			"critical", advisoryPolicy(map[string]any{"advisory_block_first_pull": false}),
			func(c *engine.Ctx, ref engine.Ref) {
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			}),
		advisoryScenario("advisory-exception-by-id",
			"An exception naming the advisory lets a download through; one naming a different advisory does not.",
			"critical", advisoryPolicy(nil),
			func(c *engine.Ctx, ref engine.Ref) {
				res := artifactResource(ref)
				require451(c, res, "")

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "advisory", AcceptedAdvisoryIDs: []string{"9999"}})
				require451(c, res, "")

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "advisory", AcceptedAdvisoryIDs: []string{"1001"}})
				allowed := c.HTTP(engine.HTTPRequest{Path: res.Artifact})
				engine.RequireHTTPStatus(c.T, allowed, 200)
			}),
		advisoryScenario("advisory-exception-then-install",
			"After an exception is granted for a package that was refused, a client resolving it through the package listing can install it.",
			"critical", advisoryPolicy(nil),
			func(c *engine.Ctx, ref engine.Ref) {
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "advisory", AcceptedAdvisoryIDs: []string{"1001"}})
				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			}),
		advisoryScenario("advisory-exception-after-a-wrong-one-then-install",
			"Granting the right exception after an exception for a different advisory still lets a client resolving through the package listing install.",
			"critical", advisoryPolicy(nil),
			func(c *engine.Ctx, ref engine.Ref) {
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				logIndex(c, ref.Name, "after the first refusal")

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "advisory", AcceptedAdvisoryIDs: []string{"9999"}})
				logIndex(c, ref.Name, "after the wrong-id exception")
				c.FreshClient()
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				logIndex(c, ref.Name, "after the second refusal")

				setGovernance(c, governanceEntry{Name: ref.Name, Decision: "allow", Scope: "advisory", AcceptedAdvisoryIDs: []string{"1001"}})
				logIndex(c, ref.Name, "after the right-id exception")
				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			}),
		advisoryScenario("advisory-only-affects-the-named-package",
			"An advisory against one package leaves others untouched.",
			"critical", advisoryPolicy(nil),
			func(c *engine.Ctx, ref engine.Ref) {
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				c.FreshClient()
				other := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, other)
				engine.RequirePresence(c.T, c, other.Ref, engine.Intact)
			}),
		advisoryScenario("advisory-lookup-failure-fails-open",
			"If the advisory source is down, the install proceeds by default.",
			"critical", advisoryPolicy(nil),
			func(c *engine.Ctx, ref engine.Ref) {
				c.Fault(fixture.Rule{Path: "/-/npm/v1/security/advisories/bulk", Fault: "status:503"})
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			}),
		advisoryScenario("advisory-lookup-failure-fails-closed",
			"With advisory_fail_closed, an unreachable advisory source blocks the install.",
			"critical", advisoryPolicy(map[string]any{"advisory_fail_closed": true}),
			func(c *engine.Ctx, ref engine.Ref) {
				c.Fault(fixture.Rule{Path: "/-/npm/v1/security/advisories/bulk", Fault: "status:503"})
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			}),
		advisoryScenario("advisory-blocks-in-direct-fetch-mode",
			"Streaming straight from the upstream (fetch_mode=direct) does not let a vulnerable version past advisory blocking.",
			"critical", advisoryPolicy(map[string]any{"fetch_mode": "direct"}),
			func(c *engine.Ctx, ref engine.Ref) {
				res := artifactResource(ref)
				run := require451(c, res, "")
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(res))
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
			}),
		advisoryScenario("advisory-settings-validated",
			"An unknown advisory severity is refused when saved.",
			"high", advisoryPolicy(nil),
			func(c *engine.Ctx, _ engine.Ref) {
				c.RequireSettingsRefused(map[string]any{"advisory_block_severity": "catastrophic"}, 422)
			}),
	}
}
