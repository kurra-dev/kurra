package scenarios

import (
	"context"
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

func settingsScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "ecosystem-disabled",
			Category:    "settings",
			Description: "Disabling an ecosystem for the tenant stops its artifacts being served, and re-enabling restores them.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				c.Settings(map[string]any{"disabled_ecosystems": []string{ecosystem(c)}})
				run := c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).Artifact, Body: true})
				engine.RequireHTTPStatus(c.T, run, 403)
				engine.RequireBodyContains(c.T, run, "disabled")
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(artifactResource(ref)))
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))

				c.Settings(map[string]any{"disabled_ecosystems": []string{}})
				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "token-limited-to-its-registry",
			Category:    "settings",
			Needs:       []engine.Capability{engine.CapAuth},
			Description: "A token scoped to one registry cannot read another registry in the same tenant.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				_, perm := c.Adapter.Mirror()
				other, err := c.Stack.CreateMirror(c.Ctx, ecosystem(c), "other-"+c.Tag(), c.UpstreamURL(), engine.MirrorSettingsOf(c.Adapter))
				if err != nil {
					c.T.Errorf("create second registry: %v", err)
					c.T.FailNow()
				}
				otherURL := c.URLFor(other.Slug, artifactResource(ref).Metadata)

				own := c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).Metadata})
				engine.RequireHTTPStatus(c.T, own, 200)
				foreign := c.HTTP(engine.HTTPRequest{URL: otherURL, SendToken: true})
				if s := foreign.HTTP.Status; s != 404 && s != 403 {
					c.T.Errorf("the token read another registry: status %d\n%s", s, foreign.Describe())
					c.T.FailNow()
				}
				engine.RequireNoUpstreamRequest(c.T, foreign)

				broad, err := c.Stack.CreateToken(c.Ctx, "both", stack.TokenSpec{Permissions: []string{perm}})
				if err != nil {
					c.T.Errorf("create tenant-wide token: %v", err)
					c.T.FailNow()
				}
				c.WithToken(broad)
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{URL: otherURL, SendToken: true}), 200)
			},
		},
		{
			Name:        "token-without-pull-permission",
			Category:    "settings",
			Needs:       []engine.Capability{engine.CapAuth},
			Description: "A token that lacks the ecosystem's pull permission is refused with 403, not 401.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				// Some other ecosystem's pull permission: not this one's.
				_, mine := c.Adapter.Mirror()
				other := perm.PyPIPull
				if other == mine {
					other = perm.NPMPull
				}
				wrong, err := c.Stack.CreateToken(c.Ctx, "wrong-permission", stack.TokenSpec{Permissions: []string{other}})
				if err != nil {
					c.T.Errorf("create token: %v", err)
					c.T.FailNow()
				}
				c.WithToken(wrong)
				c.FreshClient()
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).Metadata}), 403)
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireFailure(c.T, run)
				engine.RequireNoUpstreamRequest(c.T, run)
			},
		},
		{
			Name:        "registry-soft-delete-and-restore",
			Category:    "settings",
			Description: "A deleted registry stops answering at once; restoring it brings back its cached content with no upstream fetch.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				res := artifactResource(ref)

				c.Admin("DELETE", "/registries/"+c.Registry.ID, nil, nil)
				gone := c.HTTP(engine.HTTPRequest{Path: res.Metadata, Body: true})
				engine.RequireHTTPStatus(c.T, gone, 404)
				engine.RequireNoUpstreamRequest(c.T, gone)
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))

				c.Admin("POST", "/registries/"+c.Registry.ID+"/restore", nil, nil)
				c.FreshClient()
				back := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, back)
				engine.RequireCacheHit(c.T, back, artifact(c, res))
				engine.RequireNoUpstreamRequest(c.T, back, upstreamArtifact(res))
			},
		},
		{
			Name:        "fetch-mode-direct-is-the-fill",
			Category:    "settings",
			Serial:      true,
			Description: "The retired fetch_mode=direct is still accepted and means cache_first: clients missing the same artifact at once trigger one upstream download, and it is stored before it is served.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureLarge)
				res := artifactResource(ref)
				c.Settings(map[string]any{"fetch_mode": "direct"})
				c.Fault(fixture.Rule{Path: res.UpstreamPath(), Fault: "slow", Delay: 3 * time.Second})

				run := c.RunMany(4, engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, run)
				for i, e := range run.Execs {
					if e.ExitCode != 0 {
						c.T.Errorf("client %d failed: %s", i+1, e.Output())
						c.T.FailNow()
					}
				}
				engine.RequireUpstreamCount(c.T, run, upstreamArtifact(res), 1)

				// Stored before it was served, so the next client is a hit at once.
				c.Fault()
				c.FreshClient()
				again := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, again)
				engine.RequireCacheHit(c.T, again, artifact(c, res))
				engine.RequireNoUpstreamRequest(c.T, again, upstreamArtifact(res))
			},
		},
		{
			Name:        "fetch-mode-override-direct-is-the-fill",
			Category:    "settings",
			Needs:       []engine.Capability{engine.CapIntegrity},
			Description: "A fetch_mode_overrides entry of the retired direct is accepted and means cache_first: an artifact that fails its digest is refused before any of it is sent, and nothing is stored.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				res := artifactResource(ref)
				c.Settings(map[string]any{"fetch_mode": "cache_first", "fetch_mode_overrides": map[string]any{ecosystem(c): "direct"}})
				c.Fault(fixture.Rule{Path: res.UpstreamPath(), Fault: "corrupt"})
				refused := c.HTTP(engine.HTTPRequest{Path: res.Artifact, Body: true})
				engine.RequireHTTPStatus(c.T, refused, 502)
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)

				c.Fault()
				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequireCacheMiss(c.T, run, artifact(c, res))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "fetch-mode-org-pin-direct-is-the-fill",
			Category:    "settings",
			Description: "An organization's fetch_mode of the retired direct still pins its tenants, whose own overrides drop out, and means cache_first: the first download is stored before it is served.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				res := artifactResource(ref)
				patchOrgSettings(c, map[string]any{"fetch_mode": "direct"})
				c.Settings(map[string]any{"fetch_mode_overrides": map[string]any{ecosystem(c): "cache_first"}})
				first := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, first)
				engine.RequireCacheMiss(c.T, first, artifact(c, res))

				c.FreshClient()
				second := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, second)
				engine.RequireCacheHit(c.T, second, artifact(c, res))
				engine.RequireNoUpstreamRequest(c.T, second, upstreamArtifact(res))
			},
		},
		{
			Name:        "upstream-throttle-backs-off",
			Category:    "settings",
			Description: "When the upstream rate-limits kurra it is left alone for the window it asked for: the client sees 429 with Retry-After, and further requests do not reach the upstream.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				res := artifactResource(ref)
				c.Fault(fixture.Rule{Path: res.UpstreamPath(), Fault: "status:429", Delay: 120 * time.Second})

				want := 429
				if c.Adapter.Supports(engine.CapThrottleAs503) {
					want = 503
				}
				first := c.HTTP(engine.HTTPRequest{Path: res.Artifact, Body: true})
				engine.RequireHTTPStatus(c.T, first, want)
				if first.HTTP.Header("Retry-After") == "" {
					c.T.Errorf("%d without Retry-After:\n%s", want, first.Describe())
					c.T.FailNow()
				}
				engine.RequireUpstreamRequest(c.T, first, upstreamArtifact(res))

				again := c.HTTP(engine.HTTPRequest{Path: res.Artifact})
				engine.RequireHTTPStatus(c.T, again, want)
				engine.RequireNoUpstreamRequest(c.T, again, upstreamArtifact(res))
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "tenant-rate-limit",
			Category:    "settings",
			Description: "A tenant's request-rate limit answers a burst with 429 and Retry-After, never touching the upstream for the refused requests, and requests succeed again once the window has passed.",
			Run: func(c *engine.Ctx) {
				res := artifactResource(c.Fixture(engine.FixtureSimple))
				c.Settings(map[string]any{"rate_limit_rps": 1, "rate_limit_burst": 3})

				const n = 15
				answers, burst := c.HTTPBurst(n, engine.HTTPRequest{Path: res.Metadata})
				if len(answers) != n {
					c.T.Errorf("the burst returned %d answers, want %d:\n%s", len(answers), n, burst.Describe())
					c.T.FailNow()
				}
				ok, limited := 0, 0
				for _, a := range answers {
					switch a.Status {
					case 200:
						ok++
					case 429:
						limited++
						if a.RetryAfter == "" {
							c.T.Errorf("a 429 without Retry-After:\n%s", burst.Describe())
							c.T.FailNow()
						}
					default:
						c.T.Errorf("unexpected status %d in the burst:\n%s", a.Status, burst.Describe())
						c.T.FailNow()
					}
				}
				if answers[0].Status != 200 || limited == 0 || ok > 6 {
					c.T.Errorf("a burst of %d against a limit of 1/s (burst 3) got %d ok and %d limited; want the first served and the rest mostly refused",
						n, ok, limited)
					c.T.FailNow()
				}
				if got := len(trace.Find(burst.Upstream, upstreamMeta(res))); got > ok {
					c.T.Errorf("the upstream saw %d metadata requests for %d served: refused requests must not reach it", got, ok)
					c.T.FailNow()
				}

				c.Sleep(4 * time.Second)
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: res.Metadata}), 200)
			},
		},
		{
			Name:        "concurrent-misses-fetch-upstream-once",
			Category:    "settings",
			Serial:      true,
			Description: "Clients requesting the same uncached artifact at the same moment trigger one upstream download between them.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureLarge)
				res := artifactResource(ref)
				c.Fault(fixture.Rule{Path: res.UpstreamPath(), Fault: "slow", Delay: 3 * time.Second})

				run := c.RunMany(4, engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, run)
				for i, e := range run.Execs {
					if e.ExitCode != 0 {
						c.T.Errorf("client %d failed: %s", i+1, e.Output())
						c.T.FailNow()
					}
				}
				engine.RequireUpstreamCount(c.T, run, upstreamArtifact(res), 1)
			},
		},
		{
			Name:        "upstream-credential",
			Category:    "settings",
			Description: "kurra presents its stored credential to an upstream that requires one; the client never sees it, and a wrong credential fails cleanly.",
			Run: func(c *engine.Ctx) {
				const secret = "conformance-upstream-secret"
				ref := c.Fixture(engine.FixtureSimple)
				c.RequireUpstreamAuth(secret)
				c.WatchOutsideUpstream(secret)

				anonymous := c.RunRef(engine.OpInstall, ref)
				engine.RequireFailure(c.T, anonymous)
				engine.RequireNoProxyRequest(c.T, anonymous, meta(c, artifactResource(ref)).Status(200))
				// The refusal comes on whichever request the client's first fetch
				// makes: the package's metadata, or the registry's configuration.
				engine.RequireUpstreamRequest(c.T, anonymous, trace.GET("/**").Status(401))

				credID := upstreamCredential(c, secret)
				c.PatchRegistry(map[string]any{"upstream_credential_id": credID})
				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)

				c.Admin("PATCH", "/upstream-credentials/"+credID, map[string]any{"secret": "rotated-wrong-secret"}, nil)
				other := c.Fixture(engine.FixtureLarge)
				c.FreshClient()
				failed := c.RunRef(engine.OpInstall, other)
				engine.RequireFailure(c.T, failed)
				engine.RequirePresence(c.T, c, other, engine.Absent)
			},
		},
	}
}

// upstreamCredential stores a bearer credential and removes it (after
// detaching it from the registry) when the scenario ends.
func upstreamCredential(c *engine.Ctx, secret string) string {
	c.T.Helper()
	var out struct {
		ID string `json:"id"`
	}
	// The credential may only be sent to the registry's own upstream.
	var reg struct {
		UpstreamURL string `json:"upstream_url"`
	}
	c.Admin("GET", "/registries/"+c.Registry.ID, nil, &reg)
	c.Admin("POST", "/upstream-credentials", map[string]any{
		"name": "conformance-" + c.Tag(), "scheme": "bearer", "secret": secret,
		"allowed_upstreams": []string{reg.UpstreamURL},
	}, &out)
	c.Cleanup(func(ctx context.Context) error {
		if _, err := c.Stack.Admin(ctx, "PATCH", "/registries/"+c.Registry.ID, map[string]any{"upstream_credential_id": ""}, nil); err != nil &&
			stack.StatusOf(err) != http.StatusNotFound {
			return err
		}
		_, err := c.Stack.Admin(ctx, "DELETE", "/upstream-credentials/"+out.ID, nil, nil)
		return err
	})
	return out.ID
}
