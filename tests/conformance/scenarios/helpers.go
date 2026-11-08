// Package scenarios holds the reusable conformance scenarios. They are
// written against logical fixtures and operations; each ecosystem adapter
// supplies the concrete packages and commands.
package scenarios

import (
	"context"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

// meta matches a GET of a resource's metadata through the proxy.
func meta(c *engine.Ctx, r engine.Resource) trace.Matcher { return trace.GET(c.Path(r.Metadata)) }

// artifact matches a request for a resource's artifact through the proxy. A
// client may ask with HEAD first, which fills the cache as a GET does.
func artifact(c *engine.Ctx, r engine.Resource) trace.Matcher { return trace.Req(c.Path(r.Artifact)) }

// judged is the path a package's name is judged on: its listing, or for a
// registry that applies a name's reputation and reservation to the files and
// leaves the name out of the listing, the file.
func judged(c *engine.Ctx, r engine.Resource) string {
	if c.Adapter.Supports(engine.CapNameJudgedOnFiles) {
		return r.Artifact
	}
	return r.Metadata
}

// policed is r narrowed to the file the policies about a version (governance,
// minimum age, signature, attestation) judge, where that is not its artifact:
// an image's manifest, while its layer is what is cached and redirected.
func policed(r engine.Resource) engine.Resource {
	if r.Manifest != "" {
		r.Artifact, r.UpstreamArtifact = r.Manifest, ""
	}
	return r
}

// live is r narrowed to its live-proxied listing, where it has one apart from
// the metadata a client reads first.
func live(r engine.Resource) engine.Resource {
	if r.Listing != "" {
		r.Metadata = r.Listing
	}
	return r
}

// upstreamMeta matches a GET of a resource's metadata at the upstream.
func upstreamMeta(r engine.Resource) trace.Matcher { return trace.GET(r.Metadata) }

// upstreamArtifact matches a GET of a resource's artifact at the upstream.
func upstreamArtifact(r engine.Resource) trace.Matcher { return trace.GET(r.UpstreamPath()) }

// requireFetched requires every resource of ref to have been requested from
// the proxy, and (when upstream is true) from the upstream as well.
func requireFetched(c *engine.Ctx, run *engine.Run, upstream bool) {
	c.T.Helper()
	for _, r := range run.Ref.Resources {
		engine.RequireProxyRequest(c.T, run, meta(c, r).Status(200))
		engine.RequireProxyRequest(c.T, run, artifact(c, r).Status(200))
		if upstream {
			engine.RequireUpstreamRequest(c.T, run, upstreamMeta(r))
			engine.RequireUpstreamRequest(c.T, run, upstreamArtifact(r))
		}
	}
}

// warm installs a fixture once so later runs find it cached, and clears the
// client so the next run starts from an empty project and package cache.
func warm(c *engine.Ctx, f engine.Fixture) engine.Ref {
	c.T.Helper()
	run := c.Run(engine.OpInstall, f)
	engine.RequireSuccess(c.T, run)
	c.FreshClient()
	return run.Ref
}

// artifactResource is the resource of the fixture itself (not its
// dependencies).
func artifactResource(ref engine.Ref) engine.Resource { return ref.Resources[0] }

// ecosystem is the kurra ecosystem id of the scenario's adapter.
func ecosystem(c *engine.Ctx) string {
	eco, _ := c.Adapter.Mirror()
	return eco
}

// governanceEntry is a manual governance decision for a package.
type governanceEntry struct {
	Name     string
	Version  string // "" = every version
	Decision string // "block" or "allow"
	Scope    string // for an allow: all, advisory, license, min_age, reputation
	Reason   string
	// AcceptedAdvisoryIDs limits an advisory-scoped allow to these advisories.
	AcceptedAdvisoryIDs []string
}

// setGovernance records e and removes it again when the scenario ends.
func setGovernance(c *engine.Ctx, e governanceEntry) {
	c.T.Helper()
	body := map[string]any{
		"ecosystem": ecosystem(c), "name": e.Name, "version": e.Version,
		"decision": e.Decision, "reason": orDefault(e.Reason, "conformance"),
	}
	if e.Scope != "" {
		body["scope"] = e.Scope
	}
	if len(e.AcceptedAdvisoryIDs) > 0 {
		body["accepted_advisory_ids"] = e.AcceptedAdvisoryIDs
	}
	c.Admin("POST", "/artifacts/governance", body, nil)
	c.Cleanup(func(ctx context.Context) error {
		_, err := c.Stack.Admin(ctx, "DELETE", governancePath(c, e.Name, e.Version), nil, nil)
		return err
	})
}

// clearGovernance removes the decision for name/version.
func clearGovernance(c *engine.Ctx, name, version string) {
	c.T.Helper()
	c.Admin("DELETE", governancePath(c, name, version), nil, nil)
}

func governancePath(c *engine.Ctx, name, version string) string {
	q := url.Values{"ecosystem": {ecosystem(c)}, "name": {name}}
	if version != "" {
		q.Set("version", version)
	}
	return "/artifacts/governance?" + q.Encode()
}

// marksWithReason reports whether the ecosystem's listing marks a blocked
// version with the reason and still lets an exact pin reach its download (npm
// deprecated, PyPI yanked); elsewhere a blocked version is yanked without a
// reason (Cargo) or left out of the listing.
func marksWithReason(c *engine.Ctx) bool {
	return c.Spec.Ecosystem == "npm" || c.Spec.Ecosystem == "pypi"
}

// signedIndex reports whether a mirror's listing is the upstream's signed
// index, which kurra cannot change, so a blocked version stays in it.
func signedIndex(c *engine.Ctx) bool {
	switch c.Spec.Ecosystem {
	case "apt", "apk", "rpm":
		return true
	}
	return false
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// blockedEntry is one row of the blocked-artifacts index.
type blockedEntry struct {
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Gate         string   `json:"gate"`
	Status       string   `json:"status"`
	Reasons      []string `json:"reasons"`
	ReferenceIDs []string `json:"reference_ids"`
}

// blockedEntries lists the index rows whose name contains name.
func blockedEntries(c *engine.Ctx, name string) []blockedEntry {
	c.T.Helper()
	var out struct {
		Data []blockedEntry `json:"data"`
	}
	c.Admin("GET", "/security/blocked-artifacts?"+url.Values{"q": {name}, "limit": {"50"}}.Encode(), nil, &out)
	return out.Data
}

// logIndex records the blocked-packages index rows for name, to make a
// failure's history readable.
func logIndex(c *engine.Ctx, name, when string) {
	c.T.Helper()
	for _, e := range blockedEntries(c, name) {
		c.T.Logf("index %s: %s %s %s %s", when, e.Name, e.Version, e.Gate, e.Status)
	}
}

// requireBlockedEntry requires the index to list name refused by gate with
// the given status.
func requireBlockedEntry(c *engine.Ctx, name, gate, status string) blockedEntry {
	c.T.Helper()
	entries := blockedEntries(c, name)
	for _, e := range entries {
		if e.Name == name && e.Gate == gate && e.Status == status {
			return e
		}
	}
	c.T.Errorf("blocked-artifacts index has no %s/%s entry for %s; it lists: %+v", gate, status, name, entries)
	c.T.FailNow()
	return blockedEntry{}
}

// require451 makes a raw request for the artifact and requires kurra to
// refuse it as unavailable for legal/policy reasons, returning the run.
func require451(c *engine.Ctx, res engine.Resource, wantInBody string) *engine.Run {
	c.T.Helper()
	run := c.HTTP(engine.HTTPRequest{Path: policed(res).Artifact, Body: true})
	engine.RequireHTTPStatus(c.T, run, 451)
	if wantInBody != "" {
		engine.RequireBodyContains(c.T, run, wantInBody)
	}
	return run
}
