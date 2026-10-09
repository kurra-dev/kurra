package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

func securityScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "authenticated-install",
			Category:    "auth",
			Needs:       []engine.Capability{engine.CapAuth},
			Description: "A client with a valid token installs, and the token reaches only the proxy.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequireNoProxyRequest(c.T, run, trace.Req("/**").Status(401))
				engine.RequireNoCredentialLeak(c.T, c)
			},
		},
		{
			Name:     "basic-credentials-are-refused-cleanly",
			Category: "auth",
			Needs:    []engine.Capability{engine.CapAuth, engine.CapAuthBasic},
			Description: "kurra's npm routes take the token as a bearer credential only. A client configured with Basic credentials " +
				"(a _auth pair, or a username and password) is refused with 401, nothing reaches the upstream, and the encoded token goes nowhere else.",
			Run: func(c *engine.Ctx) {
				for _, style := range []engine.AuthStyle{engine.AuthBasicPair, engine.AuthBasicSplit} {
					c.UseAuthStyle(style)
					c.FreshClient()
					run := c.Run(engine.OpInstall, engine.FixtureSimple)
					engine.RequireFailure(c.T, run)
					engine.RequireProxyRequest(c.T, run, trace.Req("/**").Status(401))
					engine.RequireNoUpstreamRequest(c.T, run)
					engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
				}
			},
		},
		{
			Name:        "no-token",
			Category:    "auth",
			Needs:       []engine.Capability{engine.CapAuth},
			Description: "A client with no token is refused, and the refusal does not cause an upstream fetch.",
			Run: func(c *engine.Ctx) {
				c.Anonymous()
				c.FreshClient()
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireFailure(c.T, run)
				engine.RequireProxyRequest(c.T, run, trace.Req("/**").Status(401))
				engine.RequireNoUpstreamRequest(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
			},
		},
		{
			Name:        "invalid-token",
			Category:    "auth",
			Needs:       []engine.Capability{engine.CapAuth},
			Description: "A client with a made-up token is refused without reaching the upstream.",
			Run: func(c *engine.Ctx) {
				c.WithToken(forgedToken())
				c.FreshClient()
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireFailure(c.T, run)
				engine.RequireNoUpstreamRequest(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
			},
		},
		{
			Name:        "revoked-token",
			Category:    "auth",
			Needs:       []engine.Capability{engine.CapAuth},
			Description: "A token that worked and is then revoked stops working, even for cached content.",
			Run: func(c *engine.Ctx) {
				warm(c, engine.FixtureSimple)
				if err := c.Stack.RevokeToken(c.Ctx, c.Token); err != nil {
					c.T.Errorf("revoke token: %v", err)
					c.T.FailNow()
				}
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireFailure(c.T, run)
				engine.RequireNoProxyRequest(c.T, run, trace.Req("/**").Status(200))
			},
		},
		{
			Name:        "no-credential-leak",
			Category:    "security",
			Needs:       []engine.Capability{engine.CapAuth},
			Description: "A kurra token is never sent to the upstream, including across redirects and failures.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureTransitive)
				engine.RequireSuccess(c.T, run)
				engine.RequireNoCredentialLeak(c.T, c)
				for _, e := range run.Upstream {
					if _, sent := e.Headers["Authorization"]; sent {
						c.T.Errorf("proxy sent an Authorization header upstream: %s", e)
						c.T.FailNow()
					}
				}
			},
		},
		{
			Name:        "no-direct-internet-access",
			Category:    "security",
			Description: "Installing through the proxy never contacts a real registry hostname.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureTransitive)
				engine.RequireSuccess(c.T, run)
				engine.RequireNoDirectInternetAccess(c.T, c)
			},
		},
		{
			Name:        "canary-detects-bypass",
			Category:    "security",
			AllowDirect: true,
			Description: "Control: a client deliberately pointed at the real registry is cut off and caught by the canary, proving bypass detection works.",
			Run: func(c *engine.Ctx) {
				run := c.RunDirect(engine.OpView, engine.FixtureSimple)
				engine.RequireFailure(c.T, run)
				if len(run.Canary) == 0 {
					c.T.Errorf("client bypassed the proxy and the canary did not see it:\n%s", run.Describe())
					c.T.FailNow()
				}
				if len(run.Proxy) != 0 || len(run.Upstream) != 0 {
					c.T.Errorf("bypass attempt reached the proxy:\n%s", run.Describe())
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "tls-untrusted-ca",
			Category:    "security",
			Description: "A client that does not trust the proxy's certificate fails, sends nothing, and does not fall back to plain HTTP.",
			Run: func(c *engine.Ctx) {
				c.UntrustedCA()
				c.FreshClient()
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireFailure(c.T, run)
				engine.RequireNoProxyRequest(c.T, run, trace.Req("/**"))
				engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
			},
		},
	}
}
