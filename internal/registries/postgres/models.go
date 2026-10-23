package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

type dbRegistry struct {
	bun.BaseModel `bun:"table:registries,alias:r"`

	ID                   string              `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID             string              `bun:"tenant_id,notnull"`
	Ecosystem            ecosystem.Ecosystem `bun:"ecosystem,notnull"`
	Kind                 string              `bun:"kind,notnull"`
	Addressing           string              `bun:"addressing,notnull"`
	Slug                 string              `bun:"slug,notnull"`
	DisplayName          string              `bun:"display_name,notnull"`
	Hostname             *string             `bun:"hostname"`
	Settings             map[string]any      `bun:"settings,type:jsonb,notnull"`
	UpstreamURL          *string             `bun:"upstream_url"`
	UpstreamCredentialID *string             `bun:"upstream_credential_id,type:uuid"`
	RetentionDays        int                 `bun:"retention_days,notnull,default:30"`
	StrictMode           *bool               `bun:"strict_mode"`
	SeedKey              *string             `bun:"seed_key"`
	State                string              `bun:"state,notnull,default:'active'"`
	CreatedAt            time.Time           `bun:"created_at,notnull,default:now()"`
	UpdatedAt            time.Time           `bun:"updated_at,notnull,default:now()"`
	DeletedAt            *time.Time          `bun:"deleted_at"`
	PurgedAt             *time.Time          `bun:"purged_at"`
	ContentDeletedAt     *time.Time          `bun:"content_deleted_at"`
	// TenantRemoved is read with the row, never written.
	TenantRemoved bool `bun:"tenant_removed,scanonly"`
}

func (r dbRegistry) toDomain() registries.Registry {
	return registries.Registry{
		ID:                   r.ID,
		TenantID:             r.TenantID,
		Ecosystem:            r.Ecosystem,
		Kind:                 registries.Kind(r.Kind),
		Addressing:           registries.Addressing(r.Addressing),
		Slug:                 r.Slug,
		DisplayName:          r.DisplayName,
		Hostname:             strVal(r.Hostname),
		Settings:             r.Settings,
		UpstreamURL:          strVal(r.UpstreamURL),
		UpstreamCredentialID: strVal(r.UpstreamCredentialID),
		RetentionDays:        r.RetentionDays,
		StrictMode:           r.StrictMode,
		SeedKey:              strVal(r.SeedKey),
		State:                registries.State(r.State),
		CreatedAt:            r.CreatedAt,
		UpdatedAt:            r.UpdatedAt,
		DeletedAt:            r.DeletedAt,
		PurgedAt:             r.PurgedAt,
		ContentDeletedAt:     r.ContentDeletedAt,
		TenantRemoved:        r.TenantRemoved,
	}
}

func settingsOrEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func strVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
