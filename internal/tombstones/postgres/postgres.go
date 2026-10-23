// Package postgres implements tombstones.Store over registry_tombstones.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

type dbTombstone struct {
	bun.BaseModel `bun:"table:registry_tombstones,alias:ts"`

	ID         string              `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string              `bun:"tenant_id,type:uuid,notnull"`
	RegistryID string              `bun:"registry_id,type:uuid,notnull"`
	Ecosystem  ecosystem.Ecosystem `bun:"ecosystem,notnull"`
	NameKey    string              `bun:"name_key,notnull"`
	VersionKey string              `bun:"version_key,notnull"`
	Kind       string              `bun:"kind,notnull"`
	Reason     string              `bun:"reason,notnull"`
	CreatedBy  string              `bun:"created_by,notnull"`
	CreatedAt  time.Time           `bun:"created_at,notnull,default:now()"`
}

func (r dbTombstone) toDomain() tombstones.Tombstone {
	return tombstones.Tombstone{
		ID: r.ID, TenantID: r.TenantID, RegistryID: r.RegistryID, Ecosystem: r.Ecosystem,
		NameKey: r.NameKey, VersionKey: r.VersionKey, Kind: tombstones.Kind(r.Kind),
		Reason: r.Reason, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt,
	}
}

// Store implements tombstones.Store.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store { return &Store{db: database} }

// keys canonicalises the name and version of a call.
func keys(ecosystem ecosystem.Ecosystem, name, version string) (nameKey, versionKey string, err error) {
	if nameKey, err = tombstones.CanonicalName(ecosystem, name); err != nil {
		return "", "", fmt.Errorf("%w: %w", tombstones.ErrInvalidName, err)
	}
	versionKey, err = tombstones.CanonicalVersion(ecosystem, version)
	return nameKey, versionKey, err
}

func (s *Store) Add(ctx context.Context, tenantID, registryID string, ecosystem ecosystem.Ecosystem, name, version string, kind tombstones.Kind, reason, createdBy string) (tombstones.Tombstone, bool, error) {
	return Add(ctx, s.db, tenantID, registryID, ecosystem, name, version, kind, reason, createdBy)
}

// Add is Store.Add on any bun connection, so a package store can write the
// tombstone in the same transaction as the state change it records.
func Add(ctx context.Context, db bun.IDB, tenantID, registryID string, eco ecosystem.Ecosystem, name, version string, kind tombstones.Kind, reason, createdBy string) (tombstones.Tombstone, bool, error) {
	if !kind.Valid() {
		return tombstones.Tombstone{}, false, tombstones.ErrInvalidKind
	}
	nameKey, versionKey, err := keys(eco, name, version)
	if err != nil {
		return tombstones.Tombstone{}, false, err
	}
	// The insert is guarded by the registry belonging to the tenant with
	// this ecosystem. The unique key makes concurrent adds race-safe: one
	// inserts and the rest update (xmax is zero only for an inserted row).
	// The update can only raise removed to purged, which the trigger also
	// enforces.
	var row struct {
		ID         string
		TenantID   string
		RegistryID string
		Ecosystem  ecosystem.Ecosystem
		NameKey    string
		VersionKey string
		Kind       string
		Reason     string
		CreatedBy  string
		CreatedAt  time.Time
		Created    bool
	}
	err = db.NewRaw(`INSERT INTO registry_tombstones
			(tenant_id, registry_id, ecosystem, name_key, version_key, kind, reason, created_by)
		SELECT r.tenant_id, r.id, r.ecosystem, ?, ?, ?, ?, ?
		FROM registries r WHERE r.id = ? AND r.tenant_id = ? AND r.ecosystem = ?
		ON CONFLICT (registry_id, name_key, version_key) DO UPDATE
			SET kind = CASE WHEN EXCLUDED.kind = 'purged' THEN 'purged' ELSE registry_tombstones.kind END
		RETURNING id, tenant_id, registry_id, ecosystem, name_key, version_key, kind, reason, created_by, created_at,
			(xmax = 0) AS created`,
		nameKey, versionKey, string(kind), reason, createdBy, registryID, tenantID, eco).Scan(ctx, &row)
	switch {
	case errors.Is(err, sql.ErrNoRows), isPgError(err, "22P02"):
		return tombstones.Tombstone{}, false, tombstones.ErrNotFound
	case err != nil:
		return tombstones.Tombstone{}, false, err
	}
	return dbTombstone{
		ID: row.ID, TenantID: row.TenantID, RegistryID: row.RegistryID, Ecosystem: row.Ecosystem,
		NameKey: row.NameKey, VersionKey: row.VersionKey, Kind: row.Kind,
		Reason: row.Reason, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt,
	}.toDomain(), row.Created, nil
}

func (s *Store) IsTombstoned(ctx context.Context, tenantID, registryID string, ecosystem ecosystem.Ecosystem, name, version string) (bool, error) {
	return IsTombstoned(ctx, s.db, tenantID, registryID, ecosystem, name, version)
}

// IsTombstoned is Store.IsTombstoned on any bun connection.
func IsTombstoned(ctx context.Context, db bun.IDB, tenantID, registryID string, ecosystem ecosystem.Ecosystem, name, version string) (bool, error) {
	nameKey, versionKey, err := keys(ecosystem, name, version)
	if errors.Is(err, tombstones.ErrNotTombstonable) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return db.NewSelect().Model((*dbTombstone)(nil)).
		Where("tenant_id = ? AND registry_id = ? AND name_key = ? AND version_key = ?", tenantID, registryID, nameKey, versionKey).
		Exists(ctx)
}

func (s *Store) ClearRemoved(ctx context.Context, tenantID, registryID string, ecosystem ecosystem.Ecosystem, name, version string) (bool, error) {
	return ClearRemoved(ctx, s.db, tenantID, registryID, ecosystem, name, version)
}

// ClearRemoved is Store.ClearRemoved on any bun connection.
func ClearRemoved(ctx context.Context, db bun.IDB, tenantID, registryID string, ecosystem ecosystem.Ecosystem, name, version string) (bool, error) {
	nameKey, versionKey, err := keys(ecosystem, name, version)
	if errors.Is(err, tombstones.ErrNotTombstonable) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	res, err := db.NewDelete().Model((*dbTombstone)(nil)).
		Where("tenant_id = ? AND registry_id = ? AND name_key = ? AND version_key = ? AND kind = ?",
			tenantID, registryID, nameKey, versionKey, string(tombstones.KindRemoved)).Exec(ctx)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) List(ctx context.Context, tenantID, registryID string, filter tombstones.Filter) (tombstones.Page, error) {
	if filter.Kind != "" && !filter.Kind.Valid() {
		return tombstones.Page{}, tombstones.ErrInvalidKind
	}
	var eco ecosystem.Ecosystem
	err := s.db.NewSelect().Model((*registryRow)(nil)).Column("ecosystem").
		Where("id = ? AND tenant_id = ?", registryID, tenantID).Scan(ctx, &eco)
	if errors.Is(err, sql.ErrNoRows) || isPgError(err, "22P02") {
		return tombstones.Page{}, tombstones.ErrNotFound
	}
	if err != nil {
		return tombstones.Page{}, err
	}

	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	q := s.db.NewSelect().Model((*dbTombstone)(nil)).
		Where("tenant_id = ? AND registry_id = ?", tenantID, registryID)
	if filter.Kind != "" {
		q = q.Where("kind = ?", string(filter.Kind))
	}
	if filter.Name != "" {
		nameKey, err := tombstones.CanonicalName(eco, filter.Name)
		if err != nil {
			return tombstones.Page{}, nil
		}
		q = q.Where("name_key = ?", nameKey)
	}
	if filter.Cursor != "" {
		fields, err := pagination.Decode(filter.Cursor, 2)
		if err != nil {
			return tombstones.Page{}, fmt.Errorf("tombstones: %w", err)
		}
		q = q.Where("(name_key, version_key) > (?, ?)", fields[0], fields[1])
	}
	var rows []dbTombstone
	if err := q.OrderExpr("name_key ASC, version_key ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return tombstones.Page{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	page := tombstones.Page{Records: make([]tombstones.Tombstone, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.NameKey, last.VersionKey)
	}
	return page, nil
}

// registryRow reads the ecosystem of a registry.
type registryRow struct {
	bun.BaseModel `bun:"table:registries,alias:r"`

	ID        string              `bun:"id,pk,type:uuid"`
	TenantID  string              `bun:"tenant_id,type:uuid"`
	Ecosystem ecosystem.Ecosystem `bun:"ecosystem"`
}

func isPgError(err error, code string) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == code
}

var _ tombstones.Store = (*Store)(nil)
