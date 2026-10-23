package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/reservations"
)

type dbOverride struct {
	bun.BaseModel `bun:"table:shadow_public_overrides,alias:so"`

	TenantID   string              `bun:"tenant_id,type:uuid,pk"`
	Ecosystem  ecosystem.Ecosystem `bun:"ecosystem,pk"`
	NameKey    string              `bun:"name_key,pk"`
	OverrideBy string              `bun:"override_by,notnull"`
	OverrideAt time.Time           `bun:"override_at,notnull,default:now()"`
}

func (r dbOverride) toDomain() reservations.Override {
	return reservations.Override{
		TenantID: r.TenantID, Ecosystem: r.Ecosystem, Name: r.NameKey,
		OverrideBy: r.OverrideBy, OverrideAt: r.OverrideAt,
	}
}

// OverrideStore implements reservations.OverrideStore.
type OverrideStore struct {
	db *bun.DB
}

// NewOverrides wraps an already-connected, already-migrated database.
func NewOverrides(database *bun.DB) *OverrideStore { return &OverrideStore{db: database} }

func (s *OverrideStore) Set(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, by string) (reservations.Override, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.Override{}, err
	}
	row := &dbOverride{TenantID: tenantID, Ecosystem: ecosystem, NameKey: key, OverrideBy: by}
	res, err := s.db.NewInsert().Model(row).On("CONFLICT (tenant_id, ecosystem, name_key) DO NOTHING").Returning("*").Exec(ctx)
	if err != nil {
		return reservations.Override{}, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return row.toDomain(), nil
	}
	existing, ok, err := s.Get(ctx, tenantID, ecosystem, key)
	if err != nil {
		return reservations.Override{}, err
	}
	if !ok {
		// Removed between the insert and the read: record it again.
		return s.Set(ctx, tenantID, ecosystem, key, by)
	}
	return existing, nil
}

func (s *OverrideStore) Get(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.Override, bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.Override{}, false, nil
	}
	row := new(dbOverride)
	err = s.db.NewSelect().Model(row).
		Where("tenant_id = ? AND ecosystem = ? AND name_key = ?", tenantID, ecosystem, key).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.Override{}, false, nil
	}
	if err != nil {
		return reservations.Override{}, false, err
	}
	return row.toDomain(), true, nil
}

func (s *OverrideStore) Remove(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.Override, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.Override{}, reservations.ErrNotFound
	}
	row := new(dbOverride)
	res, err := s.db.NewDelete().Model(row).
		Where("tenant_id = ? AND ecosystem = ? AND name_key = ?", tenantID, ecosystem, key).
		Returning("*").Exec(ctx)
	if err != nil {
		return reservations.Override{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return reservations.Override{}, reservations.ErrNotFound
	}
	return row.toDomain(), nil
}

func (s *OverrideStore) List(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]reservations.Override, error) {
	q := s.db.NewSelect().Model((*dbOverride)(nil)).Where("tenant_id = ?", tenantID)
	if ecosystem != "" {
		q = q.Where("ecosystem = ?", ecosystem)
	}
	var rows []dbOverride
	if err := q.OrderExpr("ecosystem ASC, name_key ASC").Scan(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]reservations.Override, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

var _ reservations.OverrideStore = (*OverrideStore)(nil)
