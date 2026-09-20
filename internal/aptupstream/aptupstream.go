// Package aptupstream is a tenant's configured apt repository upstream —
// Debian main, security updates, a PPA, a vendor repo (download.docker.com,
// ...), one row per real host a tenant wants kurra to proxy. See
// the apt ecosystem design.
//
// Deliberately a separate package from internal/upstream rather than a
// generalization of it: that package's Store is hostname-claimed (a real
// docker/helm client hardcodes literal "<host>/v2/..." addressing, so
// each tenant upstream needs its own dedicated hostname). apt's
// sources.list URI has no such constraint — an arbitrary path prefix
// under one shared kurra host works fine — so this Store is addressed by
// a tenant-scoped slug instead: uniqueness only needs to hold within one
// tenant, not globally, and there's no cross-table hostname-claim ledger
// to coordinate with (contrast internal/upstream.ErrHostnameTaken /
// registry_hostname_claims). If a third path-addressed ecosystem shows
// up later, that's the point to extract a shared "path-addressed tenant
// upstream" package — not yet, on a sample size of one.
package aptupstream

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by Store lookups when the requested row doesn't
// exist.
var ErrNotFound = errors.New("aptupstream: not found")

// ErrSlugTaken is returned by CreateUpstream when slug is already used by
// another of this tenant's apt upstreams. Unlike
// internal/upstream.ErrHostnameTaken, this is a plain per-tenant UNIQUE
// constraint (schema's UNIQUE (tenant_id, slug)) — no separate claim
// table, since there's no cross-tenant or cross-resource-type namespace
// to arbitrate.
var ErrSlugTaken = errors.New("aptupstream: slug already taken")

// Upstream is one tenant-configured apt repository.
type Upstream struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	Name     string `json:"name"`
	// Slug is the URL path segment identifying this upstream within its
	// tenant's own apt routes: GET /apt/{slug}/dists/... . Unique per
	// tenant, not global.
	Slug string `json:"slug"`
	// UpstreamBase is the real repository's base URL, e.g.
	// "https://deb.debian.org/debian" — dists/ and pool/ are resolved
	// relative to this, same as internal/registry/maven's Upstream field.
	UpstreamBase string    `json:"upstream_base"`
	CreatedAt    time.Time `json:"created_at"`
}

// ListFilter narrows ListUpstreams's results. Limit <= 0 means the
// default page size (internal/pagination.DefaultLimit).
type ListFilter struct {
	Cursor string
	Limit  int
}

// UpstreamPage is one page of ListUpstreams's results.
type UpstreamPage struct {
	Records    []Upstream
	NextCursor string
	HasMore    bool
}

// Store persists tenant-configured apt upstreams.
type Store interface {
	CreateUpstream(ctx context.Context, tenantID, name, slug, upstreamBase string) (Upstream, error)
	// GetUpstreamBySlug resolves the upstream a request's path names —
	// scoped to tenantID since slug is only unique per tenant, not
	// global (contrast internal/upstream.GetUpstreamByHostname, which
	// has no tenant to scope by until after the lookup succeeds).
	GetUpstreamBySlug(ctx context.Context, tenantID, slug string) (Upstream, error)
	// GetUpstream is the tenant-scoped point lookup by ID — same
	// ownership posture as internal/upstream.Store.GetUpstream: returns
	// ErrNotFound both when id doesn't exist at all and when it belongs
	// to a different tenant, so a caller can never learn a real ID
	// exists in someone else's tenant.
	GetUpstream(ctx context.Context, tenantID, id string) (Upstream, error)
	ListUpstreams(ctx context.Context, tenantID string, filter ListFilter) (UpstreamPage, error)
	// CountUpstreams is the exact row count for a per-tenant upstream
	// quota check — a dedicated count, not len(ListUpstreams results),
	// same reasoning as internal/upstream.Store.CountUpstreams.
	CountUpstreams(ctx context.Context, tenantID string) (int, error)
	// DeleteUpstream deletes the upstream row only. It deliberately does
	// not touch internal/credential — upstream_credentials.upstream_id
	// has no DB-level cascade onto this table (see the apt_upstreams
	// migration's comment: the column is polymorphic across
	// oci_upstreams and apt_upstreams, so Postgres can't FK it to
	// either), so the caller (internal/api's delete handler) is
	// responsible for deleting any associated credential itself, same
	// fix now needed on internal/upstream's own OCI delete handler.
	DeleteUpstream(ctx context.Context, tenantID, id string) error
}
