package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/reservations"
)

type dbReservation struct {
	bun.BaseModel `bun:"table:registry_reserved_names,alias:rn"`

	ID                string              `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	RegistryID        string              `bun:"registry_id,type:uuid,notnull"`
	TenantID          string              `bun:"tenant_id,type:uuid,notnull"`
	OrganizationID    string              `bun:"organization_id,type:uuid,notnull"`
	Ecosystem         ecosystem.Ecosystem `bun:"ecosystem,notnull"`
	Pattern           string              `bun:"pattern,notnull"`
	PatternNormalized string              `bun:"pattern_normalized,notnull"`
	CreatedBy         string              `bun:"created_by,notnull"`
	CreatedAt         time.Time           `bun:"created_at,notnull,default:now()"`
	TenantOnly        bool                `bun:"tenant_only,notnull,default:false"`
}

func (r dbReservation) toDomain() reservations.Reservation {
	return reservations.Reservation{
		ID:                r.ID,
		RegistryID:        r.RegistryID,
		TenantID:          r.TenantID,
		OrganizationID:    r.OrganizationID,
		Ecosystem:         r.Ecosystem,
		Pattern:           r.Pattern,
		NormalizedPattern: r.PatternNormalized,
		CreatedBy:         r.CreatedBy,
		CreatedAt:         r.CreatedAt,
		TenantOnly:        r.TenantOnly,
	}
}

func toDomainList(rows []dbReservation) []reservations.Reservation {
	out := make([]reservations.Reservation, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out
}
