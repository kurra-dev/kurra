package scenarios

import (
	"strings"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

var needsRedirect = []engine.Capability{engine.CapRedirectDelivery}

// redirectRegistry makes the scenario's registry hand out redirects to the
// storage medium for artifacts big enough to be worth one.
func redirectRegistry(c *engine.Ctx) {
	c.T.Helper()
	c.PatchRegistry(map[string]any{"settings": map[string]any{"delivery_mode": "redirect"}})
}

// storageObject matches a successful read of the object store.
func storageObject() trace.Matcher { return trace.GET("/**").Status(200) }

func deliveryScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "delivery-proxy-by-default",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "By default kurra streams artifact bytes itself: the client never contacts the storage medium.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, run)
				res := artifactResource(run.Ref)
				engine.RequireProxyRequest(c.T, run, artifact(c, res).Status(200))
				engine.RequireNoStorageRequest(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "delivery-redirect",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "With redirect delivery the client is sent to the storage medium for the artifact, presents no kurra credentials there, and still installs.",
			Run: func(c *engine.Ctx) {
				redirectRegistry(c)
				run := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, run)
				res := artifactResource(run.Ref)
				engine.RequireProxyRequest(c.T, run, meta(c, res).Status(200))
				engine.RequireProxyRequest(c.T, run, artifact(c, res).Status(307))
				engine.RequireStorageRequest(c.T, run, storageObject())
				for _, e := range run.Storage {
					if !strings.Contains(e.Query, "X-Amz-Signature") {
						c.T.Errorf("storage request is not presigned: %s ?%s", e, e.Query)
						c.T.FailNow()
					}
					if _, sent := e.Headers["Authorization"]; sent {
						c.T.Errorf("the client sent an Authorization header to storage: %s", e)
						c.T.FailNow()
					}
				}
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "delivery-redirect-cache-hit",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "A cached artifact is redirected to storage too, with no upstream fetch.",
			Run: func(c *engine.Ctx) {
				redirectRegistry(c)
				ref := warm(c, engine.FixtureLarge)
				res := artifactResource(ref)

				run := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, run)
				engine.RequireProxyRequest(c.T, run, artifact(c, res).Status(307).CacheHit())
				engine.RequireStorageRequest(c.T, run, storageObject())
				engine.RequireNoUpstreamRequest(c.T, run, upstreamArtifact(res))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "delivery-redirect-offline",
			Category:    "delivery",
			Needs:       needsRedirect,
			Unless:      []engine.Capability{engine.CapLiveIndex},
			Description: "A redirected artifact still installs when the upstream is unreachable.",
			Run: func(c *engine.Ctx) {
				redirectRegistry(c)
				ref := warm(c, engine.FixtureLarge)
				c.DenyUpstream()

				run := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, run)
				engine.RequireStorageRequest(c.T, run, storageObject())
				engine.RequireNoUpstreamRequest(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "delivery-redirect-small-artifacts-stream",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "Artifacts below the redirect threshold are streamed by kurra even in redirect mode.",
			Run: func(c *engine.Ctx) {
				redirectRegistry(c)
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequireProxyRequest(c.T, run, artifact(c, artifactResource(run.Ref)).Status(200))
				engine.RequireNoStorageRequest(c.T, run)
			},
		},
		{
			Name:        "delivery-redirect-response",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "The redirect is a 307 to the storage host, uncacheable and bodiless, carrying no kurra token; metadata and HEAD requests are never redirected.",
			Run: func(c *engine.Ctx) {
				redirectRegistry(c)
				ref := warm(c, engine.FixtureLarge)
				res := artifactResource(ref)

				get := c.HTTP(engine.HTTPRequest{Path: res.Artifact})
				engine.RequireHTTPStatus(c.T, get, 307)
				engine.RequireHeader(c.T, get, "Cache-Control", "no-store")
				loc := get.HTTP.Header("Location")
				if !strings.HasPrefix(loc, "https://storage.conf.test/") {
					c.T.Errorf("Location is %q, want the storage host", loc)
					c.T.FailNow()
				}
				if strings.Contains(loc, c.Token.Plaintext) {
					c.T.Errorf("the redirect URL carries the kurra token")
					c.T.FailNow()
				}

				if c.Adapter.Supports(engine.CapHeadArtifact) {
					engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Method: "HEAD", Path: res.Artifact}), 200)
				}
				listing := c.HTTP(engine.HTTPRequest{Path: res.Metadata, Body: true})
				engine.RequireHTTPStatus(c.T, listing, 200)
				engine.RequireBodyContains(c.T, listing, ref.Version)
			},
		},
		{
			Name:        "delivery-tenant-setting",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "delivery_mode set for the whole tenant applies to registries that set none.",
			Run: func(c *engine.Ctx) {
				c.Settings(map[string]any{"delivery_mode": "redirect"})
				run := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, run)
				engine.RequireProxyRequest(c.T, run, artifact(c, artifactResource(run.Ref)).Status(307))
				engine.RequireStorageRequest(c.T, run, storageObject())
			},
		},
		{
			Name:        "delivery-registry-overrides-tenant",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "A registry's own delivery_mode wins over the tenant's.",
			Run: func(c *engine.Ctx) {
				c.Settings(map[string]any{"delivery_mode": "redirect"})
				c.PatchRegistry(map[string]any{"settings": map[string]any{"delivery_mode": "proxy"}})
				run := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, run)
				engine.RequireProxyRequest(c.T, run, artifact(c, artifactResource(run.Ref)).Status(200))
				engine.RequireNoStorageRequest(c.T, run)
			},
		},
		{
			Name:        "delivery-invalid-mode-rejected",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "An unknown delivery_mode is refused when configured, never silently ignored.",
			Run: func(c *engine.Ctx) {
				c.RequireSettingsRefused(map[string]any{"delivery_mode": "teleport"}, 422)
				status, err := c.AdminStatus("PATCH", "/registries/"+c.Registry.ID,
					map[string]any{"settings": map[string]any{"delivery_mode": "teleport"}}, nil)
				if err == nil || status != 422 {
					c.T.Errorf("PATCH registry with delivery_mode=teleport = %d (%v), want 422", status, err)
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "delivery-stored-direct-fetch-mode-redirects-the-first-download",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "With the retired fetch_mode=direct a first (uncached) download is stored before it is served, as with cache_first, so it is redirected like every later one.",
			Run: func(c *engine.Ctx) {
				redirectRegistry(c)
				c.Settings(map[string]any{"fetch_mode": "direct"})
				ref := c.Fixture(engine.FixtureLarge)
				res := artifactResource(ref)

				first := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, first)
				engine.RequireProxyRequest(c.T, first, artifact(c, res).Status(307).CacheMiss())
				engine.RequireStorageRequest(c.T, first, storageObject())

				c.FreshClient()
				second := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, second)
				engine.RequireProxyRequest(c.T, second, artifact(c, res).Status(307).CacheHit())
				engine.RequireStorageRequest(c.T, second, storageObject())
			},
		},
		{
			Name:        "delivery-storage-failure",
			Category:    "delivery",
			Needs:       needsRedirect,
			Description: "When the storage medium fails, the install fails cleanly; the client does not fall back to another route and nothing half-installed remains.",
			Run: func(c *engine.Ctx) {
				redirectRegistry(c)
				ref := warm(c, engine.FixtureLarge)
				c.StorageFault(fixture.Rule{Path: "/**", Fault: "status:503"})

				run := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireFailure(c.T, run)
				engine.RequireStorageRequest(c.T, run, trace.GET("/**").Status(503))
				engine.RequireNoPartialInstall(c.T, c, ref)
			},
		},
		{
			Name:        "delivery-presign-expiry",
			Category:    "delivery",
			Profile:     "short-presign",
			Needs:       needsRedirect,
			Description: "A presigned URL stops working once its lifetime has passed, and a fresh request mints a working one.",
			Run: func(c *engine.Ctx) {
				redirectRegistry(c)
				ref := warm(c, engine.FixtureLarge)
				res := artifactResource(ref)

				first := c.HTTP(engine.HTTPRequest{Path: res.Artifact})
				engine.RequireHTTPStatus(c.T, first, 307)
				stale := first.HTTP.Header("Location")

				fresh := c.HTTP(engine.HTTPRequest{URL: stale})
				engine.RequireHTTPStatus(c.T, fresh, 200)

				c.Sleep(6 * 1e9) // the profile's presign lifetime is 4s
				expired := c.HTTP(engine.HTTPRequest{URL: stale})
				engine.RequireHTTPStatus(c.T, expired, 403)

				again := c.HTTP(engine.HTTPRequest{Path: res.Artifact})
				engine.RequireHTTPStatus(c.T, again, 307)
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{URL: again.HTTP.Header("Location")}), 200)
			},
		},
	}
}
