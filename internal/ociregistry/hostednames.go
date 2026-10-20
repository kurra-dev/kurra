package ociregistry

import (
	"context"

	"github.com/kurra-dev/kurra/internal/reservations"
)

// HostedNames answers the questions reservations ask about the repositories
// hosted Docker registries hold, across the registries of a tenant's
// organization.
type HostedNames interface {
	// FindHostedRepo returns a repository whose name matches any of globs ("*"
	// matches any run of characters) and that still holds a manifest, live or
	// removed, in a hosted registry of the tenant's organization other than
	// excludeRegistryID. A repository whose manifests were all purged holds
	// nothing. The scope bounds which tenants are searched (see
	// reservations.NameScope).
	FindHostedRepo(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error)
	// RepoPurged reports whether no registry of the tenant holds a manifest,
	// live or removed, in the repository.
	RepoPurged(ctx context.Context, tenantID, repo string) (bool, error)
}
