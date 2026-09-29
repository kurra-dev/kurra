// Package composerupstream is a tenant's configured Composer repository
// upstream — Packagist itself, a private Packagist instance, a
// Satis-generated static repo, one row per real host a tenant wants
// kurra to proxy. See the Composer ecosystem design.
//
// Deliberately a separate package from internal/upstream rather than a
// generalization of it, for the identical reason internal/aptupstream
// is: that package's Store is hostname-claimed (a real docker/helm
// client hardcodes literal "<host>/v2/..." addressing, so each tenant
// upstream needs its own dedicated hostname). Composer's repository URL
// has no such constraint — an arbitrary path prefix under one shared
// kurra host works fine — so this Store is addressed by a tenant-scoped
// slug instead, same shape as aptupstream.Store.
//
// Also deliberately NOT unified with internal/aptupstream into one
// shared "path-addressed tenant upstream" package, even though this is
// now the second one: aptupstream's own doc already names the point to
// do that extraction as "a third path-addressed ecosystem" (RPM/yum is
// planned to be exactly that) — not yet, on a sample size of two.
package composerupstream

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by Store lookups when the requested row doesn't
// exist.
var ErrNotFound = errors.New("composerupstream: not found")

// ErrSlugTaken is returned by CreateUpstream when slug is already used by
// another of this tenant's Composer upstreams. Unlike
// internal/upstream.ErrHostnameTaken, this is a plain per-tenant UNIQUE
// constraint (schema's UNIQUE (tenant_id, slug)) — no separate claim
// table, since there's no cross-tenant or cross-resource-type namespace
// to arbitrate.
var ErrSlugTaken = errors.New("composerupstream: slug already taken")

// KindMirror and KindPublished are Upstream.Kind's two values — see that
// field's doc.
const (
	KindMirror    = "mirror"
	KindPublished = "published"
)

// Upstream is one tenant-configured Composer repository.
type Upstream struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	Name     string `json:"name"`
	// Slug is the URL path segment identifying this upstream within its
	// tenant's own composer routes: GET /composer/{slug}/packages.json .
	// Unique per tenant, not global.
	Slug string `json:"slug"`
	// UpstreamBase is the real repository's base URL, e.g.
	// "https://repo.packagist.org". packages.json and p2/... are
	// resolved relative to this. Meaningless when Kind is
	// KindPublished — kurra is the origin, there's nothing to proxy —
	// but still required and stored as given: there's no clean "N/A"
	// sentinel worth inventing for one column on one row kind, and
	// internal/api/composer.go never reads it once Kind routes to
	// enterprise/composerpublish instead.
	UpstreamBase string `json:"upstream_base"`
	// Kind is KindMirror (kurra proxies UpstreamBase, the only kind that
	// existed before this field did — every pre-existing row backfilled
	// to it) or KindPublished (kurra is the origin: internal/api/composer.go
	// dispatches every request for this upstream to
	// Deps.ComposerPublish.ServePath instead of proxying anything — see
	// that method's doc and the Composer ecosystem design's Group
	// C). One upstream row, one admin resource, dispatched by this
	// column — unlike a fixed-upstream ecosystem's publish extension,
	// there's no separate shadow-check-then-fall-through-to-the-mirror
	// logic for a KindPublished row, since there's no mirror for that
	// specific row to fall through to.
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
} //@name ComposerUpstream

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

// Store persists tenant-configured Composer upstreams.
type Store interface {
	// CreateUpstream creates the row with the given kind (KindMirror or
	// KindPublished — see Upstream.Kind's doc).
	CreateUpstream(ctx context.Context, tenantID, name, slug, upstreamBase, kind string) (Upstream, error)
	// GetUpstreamBySlug resolves the upstream a request's path names —
	// scoped to tenantID since slug is only unique per tenant, not
	// global.
	GetUpstreamBySlug(ctx context.Context, tenantID, slug string) (Upstream, error)
	// GetUpstream is the tenant-scoped point lookup by ID — same
	// ownership posture as aptupstream.Store.GetUpstream: returns
	// ErrNotFound both when id doesn't exist at all and when it belongs
	// to a different tenant, so a caller can never learn a real ID
	// exists in someone else's tenant.
	GetUpstream(ctx context.Context, tenantID, id string) (Upstream, error)
	ListUpstreams(ctx context.Context, tenantID string, filter ListFilter) (UpstreamPage, error)
	// CountUpstreams is the exact row count for a per-tenant upstream
	// quota check — a dedicated count, not len(ListUpstreams results),
	// same reasoning as aptupstream.Store.CountUpstreams.
	CountUpstreams(ctx context.Context, tenantID string) (int, error)
	// DeleteUpstream deletes the upstream row only. It deliberately does
	// not touch internal/credential — upstream_credentials.upstream_id
	// has no DB-level FK to any upstream table (see the apt_upstreams
	// migration's comment), so the caller (internal/api's delete
	// handler) is responsible for deleting any associated credential
	// itself, same as aptupstream.Store.DeleteUpstream.
	DeleteUpstream(ctx context.Context, tenantID, id string) error
}
