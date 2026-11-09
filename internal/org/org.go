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
	ID   string `json:"id"`
	Name string `json:"name"`
	// Settings is present in a response only when the caller may read
	// organization settings.
	Settings  map[string]any `json:"settings,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
} //@name Organization

// Store persists organizations. An organization is never deleted.
type Store interface {
	CreateOrganization(ctx context.Context, name string) (Organization, error)
	GetOrganization(ctx context.Context, id string) (Organization, error)
	SetSettings(ctx context.Context, id string, settings map[string]any) error

	// UpdateOrganization renames id.
	UpdateOrganization(ctx context.Context, id, name string) (Organization, error)
}

// ErrMultipleOrganizations is returned by SoleOrganization when the database
// holds more than one live organization.
var ErrMultipleOrganizations = errors.New("org: more than one organization")

// Sole is the Store capability a single-organization deployment (every
// edition but SaaS) starts from.
type Sole interface {
	// SoleOrganization returns the one live organization, creating it with
	// name when there is none. Concurrent callers on an empty database create
	// exactly one. More than one live organization is ErrMultipleOrganizations,
	// with the organizations found (oldest first, at most a few).
	SoleOrganization(ctx context.Context, name string) (Organization, []Organization, error)
}

// SettingsPatcher is the optional Store capability behind PATCH
// /organizations/{o}/settings: merge a partial settings map into the stored
// one atomically, so two writers touching different keys cannot overwrite
// each other.
type SettingsPatcher interface {
	// PatchSettings sets every key of set, deletes every key of remove and
	// leaves all other keys untouched, returning the settings as stored.
	// Returns ErrNotFound if id doesn't exist or is deleted.
	PatchSettings(ctx context.Context, id string, set map[string]any, remove []string) (map[string]any, error)
}
