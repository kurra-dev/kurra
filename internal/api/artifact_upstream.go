package api

import (
	"context"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// artifactUpstream is where a cached artifact was fetched from, on the
// artifact summary and detail responses. Never carries credentials.
//
// well_known is true when the source is a public registry kurra knows by
// host (see wellKnownHosts, and fixedUpstreams for the ecosystems with one
// built-in upstream); name is then the registry's own name, not something a
// tenant typed. Otherwise the source is a tenant-configured upstream: name
// is its configured name and id, when set, is its upstream row.
type artifactUpstream struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	WellKnown bool   `json:"well_known"`
} //@name ArtifactUpstream

type knownRegistry struct{ name, host string }

// fixedUpstreams: the ecosystems whose adapter fetches from one built-in
// public registry (internal/registry/*/defaultUpstream). Only npm can be
// overridden per tenant (tenancy.NpmUpstreamSettingsKey).
var fixedUpstreams = map[string]knownRegistry{
	"npm":       {"npm Registry", "registry.npmjs.org"},
	"pypi":      {"PyPI", "pypi.org"},
	"maven":     {"Maven Central", "repo1.maven.org"},
	"cargo":     {"crates.io", "crates.io"},
	"nuget":     {"NuGet Gallery", "api.nuget.org"},
	"go":        {"Go module proxy", "proxy.golang.org"},
	"rubygems":  {"RubyGems.org", "rubygems.org"},
	"terraform": {"Terraform Registry", "registry.terraform.io"},
}

// wellKnownHosts: public registries recognized when a tenant's own
// upstream row (docker/helm/composer) points straight at them.
var wellKnownHosts = map[string]knownRegistry{
	"registry-1.docker.io": {"Docker Hub", "registry-1.docker.io"},
	"index.docker.io":      {"Docker Hub", "registry-1.docker.io"},
	"docker.io":            {"Docker Hub", "registry-1.docker.io"},
	"ghcr.io":              {"GitHub Container Registry", "ghcr.io"},
	"quay.io":              {"Quay.io", "quay.io"},
	"repo.packagist.org":   {"Packagist", "repo.packagist.org"},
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
// an upstream row since deleted); the field is then omitted.
func (r *artifactUpstreamResolver) resolve(ctx context.Context, rec catalog.Record) *artifactUpstream {
	key := rec.Ecosystem + "|" + rec.UpstreamID
	if v, ok := r.memo[key]; ok {
		return v
	}
	v := r.lookup(ctx, rec)
	r.memo[key] = v
	return v
}

func (r *artifactUpstreamResolver) lookup(ctx context.Context, rec catalog.Record) *artifactUpstream {
	d, t := r.deps, r.tenantID
	if rec.UpstreamID != "" {
		switch rec.Ecosystem {
		case "docker", "helm":
			// A Docker mirror is a registry: its id is what the row carries.
			if rec.Ecosystem == "docker" && d.Registries != nil {
				if reg, err := d.Registries.Get(ctx, t, rec.UpstreamID); err == nil {
					return upstreamFor(reg.ID, reg.DisplayName, reg.UpstreamURL)
				}
			}
			if d.Upstreams != nil {
				if u, err := d.Upstreams.GetUpstream(ctx, t, rec.UpstreamID); err == nil {
					return upstreamFor(u.ID, u.Name, u.UpstreamHost)
				}
			}
		case "apt":
			if d.AptUpstreams != nil {
				if u, err := d.AptUpstreams.GetUpstream(ctx, t, rec.UpstreamID); err == nil {
					return upstreamFor(u.ID, u.Name, u.UpstreamBase)
				}
			}
		case "composer":
			if d.ComposerUpstreams != nil {
				if u, err := d.ComposerUpstreams.GetUpstream(ctx, t, rec.UpstreamID); err == nil {
					return upstreamFor(u.ID, u.Name, u.UpstreamBase)
				}
			}
		case "rpm":
			if d.RPMUpstreams != nil {
				if u, err := d.RPMUpstreams.GetUpstream(ctx, t, rec.UpstreamID); err == nil {
					return upstreamFor(u.ID, u.Name, u.UpstreamBase)
				}
			}
		}
		return nil
	}
	k, ok := fixedUpstreams[rec.Ecosystem]
	if !ok {
		return nil
	}
	if rec.Ecosystem == "npm" && d.Gateway != nil && d.Gateway.Settings != nil {
		if s, err := d.Gateway.Settings.EffectiveSettings(ctx, t); err == nil {
			if raw, _ := s[tenancy.NpmUpstreamSettingsKey].(string); raw != "" {
				if h := hostOf(raw); !strings.EqualFold(h, k.host) {
					return &artifactUpstream{Name: h, Host: h}
				}
			}
		}
	}
	return &artifactUpstream{Name: k.name, Host: k.host, WellKnown: true}
}
