// Package upstream is a tenant's configured OCI upstream registry mirror —
// what replaced the operator-set KURRA_OCI_MIRRORS env var: a
// customer defines their own upstreams, each on its own hostname (real
// docker/helm clients require literal "<host>/v2/..." addressing, so
// there's no other way to make many tenants' mirrors independently
// reachable). See the architecture doc.
//
// Deliberately OCI-specific for now — no other ecosystem has OCI's
// per-request-addressing constraint that forces this shape, so there's no
// need yet to generalize this into a cross-ecosystem "tenant upstream"
// concept.
package upstream

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by Store lookups when the requested row doesn't
// exist.
var ErrNotFound = errors.New("upstream: not found")

// ErrHostnameTaken is returned by CreateUpstream when hostname is already
// claimed — by another upstream, or by a tenant-hosted virtual Helm
// registry (enterprise/helmregistry) — see registry_hostname_claims in the
// schema.
var ErrHostnameTaken = errors.New("upstream: hostname already claimed")

// Upstream is one tenant-configured OCI mirror.
type Upstream struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	Name         string    `json:"name"`
	Hostname     string    `json:"hostname"`      // the full hostname clients connect to; unique
	UpstreamHost string    `json:"upstream_host"` // the real registry, e.g. "registry-1.docker.io"
	Ecosystem    string    `json:"ecosystem"`     // "docker" or "helm" — registry.Adapter name / usage label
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

// Store persists tenant-configured upstreams.
type Store interface {
	CreateUpstream(ctx context.Context, tenantID, name, hostname, upstreamHost, ecosystem string) (Upstream, error)
	GetUpstreamByHostname(ctx context.Context, hostname string) (Upstream, error)
	// GetUpstream is the tenant-scoped point lookup by ID — the ownership
	// check any tenant-scoped route naming an upstream by ID (rather than
	// by hostname) needs before acting on it, same posture as
	// DeleteUpstream's own (tenantID, id) scoping. Returns ErrNotFound
	// both when id doesn't exist at all and when it belongs to a
	// different tenant — deliberately indistinguishable, so a caller
	// can never learn a real ID exists in someone else's tenant.
	GetUpstream(ctx context.Context, tenantID, id string) (Upstream, error)
	ListUpstreams(ctx context.Context, tenantID string, filter ListFilter) (UpstreamPage, error)
	// CountUpstreams is the exact row count behind api.HostnameQuotaOK's
	// shared hostname-claim quota check (see enterprise/helmvirtual's
	// identical CountRegistries) — a dedicated count, not len(ListUpstreams
	// results), so quota enforcement stays correct regardless of page size.
	CountUpstreams(ctx context.Context, tenantID string) (int, error)
	DeleteUpstream(ctx context.Context, tenantID, id string) error
}
