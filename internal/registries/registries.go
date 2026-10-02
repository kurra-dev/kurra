// Package registries is a tenant's named package registries: each is
// either a mirror of an upstream or a hosted origin, with its own slug,
// settings and lifecycle. Not to be confused with internal/registry, the
// per-ecosystem protocol adapter package.
package registries

import (
	"context"
	"errors"
	"time"
)

// Ecosystem names match the internal/registry adapter names, except OCI,
// which kurra calls "docker".
const (
	NPM       = "npm"
	PyPI      = "pypi"
	Maven     = "maven"
	NuGet     = "nuget"
	Go        = "go"
	Cargo     = "cargo"
	RubyGems  = "rubygems"
	Composer  = "composer"
	Terraform = "terraform"
	Apt       = "apt"
	RPM       = "rpm"
	Docker    = "docker"
	Helm      = "helm"
)

// Ecosystems lists every ecosystem a registry can have. The migration's
// check constraint repeats it; TestEcosystemCheckMatchesList in the postgres
// package keeps them in step.
var Ecosystems = []string{
	NPM, PyPI, Maven, NuGet, Go, Cargo, RubyGems, Composer,
	Terraform, Apt, RPM, Docker, Helm,
}

// Kind is what a registry is.
type Kind string

const (
	KindMirror Kind = "mirror"
	KindHosted Kind = "hosted"
)

// State is a registry's lifecycle state.
type State string

const (
	StateActive State = "active"
	// StateRemoved is a soft delete: the registry serves nothing. The row
	// stays so the slug is never reused.
	StateRemoved State = "removed"
)

// Addressing is how clients reach a registry.
type Addressing string

const (
	// AddressingPath serves at /<ecosystem>/<slug>/...
	AddressingPath Addressing = "path"
	// AddressingHostname serves at <slug>.<base domain>.
	AddressingHostname Addressing = "hostname"
)

// SettingHelmOCI marks a helm registry as an OCI registry (hostname
// addressed) rather than a classic chart repository (path addressed).
const SettingHelmOCI = "oci"

// ValidEcosystem reports whether e is a known ecosystem.
func ValidEcosystem(e string) bool {
	for _, known := range Ecosystems {
		if e == known {
			return true
		}
	}
	return false
}

// AddressingFor decides how a registry of ecosystem is addressed.
// OCI and Terraform need a host of their own (OCI fixes /v2/ at the host
// root, Terraform discovery is per host); everything else shares the
// path-prefixed API host. Helm depends on its settings. The second result
// is false for an unknown ecosystem.
func AddressingFor(ecosystem string, settings map[string]any) (Addressing, bool) {
	switch ecosystem {
	case Docker, Terraform:
		return AddressingHostname, true
	case Helm:
		if oci, _ := settings[SettingHelmOCI].(bool); oci {
			return AddressingHostname, true
		}
		return AddressingPath, true
	}
	if ValidEcosystem(ecosystem) {
		return AddressingPath, true
	}
	return "", false
}

// Registry is one registry of a tenant. The identity fields (tenant,
// ecosystem, kind, addressing, slug, hostname) never change after creation;
// lockfiles record the registry's URL.
type Registry struct {
	ID          string     `json:"id"`
	TenantID    string     `json:"tenant_id"`
	Ecosystem   string     `json:"ecosystem"`
	Kind        Kind       `json:"kind"`
	Addressing  Addressing `json:"addressing"`
	Slug        string     `json:"slug"`
	DisplayName string     `json:"display_name"`
	// Hostname is the full public host for hostname-addressed registries,
	// empty otherwise. Create derives it from the slug and base domain.
	Hostname string         `json:"hostname,omitempty"`
	Settings map[string]any `json:"settings"`
	// UpstreamURL is set for mirrors only.
	UpstreamURL string `json:"upstream_url,omitempty"`
	// UpstreamCredentialID optionally names the credential a mirror
	// authenticates upstream with: an internal/upstreamcred credential of
	// the same tenant.
	UpstreamCredentialID string     `json:"upstream_credential_id,omitempty"`
	State                State      `json:"state"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
	DeletedAt            *time.Time `json:"deleted_at,omitempty"`
} //@name Registry

// ErrNotFound is returned when no live registry matches.
var ErrNotFound = errors.New("registries: not found")

// ErrConflict is returned by Create when the slug (or hostname) is taken.
// Slugs are never reused, so removed registries still hold theirs.
var ErrConflict = errors.New("registries: slug already in use")

// ErrInvalid is returned by Create for a registry that breaks a structural
// rule (unknown ecosystem or kind, mirror without an upstream URL, ...).
var ErrInvalid = errors.New("registries: invalid registry")

// ErrAddressingChange is returned by Update when new settings would change
// how the registry is addressed.
var ErrAddressingChange = errors.New("registries: settings would change the registry's addressing")

// ErrState is returned when a lifecycle change does not apply to the
// registry's current state (removing a removed registry, ...).
var ErrState = errors.New("registries: registry is in the wrong state for this change")

// ListFilter narrows List. Limit <= 0 means the default page size. An
// empty State lists active registries only.
type ListFilter struct {
	Ecosystem string
	Kind      Kind
	State     State
	Cursor    string
	Limit     int
}

// Page is one page of List results.
type Page struct {
	Records    []Registry
	NextCursor string
	HasMore    bool
}

// Update changes the mutable fields; nil leaves a field as is. There is no
// slug field: slugs are immutable.
type Update struct {
	DisplayName *string
	Settings    map[string]any
	// UpstreamURL applies to mirrors only.
	UpstreamURL          *string
	UpstreamCredentialID *string
}

// Store persists registries. Every tenant-scoped method takes the tenant id
// and treats another tenant's registry as absent.
type Store interface {
	// Create validates the slug, inserts r (ID, Addressing, Hostname,
	// timestamps and State are filled in) and returns the stored row.
	// Concurrent creates of the same slug are safe: one wins, the rest get
	// ErrConflict. A hostname-addressed registry without a configured base
	// domain gets ErrBaseDomainNotConfigured.
	Create(ctx context.Context, r Registry) (Registry, error)

	// Get and GetBySlug find live (not removed) registries only, which is
	// what request resolution needs. GetAny also finds removed ones, for
	// the admin API.
	Get(ctx context.Context, tenantID, id string) (Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (Registry, error)
	GetBySlug(ctx context.Context, tenantID, ecosystem, slug string) (Registry, error)

	// GetByHostname resolves a hostname-addressed registry across all
	// tenants, for host-based request routing.
	GetByHostname(ctx context.Context, hostname string) (Registry, error)

	List(ctx context.Context, tenantID string, filter ListFilter) (Page, error)
	Update(ctx context.Context, tenantID, id string, u Update) (Registry, error)

	// Remove soft-deletes an active registry: state becomes removed and
	// the row (and its slug) is kept. ErrState if it is not active.
	Remove(ctx context.Context, tenantID, id string) (Registry, error)
}
