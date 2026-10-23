package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/reservations"
)

type dbEverHosted struct {
	bun.BaseModel `bun:"table:ever_hosted_names,alias:eh"`

	TenantID         string              `bun:"tenant_id,type:uuid,pk"`
	Ecosystem        ecosystem.Ecosystem `bun:"ecosystem,pk"`
	NameKey          string              `bun:"name_key,pk"`
	FirstRegistryID  string              `bun:"first_registry_id,type:uuid,notnull"`
	FirstPublishedAt time.Time           `bun:"first_published_at,notnull,default:now()"`
}

func (r dbEverHosted) toDomain() reservations.EverHosted {
	return reservations.EverHosted{
		TenantID: r.TenantID, Ecosystem: r.Ecosystem, Name: r.NameKey,
		FirstRegistryID: r.FirstRegistryID, FirstPublishedAt: r.FirstPublishedAt,
	}
}

// EverHostedStore implements reservations.EverHostedStore.
type EverHostedStore struct {
	db *bun.DB
}

// NewEverHosted wraps an already-connected, already-migrated database.
func NewEverHosted(database *bun.DB) *EverHostedStore { return &EverHostedStore{db: database} }

func (s *EverHostedStore) RecordPublish(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.EverHosted{}, false, err
	}
	// Insert only if the registry is a hosted registry of this tenant and
	// ecosystem; the primary key makes concurrent first publishes race-safe:
	// one inserts, the others see no row returned.
	row := new(dbEverHosted)
	err = s.db.NewRaw(`INSERT INTO ever_hosted_names (tenant_id, ecosystem, name_key, first_registry_id)
		SELECT r.tenant_id, r.ecosystem, ?, r.id FROM registries r
		WHERE r.id = ? AND r.tenant_id = ? AND r.ecosystem = ? AND r.kind = 'hosted'
		ON CONFLICT (tenant_id, ecosystem, name_key) DO NOTHING
		RETURNING tenant_id, ecosystem, name_key, first_registry_id, first_published_at`,
		key, registryID, tenantID, ecosystem).Scan(ctx, row)
	switch {
	case err == nil:
		return row.toDomain(), true, nil
	case isPgError(err, "22P02"):
		return reservations.EverHosted{}, false, reservations.ErrNotFound
	case !errors.Is(err, sql.ErrNoRows):
		return reservations.EverHosted{}, false, err
	}
	existing := new(dbEverHosted)
	err = s.db.NewSelect().Model(existing).
		Where("tenant_id = ? AND ecosystem = ? AND name_key = ?", tenantID, ecosystem, key).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return reservations.EverHosted{}, false, reservations.ErrNotFound
	}
	if err != nil {
		return reservations.EverHosted{}, false, err
	}
	return existing.toDomain(), false, nil
}

func (s *EverHostedStore) Has(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return false, nil
	}
	return s.db.NewSelect().Model((*dbEverHosted)(nil)).
		Where("tenant_id = ? AND ecosystem = ? AND name_key = ?", tenantID, ecosystem, key).Exists(ctx)
}

func (s *EverHostedStore) List(ctx context.Context, tenantID string, filter reservations.EverHostedFilter) (reservations.EverHostedPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	q := s.db.NewSelect().Model((*dbEverHosted)(nil)).Where("tenant_id = ?", tenantID)
	if filter.Ecosystem != "" {
		q = q.Where("ecosystem = ?", filter.Ecosystem)
	}
	if filter.Cursor != "" {
		fields, err := pagination.Decode(filter.Cursor, 2)
		if err != nil {
			return reservations.EverHostedPage{}, fmt.Errorf("reservations: %w", err)
		}
		q = q.Where("(ecosystem, name_key) > (?, ?)", fields[0], fields[1])
	}
	var rows []dbEverHosted
	if err := q.OrderExpr("ecosystem ASC, name_key ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return reservations.EverHostedPage{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	page := reservations.EverHostedPage{Records: make([]reservations.EverHosted, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(string(last.Ecosystem), last.NameKey)
	}
	return page, nil
}

func (s *EverHostedStore) Remove(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.EverHosted, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.EverHosted{}, reservations.ErrNotFound
	}
	row := new(dbEverHosted)
	res, err := s.db.NewDelete().Model(row).
		Where("tenant_id = ? AND ecosystem = ? AND name_key = ?", tenantID, ecosystem, key).
		Returning("*").Exec(ctx)
	if err != nil {
		return reservations.EverHosted{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return reservations.EverHosted{}, reservations.ErrNotFound
	}
	return row.toDomain(), nil
}

var _ reservations.EverHostedStore = (*EverHostedStore)(nil)
