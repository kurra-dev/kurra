package api

import (
	"context"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
)

// artifactUpstream is where a cached artifact was fetched from, on the
// artifact summary and detail responses. Never carries credentials.
//
// well_known is true when the source is a public registry kurra knows by
// host (see wellKnownHosts); name is then the registry's own name, not
// something a tenant typed. Otherwise the source is a tenant-configured mirror: name
// is its configured name and id, when set, is its registry.
type artifactUpstream struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	WellKnown bool   `json:"well_known"`
} //@name ArtifactUpstream

type knownRegistry struct{ name, host string }

// wellKnownHosts: public registries recognized when a tenant's own
// mirror registry points straight at them.
var wellKnownHosts = map[string]knownRegistry{
	"registry.npmjs.org":    {"npm Registry", "registry.npmjs.org"},
	"pypi.org":              {"PyPI", "pypi.org"},
	"repo1.maven.org":       {"Maven Central", "repo1.maven.org"},
	"crates.io":             {"crates.io", "crates.io"},
	"index.crates.io":       {"crates.io", "crates.io"},
	"api.nuget.org":         {"NuGet Gallery", "api.nuget.org"},
	"proxy.golang.org":      {"Go module proxy", "proxy.golang.org"},
	"rubygems.org":          {"RubyGems.org", "rubygems.org"},
	"registry.terraform.io": {"Terraform Registry", "registry.terraform.io"},
	"registry-1.docker.io":  {"Docker Hub", "registry-1.docker.io"},
	"index.docker.io":       {"Docker Hub", "registry-1.docker.io"},
	"docker.io":             {"Docker Hub", "registry-1.docker.io"},
	"ghcr.io":               {"GitHub Container Registry", "ghcr.io"},
	"quay.io":               {"Quay.io", "quay.io"},
	"repo.packagist.org":    {"Packagist", "repo.packagist.org"},
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
}

// upstreamFor builds the upstream of a row named (name, host) configured by
// a tenant, promoting it to well-known when its host is a public registry.
func upstreamFor(id, name, host string) *artifactUpstream {
	if k, ok := wellKnownHosts[strings.ToLower(hostOf(host))]; ok {
		return &artifactUpstream{ID: id, Name: k.name, Host: k.host, WellKnown: true}
	}
	return &artifactUpstream{ID: id, Name: name, Host: hostOf(host)}
}

// artifactUpstreamResolver resolves and memoizes upstreams for one request.
type artifactUpstreamResolver struct {
	deps     Deps
	tenantID string
	memo     map[string]*artifactUpstream
}

func newArtifactUpstreamResolver(deps Deps, tenantID string) *artifactUpstreamResolver {
	return &artifactUpstreamResolver{deps: deps, tenantID: tenantID, memo: map[string]*artifactUpstream{}}
}

// resolve returns nil when the source is unknown (unsupported ecosystem, or
// a mirror registry since removed); the field is then omitted.
func (r *artifactUpstreamResolver) resolve(ctx context.Context, rec catalog.Record) *artifactUpstream {
	key := rec.Ecosystem + "|" + rec.MirrorID()
	if v, ok := r.memo[key]; ok {
		return v
	}
	v := r.lookup(ctx, rec)
	r.memo[key] = v
	return v
}

func (r *artifactUpstreamResolver) lookup(ctx context.Context, rec catalog.Record) *artifactUpstream {
	d, t := r.deps, r.tenantID
	// A mirror registry's cached rows carry the registry's id. A row without
	// one is not attributed to the ecosystem's public registry: it did not
	// necessarily come from there.
	if rec.MirrorID() == "" || d.Registries == nil {
		return nil
	}
	if reg, err := d.Registries.Get(ctx, t, rec.MirrorID()); err == nil && reg.Kind == registries.KindMirror {
		return upstreamFor(reg.ID, reg.DisplayName, reg.UpstreamURL)
	}
	return nil
}
