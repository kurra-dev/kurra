package reservations

import (
	"context"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// Override records that an administrator accepted shadowing a public package
// with a hosted one: the guardrail does not probe or refuse the name for the
// tenant any more. The npm client cannot send an override flag on publish, so
// the decision is a stored per-name setting that later publishes find.
type Override struct {
	TenantID  string              `json:"tenant_id"`
	Ecosystem ecosystem.Ecosystem `json:"ecosystem" swaggertype:"string"`
	// Name is the normalised name key.
	Name string `json:"name"`
	// OverrideBy is the user or token that set the override and
	// OverrideAt when.
	OverrideBy string    `json:"override_by"`
	OverrideAt time.Time `json:"override_at"`
} //@name ShadowPublicOverride

// OverrideStore persists the guardrail overrides. Every method is scoped to
// one tenant.
type OverrideStore interface {
	// Set records the override. It is idempotent: an existing override is
	// returned unchanged, so the first setter stays on record. ErrInvalidName
	// for a name the ecosystem cannot record.
	Set(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, by string) (Override, error)

	// Get returns the override of the name, if there is one.
	Get(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (Override, bool, error)

	// Remove deletes the override. ErrNotFound if there is none.
	Remove(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (Override, error)

	// List returns the tenant's overrides, ordered by ecosystem and name;
	// ecosystem narrows it when not empty.
	List(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]Override, error)
}
