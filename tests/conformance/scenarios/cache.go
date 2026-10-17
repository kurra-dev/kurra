package scenarios

import (
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

func cacheScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "cache-miss",
			Category:    "cache",
			Description: "The first fetch of an artifact is a cache miss that reaches the upstream.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				res := artifactResource(run.Ref)
				engine.RequireCacheMiss(c.T, run, artifact(c, res))
				engine.RequireUpstreamRequest(c.T, run, upstreamArtifact(res))
			},
		},
		{
			Name:        "cache-hit",
			Category:    "cache",
			Description: "A second client fetching the same artifact is served from cache without touching the upstream.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				res := artifactResource(ref)

				second := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, second)
				engine.RequireCacheHit(c.T, second, artifact(c, res))
				engine.RequireNoUpstreamRequest(c.T, second, upstreamArtifact(res))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "repeat-install",
			Category:    "cache",
			Description: "Repeated installs in fresh containers fetch the artifact from the upstream exactly once.",
			Run: func(c *engine.Ctx) {
				res := artifactResource(c.Fixture(engine.FixtureSimple))
				for i := range 3 {
					run := c.Run(engine.OpInstall, engine.FixtureSimple)
					engine.RequireSuccess(c.T, run)
					want := engine.RequireCacheMiss
					if i > 0 {
						want = engine.RequireCacheHit
					}
					want(c.T, run, artifact(c, res))
					c.FreshClient()
				}
				upstream := 0
				for _, r := range c.Runs() {
					upstream += len(trace.Find(r.Upstream, upstreamArtifact(res)))
				}
				if upstream != 1 {
					c.T.Errorf("artifact fetched from the upstream %d times across 3 installs, want 1", upstream)
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "offline-cache",
			Category:    "cache",
			Description: "With the upstream unreachable, a cached package still installs.",
			Unless:      []engine.Capability{engine.CapLiveIndex},
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				c.DenyUpstream()

				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequireCacheHit(c.T, run, artifact(c, artifactResource(ref)))
				engine.RequireNoUpstreamRequest(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "metadata-revalidated-with-etag",
			Category:    "cache",
			Description: "kurra revalidates package metadata with the upstream using its ETag, and still answers the client with the full document.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				res := live(artifactResource(ref))
				first := c.HTTP(engine.HTTPRequest{Path: res.Metadata, Body: true})
				engine.RequireHTTPStatus(c.T, first, 200)
				engine.RequireUpstreamRequest(c.T, first, upstreamMeta(res).Status(200))
				if c.Adapter.Supports(engine.CapNoRevalidation) {
					// Every read is the upstream's current document.
					again := c.HTTP(engine.HTTPRequest{Path: res.Metadata, Body: true})
					engine.RequireHTTPStatus(c.T, again, 200)
					engine.RequireBodyContains(c.T, again, ref.Version)
					return
				}

				second := c.HTTP(engine.HTTPRequest{Path: res.Metadata, Body: true})
				engine.RequireHTTPStatus(c.T, second, 200)
				engine.RequireBodyContains(c.T, second, ref.Version)
				engine.RequireUpstreamRequest(c.T, second, upstreamMeta(res).Status(304))
				sent := trace.Find(second.Upstream, upstreamMeta(res))
				if len(sent) == 0 || sent[0].Headers["If-None-Match"] == "" {
					c.T.Errorf("the revalidation carried no If-None-Match:\n%s", second.Describe())
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "metadata-conditional-request-from-client",
			Category:    "cache",
			Description: "A client's own conditional request for package metadata is answered with the document, not an unexplained empty 304.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				res := live(artifactResource(ref))
				first := c.HTTP(engine.HTTPRequest{Path: res.Metadata, Body: true})
				engine.RequireHTTPStatus(c.T, first, 200)

				etag := first.HTTP.Header("ETag")
				headers := map[string]string{"If-None-Match": `"anything-the-client-cached"`}
				if etag != "" {
					headers["If-None-Match"] = etag
				}
				again := c.HTTP(engine.HTTPRequest{Path: res.Metadata, Body: true, Headers: headers})
				switch again.HTTP.Status {
				case 200:
					engine.RequireBodyContains(c.T, again, ref.Version)
				case 304:
					if etag == "" {
						c.T.Errorf("kurra answered 304 to a validator it never issued:\n%s", again.Describe())
						c.T.FailNow()
					}
				default:
					c.T.Errorf("conditional metadata request answered %d:\n%s", again.HTTP.Status, again.Describe())
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "download-urls-point-at-the-proxy",
			Category:    "cache",
			Description: "The download URLs a registry announces name the proxy, never the upstream, so a client cannot be sent around it.",
			Needs:       []engine.Capability{engine.CapMetadataURLs},
			Run: func(c *engine.Ctx) {
				res := artifactResource(c.Fixture(engine.FixtureTransitive))
				listing := c.HTTP(engine.HTTPRequest{
					Path: res.URLDocument(), Body: true,
					Headers: map[string]string{"Accept": "application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8, */*"},
				})
				engine.RequireHTTPStatus(c.T, listing, 200)
				engine.RequireBodyContains(c.T, listing, proxyBase(c))
				// A URL to the upstream would send the client around the proxy; a
				// file's origin spelled in the path of a proxy URL does not.
				engine.RequireBodyNotContains(c.T, listing, "://"+c.Scope.FixtureHost)
				for _, host := range c.Adapter.DirectHosts() {
					engine.RequireBodyNotContains(c.T, listing, "://"+host)
				}
			},
		},
		{
			Name:        "stale-metadata",
			Category:    "cache",
			Description: "When the upstream fails, previously fetched metadata is served stale rather than failing the client.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				res := live(artifactResource(ref))
				c.Fault(fixture.Rule{Path: res.Metadata, Fault: "status:503"})

				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequireProxyRequest(c.T, run, meta(c, res).Status(200).Cache("STALE"))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "removed-upstream-not-served",
			Category:    "cache",
			Description: "A package the upstream no longer has (404) is not served from the metadata cache.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				res := live(artifactResource(ref))
				c.Fault(fixture.Rule{Path: res.Metadata, Fault: "status:404"})

				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				if c.Adapter.Supports(engine.CapImmutableVersions) {
					// A pinned version is not looked up again, so the cached copy
					// stands whatever the upstream says of the listing.
					engine.RequireSuccess(c.T, run)
					return
				}
				engine.RequireFailure(c.T, run)
				engine.RequireNoProxyRequest(c.T, run, meta(c, res).Status(200))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
	}
}
