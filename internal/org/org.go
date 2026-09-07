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
// above tenancy.Tenant. Never returned whole today (getOrgSettingsHandler
// only serializes .Settings) — tagged defensively per
// contributing/api.md §1 in case that changes.
type Organization struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Slug       string         `json:"slug"`
	MaxTenants int            `json:"max_tenants"`
	Settings   map[string]any `json:"settings,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
}

// Store persists organizations.
type Store interface {
	CreateOrganization(ctx context.Context, name, slug string) (Organization, error)
	GetOrganization(ctx context.Context, id string) (Organization, error)
	SetSettings(ctx context.Context, id string, settings map[string]any) error
}
