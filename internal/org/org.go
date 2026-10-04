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
	ID         string `json:"id"`
	Name       string `json:"name"`
	MaxTenants int    `json:"max_tenants"`
	// MaxMembers is the organization's seat limit: the most distinct
	// people it may have as members (plus live invites). 0 means
	// unlimited; a license limit overrides it.
	MaxMembers int            `json:"max_members"`
	Settings   map[string]any `json:"settings,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
} //@name Organization

// Store persists organizations. GetOrganization and every method below
// only ever see/affect live (non-soft-deleted) rows — a soft-deleted
// organization looks exactly like one that never existed, per
// contributing/api.md's "404 never leaks existence" rule.
type Store interface {
	CreateOrganization(ctx context.Context, name string) (Organization, error)
	GetOrganization(ctx context.Context, id string) (Organization, error)
	SetSettings(ctx context.Context, id string, settings map[string]any) error

	// UpdateOrganization renames id.
	UpdateOrganization(ctx context.Context, id, name string) (Organization, error)
	// DeleteOrganization soft-deletes id and, in the same transaction,
	// every tenant currently under it — the non-destructive equivalent
	// of the schema's existing ON DELETE CASCADE. Returns ErrNotFound if
	// id doesn't exist or is already deleted, same convention as
	// credential.Store.DeleteCredential.
	DeleteOrganization(ctx context.Context, id string) error
}
