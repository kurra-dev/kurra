package reservations

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Reservation is one reserved name pattern of a hosted registry.
type Reservation struct {
	ID         string `json:"id"`
	RegistryID string `json:"registry_id"`
	TenantID   string `json:"tenant_id"`
	// OrganizationID is the organisation the uniqueness rule spans. It is
	// never returned by the API.
	OrganizationID string              `json:"-"`
	Ecosystem      ecosystem.Ecosystem `json:"ecosystem" swaggertype:"string"`
	// Pattern is what the admin entered; NormalizedPattern is the form that
	// is stored, compared and matched.
	Pattern           string    `json:"pattern"`
	NormalizedPattern string    `json:"normalized_pattern"`
	CreatedBy         string    `json:"created_by"`
	CreatedAt         time.Time `json:"created_at"`
	// TenantOnly is set on a reservation that binds only its own tenant's
	// mirrors: one made without organization authority. Otherwise every
	// mirror of the organization refuses the names it covers.
	TenantOnly bool `json:"tenant_only"`
} //@name Reservation

// ErrNotFound is returned when the reservation (or its registry) does not
// exist for the tenant.
var ErrNotFound = errors.New("reservations: not found")

// ErrNotHosted is returned when reserving on a registry that is not a
// hosted registry.
var ErrNotHosted = errors.New("reservations: only hosted registries have reservations")

// ErrRegistryInactive is returned when reserving on a removed or purged
// registry.
var ErrRegistryInactive = errors.New("reservations: registry is not active")

// ErrOverlap is returned by Add when the new pattern overlaps a reservation
// in the same organisation. It is wrapped by *ConflictError, which says
// which reservation.
var ErrOverlap = errors.New("reservations: pattern overlaps an existing reservation")

// ConflictError is the error Add returns for an overlap.
type ConflictError struct {
	// With is the existing reservation. It may belong to another tenant of
	// the same organisation; callers decide how much of it to disclose.
	With Reservation
}

func (e *ConflictError) Error() string { return ErrOverlap.Error() }
func (e *ConflictError) Unwrap() error { return ErrOverlap }

// Store persists reservations. Methods take the tenant id and treat another
// tenant's rows as absent; only Add looks across the tenants of the
// organisation, to enforce uniqueness.
type Store interface {
	// Add reserves pattern on a hosted registry. The pattern is validated
	// and normalised for the registry's ecosystem (ErrInvalidPattern),
	// and must not overlap any reservation of the same ecosystem that binds
	// the tenant: the organisation-wide ones and the tenant's own TenantOnly
	// ones, including the same registry's (*ConflictError). Another tenant's
	// TenantOnly reservations are ignored. Concurrent overlapping Adds are
	// serialised: one wins, the others get ErrOverlap. The reservation is
	// organisation-wide.
	Add(ctx context.Context, tenantID, registryID, pattern, createdBy string) (Reservation, error)

	// AddForTenant is Add for a TenantOnly reservation, which binds only
	// the tenant's own mirrors.
	AddForTenant(ctx context.Context, tenantID, registryID, pattern, createdBy string) (Reservation, error)

	// List returns a registry's reservations, oldest first. ErrNotFound if
	// the registry is not the tenant's.
	List(ctx context.Context, tenantID, registryID string) ([]Reservation, error)

	// Remove deletes one reservation of the registry. It works in any
	// registry state, so a removed registry's names can be released.
	Remove(ctx context.Context, tenantID, registryID, id string) (Reservation, error)

	// ListForOrgOf returns the reservations of the ecosystem that bind the
	// tenant: the organisation-wide ones and the tenant's own TenantOnly
	// ones. It feeds the mirror deny decision.
	ListForOrgOf(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]Reservation, error)
}

// Decision is the outcome of applying strict mode to a publish.
type Decision struct {
	Allowed bool
	// Reason says why a publish is refused.
	Reason string
	// CoveredBy is the reservation covering the name, if any.
	CoveredBy *Reservation
}

// Decide applies strict mode to publishing name to the hosted registry reg,
// given that registry's own reservations. With strict mode on (the default,
// also when the setting is absent), a name no reservation covers is refused.
func Decide(reg registries.Registry, rs []Reservation, name string) Decision {
	if reg.Kind != registries.KindHosted {
		return Decision{Reason: "only hosted registries accept publishes"}
	}
	for i := range rs {
		if Covers(reg.Ecosystem, rs[i].NormalizedPattern, name) {
			return Decision{Allowed: true, CoveredBy: &rs[i]}
		}
	}
	if reg.StrictMode == nil || *reg.StrictMode {
		return Decision{Reason: "strict mode: the name is not covered by a reservation of this registry"}
	}
	return Decision{Allowed: true}
}

// CheckPublish loads the registry's reservations and applies Decide. The
// hosted publish path calls it before accepting a name.
func CheckPublish(ctx context.Context, s Store, reg registries.Registry, name string) (Decision, error) {
	rs, err := s.List(ctx, reg.TenantID, reg.ID)
	if err != nil {
		return Decision{}, err
	}
	return Decide(reg, rs, name), nil
}
