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

// Store persists tenant-configured upstreams.
type Store interface {
	CreateUpstream(ctx context.Context, tenantID, name, hostname, upstreamHost, ecosystem string) (Upstream, error)
	GetUpstreamByHostname(ctx context.Context, hostname string) (Upstream, error)
	ListUpstreams(ctx context.Context, tenantID string) ([]Upstream, error)
	DeleteUpstream(ctx context.Context, tenantID, id string) error
}
