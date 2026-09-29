// Package rpmupstream is a tenant's configured yum/dnf repository
// upstream — EPEL, Fedora, CentOS/RHEL, a vendor repo, one row per real
// host a tenant wants kurra to proxy. See the RPM ecosystem design.
//
// Deliberately a separate package from internal/upstream rather than a
// generalization of it, for the identical reason internal/aptupstream
// and internal/composerupstream both are: that package's Store is
// hostname-claimed (a real docker/helm client hardcodes literal
// "<host>/v2/..." addressing, so each tenant upstream needs its own
// dedicated hostname). A yum/dnf repository's baseurl has no such
// constraint — an arbitrary path prefix under one shared kurra host
// works fine — so this Store is addressed by a tenant-scoped slug
// instead, same shape as aptupstream.Store/composerupstream.Store.
//
// This is the third path-addressed multi-upstream ecosystem
// (apt, composer, now rpm) — exactly the point internal/aptupstream's
// own doc names as "the point to extract a shared 'path-addressed
// tenant upstream' package". Deliberately NOT done here: extracting a
// shared package is itself a real refactor (three call sites to
// migrate, three sets of tests to re-point) that doesn't block adding
// this ecosystem, and is better done as its own reviewable change once
// there's nothing left to add alongside it. Left as a named follow-up,
// not silently dropped.
package rpmupstream

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by Store lookups when the requested row doesn't
// exist.
var ErrNotFound = errors.New("rpmupstream: not found")

// ErrSlugTaken is returned by CreateUpstream when slug is already used by
// another of this tenant's RPM upstreams. Unlike
// internal/upstream.ErrHostnameTaken, this is a plain per-tenant UNIQUE
// constraint (schema's UNIQUE (tenant_id, slug)) — no separate claim
// table, since there's no cross-tenant or cross-resource-type namespace
// to arbitrate.
var ErrSlugTaken = errors.New("rpmupstream: slug already taken")

// KindMirror and KindPublished are Upstream.Kind's two values — same
// Group C shape as composerupstream.Upstream.Kind, see that field's doc.
const (
	KindMirror    = "mirror"
	KindPublished = "published"
)

// Upstream is one tenant-configured yum/dnf repository.
type Upstream struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	Name     string `json:"name"`
	// Slug is the URL path segment identifying this upstream within its
	// tenant's own rpm routes: GET /rpm/{slug}/repodata/repomd.xml .
	// Unique per tenant, not global.
	Slug string `json:"slug"`
	// UpstreamBase is the real repository's base URL, e.g.
	// "https://download.fedoraproject.org/pub/epel/9/Everything/x86_64".
	// repodata/ and package paths are resolved relative to this.
	// Meaningless when Kind is KindPublished — same "still required,
	// never read for that kind" posture as
	// composerupstream.Upstream.UpstreamBase's doc.
	UpstreamBase string `json:"upstream_base"`
	// Kind is KindMirror (kurra proxies UpstreamBase, the only kind that
	// existed before this field did) or KindPublished (kurra is the
	// origin: internal/api/rpm.go dispatches every request for this
	// upstream to Deps.RPMPublish.ServePath instead of proxying
	// anything — see that method's doc and
	// the RPM ecosystem design's Group C). Same one-row,
	// one-admin-resource shape as composerupstream.Upstream.Kind.
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
} //@name RPMUpstream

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

// Store persists tenant-configured RPM upstreams.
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
