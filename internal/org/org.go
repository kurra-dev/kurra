// Package org is the top-level billing/policy entity: an Organization
// owns many tenants (business units/functions — see internal/tenancy) and
// can enforce settings that override each tenant's own. See
// the architecture doc.
package org

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by Store lookups when the requested row doesn't
// exist.
var ErrNotFound = errors.New("org: not found")

// Organization is the payable entity and settings-override authority
// above tenancy.Tenant.
type Organization struct {
	ID         string
	Name       string
	Slug       string
	MaxTenants int
	Settings   map[string]any
	CreatedAt  time.Time
}

// Store persists organizations.
type Store interface {
	CreateOrganization(ctx context.Context, name, slug string) (Organization, error)
	GetOrganization(ctx context.Context, id string) (Organization, error)
	SetSettings(ctx context.Context, id string, settings map[string]any) error
}
