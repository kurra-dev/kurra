package scenarios

import (
	"fmt"
	"net/http"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

var needsPublish = []engine.Capability{engine.CapPublish}

// publishTarget is a hosted registry a scenario publishes to, with the
// mirror it started on kept so it can switch back.
type publishTarget struct {
	Hosted      stack.Registry
	Token       stack.Token
	Mirror      stack.Registry
	MirrorToken stack.Token
}

// toHosted creates a hosted registry (strict by default) with an admin token
// and points the scenario at it. When name is not empty, it is reserved in
// the registry first, which is what a strict registry needs to accept it.
func toHosted(c *engine.Ctx, name string, override bool) publishTarget {
	c.T.Helper()
	t := publishTarget{Hosted: newHosted(c), Mirror: c.Registry, MirrorToken: c.Token}
	if p, ok := c.Adapter.(engine.HostedPreparer); ok {
		p.PrepareHosted(c, t.Hosted.ID)
	}
	if name != "" {
		if status, id := reserve(c, t.Hosted.ID, name, override); id == "" {
			c.T.Errorf("reserve %s = %d", name, status)
			c.T.FailNow()
		}
	}
	tok, err := c.Stack.CreateToken(c.Ctx, "publisher", stack.TokenSpec{})
	if err != nil {
		c.T.Errorf("create token: %v", err)
		c.T.FailNow()
	}
	t.Token = tok
	c.UseRegistry(t.Hosted, tok)
	return t
}

// back returns the scenario to the mirror it started on.
func (t publishTarget) back(c *engine.Ctx) { c.UseRegistry(t.Mirror, t.MirrorToken) }

// requireOnlyExistenceProbes requires that kurra's only dealings with the
// upstream during a hosted-registry request were reads (the check that a
// published name does not shadow a public one), never a write.
func requireOnlyExistenceProbes(c *engine.Ctx, run *engine.Run) {
	c.T.Helper()
	for _, e := range run.Upstream {
		if e.Method != http.MethodGet && e.Method != http.MethodHead {
			c.T.Errorf("a hosted-registry request sent %s to the upstream:\n%s", e, run.Describe())
			c.T.FailNow()
		}
	}
}

// requirePublishAnswered requires the publish of res to have been answered
// want. A client's publish is seen at the proxy. An upload to the admin API is
// not, so the command that makes it prints the status it was answered.
// anyPath accepts the answer on any path of the proxy, for a refusal that is
// not made on the publish path itself.
func requirePublishAnswered(c *engine.Ctx, run *engine.Run, res engine.Resource, want int, anyPath bool) {
	c.T.Helper()
	switch {
	case res.PublishAdmin:
		engine.RequireOutputContains(c.T, run, fmt.Sprintf("HTTP %d", want))
	case anyPath:
		engine.RequireProxyRequest(c.T, run, trace.Req("/**").Status(want))
	default:
		engine.RequireProxyRequest(c.T, run, trace.Req(c.PublishPath(res)).Status(want))
	}
}

// published returns the Ref of the package the scenario publishes, with the
// marker its content carries.
func published(c *engine.Ctx, suffix string) engine.Ref {
	ref := c.Fixture(engine.FixturePublished)
	ref.Marker += suffix
	return ref
}

func publishScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "publish-and-install",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsPublish,
			Description: "A package published to a hosted registry installs from it on a clean machine, with the bytes that were published.",
			Run: func(c *engine.Ctx) {
				ref := published(c, "")
				toHosted(c, ref.Name, false)

				pub := c.RunRef(engine.OpPublish, ref)
				engine.RequireSuccess(c.T, pub)
				res := artifactResource(ref)
				requirePublishAnswered(c, pub, res, res.PublishStatus, false)
				requireOnlyExistenceProbes(c, pub)

				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequireProxyRequest(c.T, run, artifact(c, artifactResource(ref)).Status(200))
				requireOnlyExistenceProbes(c, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "publish-listing-urls-point-at-the-proxy",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       []engine.Capability{engine.CapPublish, engine.CapMetadataURLs},
			Description: "The metadata of a published package names download URLs on the proxy.",
			Run: func(c *engine.Ctx) {
				ref := published(c, "")
				toHosted(c, ref.Name, false)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, ref))

				listing := c.HTTP(engine.HTTPRequest{Path: artifactResource(ref).URLDocument(), Body: true})
				engine.RequireHTTPStatus(c.T, listing, 200)
				engine.RequireBodyContains(c.T, listing, proxyBase(c))
			},
		},
		{
			Name:        "publish-needs-the-publish-permission",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsPublish,
			Description: "A token that can pull from a hosted registry but not publish to it is refused, and nothing is stored.",
			Run: func(c *engine.Ctx) {
				ref := published(c, "")
				t := toHosted(c, ref.Name, false)
				_, perm := c.Adapter.Mirror()
				pullOnly, err := c.Stack.CreateToken(c.Ctx, "pull-only", stack.TokenSpec{
					Permissions: []string{perm}, RegistryIDs: []string{t.Hosted.ID},
				})
				if err != nil {
					c.T.Errorf("create token: %v", err)
					c.T.FailNow()
				}
				c.UseRegistry(t.Hosted, pullOnly)

				pub := c.RunRef(engine.OpPublish, ref)
				engine.RequireFailure(c.T, pub)
				requirePublishAnswered(c, pub, artifactResource(ref), http.StatusForbidden, true)

				c.UseRegistry(t.Hosted, t.Token)
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "publish-requires-a-token",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       []engine.Capability{engine.CapPublish, engine.CapAuth},
			Description: "A publish with no credentials is refused with 401 and creates nothing. (The clients will not send one, so this is a raw request.)",
			Run: func(c *engine.Ctx) {
				ref := published(c, "")
				toHosted(c, ref.Name, false)
				res := artifactResource(ref)

				req := engine.HTTPRequest{Method: orDefault(res.PublishMethod, "PUT"), Path: res.Publish, Anonymous: true, Data: `{}`}
				if res.PublishAdmin {
					req.Path, req.URL = "", "https://"+stack.KurraHost+":"+stack.KurraPort+c.PublishPath(res)
				}
				anonymous := c.HTTP(req)
				engine.RequireHTTPStatus(c.T, anonymous, http.StatusUnauthorized)
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: res.EntryPath()}), http.StatusNotFound)
			},
		},
		{
			Name:        "publish-strict-mode-needs-a-reservation",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsPublish,
			Description: "A strict hosted registry (the default) refuses a name nothing reserves for it; with strict mode off the same publish is accepted.",
			Run: func(c *engine.Ctx) {
				ref := published(c, "")
				t := toHosted(c, "", false)

				refused := c.RunRef(engine.OpPublish, ref)
				engine.RequireFailure(c.T, refused)
				engine.RequireFailure(c.T, func() *engine.Run { c.FreshClient(); return c.RunRef(engine.OpInstall, ref) }())

				c.Admin("PATCH", "/registries/"+t.Hosted.ID, map[string]any{"strict_mode": false}, nil)
				c.FreshClient()
				accepted := c.RunRef(engine.OpPublish, ref)
				engine.RequireSuccess(c.T, accepted)
				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "publish-existing-version-is-refused",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsPublish,
			Unless:      []engine.Capability{engine.CapMutableVersions},
			Description: "A version cannot be published twice: the second attempt, with different content, is refused and the original stays.",
			Run: func(c *engine.Ctx) {
				original := published(c, "")
				toHosted(c, original.Name, false)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, original))

				different := published(c, "-different")
				c.FreshClient()
				second := c.RunRef(engine.OpPublish, different)
				engine.RequireFailure(c.T, second)

				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, original))
				engine.RequirePresence(c.T, c, original, engine.Intact)
			},
		},
		{
			Name:        "publish-shadows-a-public-name",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       needsPublish,
			Description: "Publishing a name the public registry also serves, with the shadow acknowledged, makes the hosted copy the only one: installs from the hosted registry get the published bytes and the tenant's mirror stops serving the public one.",
			Run: func(c *engine.Ctx) {
				pub := published(c, "")
				public := c.Fixture(engine.FixtureSimple)
				// The published package takes the public package's name.
				pub.Name, pub.Spec = public.Name, public.Spec
				pub.Resources = public.Resources
				pub.Marker = "conformance-published:" + public.Spec

				t := toHosted(c, public.Name, true)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, pub))
				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, pub))
				engine.RequirePresence(c.T, c, pub, engine.Intact)

				t.back(c)
				mirror := c.HTTP(engine.HTTPRequest{Path: artifactResource(public).EntryPath()})
				engine.RequireHTTPStatus(c.T, mirror, deniedStatus(c))
				engine.RequireNoUpstreamRequest(c.T, mirror)
			},
		},
		{
			Name:        "unpublish",
			Category:    "publish",
			Profile:     "enterprise",
			Needs:       []engine.Capability{engine.CapPublish, engine.CapUnpublish},
			Description: "An unpublished version can no longer be installed.",
			Run: func(c *engine.Ctx) {
				ref := published(c, "")
				toHosted(c, ref.Name, false)
				engine.RequireSuccess(c.T, c.RunRef(engine.OpPublish, ref))
				c.FreshClient()
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))

				gone := c.RunRef(engine.OpUnpublish, ref)
				engine.RequireSuccess(c.T, gone)

				c.FreshClient()
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequirePresence(c.T, c, ref, engine.Absent)
			},
		},
	}
}
