package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

var needsAudit = []engine.Capability{engine.CapAudit}

// auditRequest matches the client's vulnerability query to the proxy.
func auditRequest(c *engine.Ctx) trace.Matcher {
	return trace.Req(c.Path("/-/npm/v1/security/**"))
}

func auditScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "audit-clean",
			Category:    "audit",
			Needs:       needsAudit,
			Description: "An audit of packages the upstream knows no vulnerabilities for succeeds, asking the proxy rather than the public registry.",
			Run: func(c *engine.Ctx) {
				engine.RequireSuccess(c.T, c.Run(engine.OpInstall, engine.FixtureSimple))
				audit := c.RunRef(engine.OpAudit, engine.Ref{})
				engine.RequireSuccess(c.T, audit)
				engine.RequireOutputContains(c.T, audit, "0 vulnerabilities")
				engine.RequireProxyRequest(c.T, audit, auditRequest(c).Status(200))
			},
		},
		{
			Name:        "audit-reports-the-upstreams-advisories",
			Category:    "audit",
			Needs:       needsAudit,
			Description: "An audit shows the advisories the upstream reports for what is installed, relayed through the proxy.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Advisories(advisoryFor(ref.Name, 1001, "high"))
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))

				audit := c.RunRef(engine.OpAudit, engine.Ref{})
				engine.RequireFailure(c.T, audit) // npm audit exits non-zero when it finds any
				engine.RequireOutputContains(c.T, audit, ref.Name)
				engine.RequireOutputContains(c.T, audit, "high")
				engine.RequireProxyRequest(c.T, audit, auditRequest(c).Status(200))
				engine.RequireUpstreamRequest(c.T, audit, trace.Req("/-/npm/v1/security/**"))
			},
		},
		{
			Name:        "audit-failure-is-not-a-clean-bill",
			Category:    "audit",
			Needs:       needsAudit,
			Description: "When the advisory source is down, an audit does not report the packages as free of vulnerabilities.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				c.Fault(fixture.Rule{Path: "/-/npm/v1/security/**", Fault: "status:503"})

				audit := c.RunRef(engine.OpAudit, engine.Ref{})
				if audit.Exec.ExitCode == 0 && containsFold(audit.Exec.Stdout, "found 0 vulnerabilities") {
					c.T.Errorf("an audit that could not reach its source reported no vulnerabilities:\n%s", audit.Describe())
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "registry-ping",
			Category:    "audit",
			Needs:       []engine.Capability{engine.CapPing},
			Description: "The client's connectivity check is answered by the proxy.",
			Run: func(c *engine.Ctx) {
				ping := c.RunRef(engine.OpPing, engine.Ref{})
				engine.RequireSuccess(c.T, ping)
				engine.RequireProxyRequest(c.T, ping, trace.GET(c.Path("/-/ping")).Status(200))
			},
		},
	}
}
