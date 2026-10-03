// Package helmregistry is a tenant-hosted "virtual" Helm registry: unlike
// internal/upstream's mirrors, a Registry has no upstream_host — kurra
// is the origin for whatever's pushed to it, not a cache in front of a
// real one. One hostname serves both the OCI (helm push/pull oci://...)
// and classic (helm repo add, index.yaml) protocols for a given registry
// — see internal/helmvirtual.
package helmregistry

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by Store lookups when the requested row doesn't
// exist.
var ErrNotFound = errors.New("helmregistry: not found")

// ErrHostnameTaken is returned by CreateRegistry when hostname is already
// claimed — by another registry, or by a mirror upstream (internal/upstream)
// — see registry_hostname_claims in the schema.
var ErrHostnameTaken = errors.New("helmregistry: hostname already claimed")

// Registry is one tenant-hosted virtual Helm registry.
type Registry struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	Hostname  string    `json:"hostname"` // the full hostname clients connect to; unique across both this table and oci_upstreams
	CreatedAt time.Time `json:"created_at"`
}

// Store persists tenant-hosted virtual Helm registries.
type Store interface {
	// CreateRegistry returns ErrHostnameTaken if hostname is already
	// claimed by any registry or mirror upstream.
	CreateRegistry(ctx context.Context, tenantID, name, hostname string) (Registry, error)
	GetRegistry(ctx context.Context, tenantID, id string) (Registry, error)
	GetRegistryByHostname(ctx context.Context, hostname string) (Registry, error)
	ListRegistries(ctx context.Context, tenantID string) ([]Registry, error)
	DeleteRegistry(ctx context.Context, tenantID, id string) error
}
