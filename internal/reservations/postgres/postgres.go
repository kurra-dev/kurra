// Package postgres is the PostgreSQL implementation of reservations.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// Store implements reservations.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store { return &Store{db: database} }

// LockKey names the advisory lock Add holds for an organisation's
// reservations of one ecosystem.
func LockKey(organizationID string, ecosystem ecosystem.Ecosystem) string {
	return "kurra:reservations:" + organizationID + ":" + string(ecosystem)
}

func (s *Store) Add(ctx context.Context, tenantID, registryID, pattern, createdBy string) (reservations.Reservation, error) {
	return s.add(ctx, tenantID, registryID, pattern, createdBy, false)
}

func (s *Store) AddForTenant(ctx context.Context, tenantID, registryID, pattern, createdBy string) (reservations.Reservation, error) {
	return s.add(ctx, tenantID, registryID, pattern, createdBy, true)
}

func (s *Store) add(ctx context.Context, tenantID, registryID, pattern, createdBy string, tenantOnly bool) (reservations.Reservation, error) {
	var out reservations.Reservation
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// FOR SHARE keeps the registry from being removed while the
		// reservation is added.
		var eco, kind, state, orgID string
		err := tx.NewRaw(`SELECT r.ecosystem, r.kind, r.state, t.organization_id
			FROM registries r JOIN tenants t ON t.id = r.tenant_id
			WHERE r.id = ? AND r.tenant_id = ? FOR SHARE OF r`, registryID, tenantID).
			Scan(ctx, &eco, &kind, &state, &orgID)
		if errors.Is(err, sql.ErrNoRows) || isPgError(err, "22P02") {
			return reservations.ErrNotFound
		}
		if err != nil {
			return err
		}
		switch {
		case kind != string(registries.KindHosted):
			return reservations.ErrNotHosted
		case state != string(registries.StateActive):
			return reservations.ErrRegistryInactive
		}
		normalized, err := reservations.NormalizePattern(ecosystem.Ecosystem(eco), pattern)
		if err != nil {
			return err
		}

		// One reservation at a time per organisation and ecosystem, so
		// the overlap check below cannot race another insert.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?, 0))`,
			LockKey(orgID, ecosystem.Ecosystem(eco))); err != nil {
			return err
		}
		var existing []dbReservation
		if err := tx.NewSelect().Model(&existing).
			Where("organization_id = ? AND ecosystem = ?", orgID, eco).
			OrderExpr("created_at, id").Scan(ctx); err != nil {
			return err
		}
		for _, e := range existing {
			// Another tenant's own reservations bind only that tenant.
			if e.TenantOnly && e.TenantID != tenantID {
				continue
			}
			if reservations.Overlaps(ecosystem.Ecosystem(eco), normalized, e.PatternNormalized) {
				return &reservations.ConflictError{With: e.toDomain()}
			}
		}

		row := &dbReservation{
			RegistryID: registryID, TenantID: tenantID, OrganizationID: orgID, Ecosystem: eco,
			Pattern: pattern, PatternNormalized: normalized, CreatedBy: createdBy, TenantOnly: tenantOnly,
		}
		if _, err := tx.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
			if isPgError(err, "23505") {
				return &reservations.ConflictError{}
			}
			return err
		}
		out = row.toDomain()
		return nil
	})
	return out, err
}

func (s *Store) List(ctx context.Context, tenantID, registryID string) ([]reservations.Reservation, error) {
	var exists bool
	err := s.db.NewRaw(`SELECT EXISTS (SELECT 1 FROM registries WHERE id = ? AND tenant_id = ?)`, registryID, tenantID).
		Scan(ctx, &exists)
	if isPgError(err, "22P02") || err == nil && !exists {
		return nil, reservations.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var rows []dbReservation
	if err := s.db.NewSelect().Model(&rows).
		Where("registry_id = ? AND tenant_id = ?", registryID, tenantID).
		OrderExpr("created_at, id").Scan(ctx); err != nil {
		return nil, err
	}
	return toDomainList(rows), nil
}

func (s *Store) Remove(ctx context.Context, tenantID, registryID, id string) (reservations.Reservation, error) {
	row := new(dbReservation)
	res, err := s.db.NewDelete().Model(row).
		Where("id = ? AND registry_id = ? AND tenant_id = ?", id, registryID, tenantID).
		Returning("*").Exec(ctx)
	if isPgError(err, "22P02") {
		return reservations.Reservation{}, reservations.ErrNotFound
	}
	if err != nil {
		return reservations.Reservation{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return reservations.Reservation{}, reservations.ErrNotFound
	}
	return row.toDomain(), nil
}

func (s *Store) ListForOrgOf(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]reservations.Reservation, error) {
	var rows []dbReservation
	err := s.db.NewSelect().Model(&rows).
		Where("organization_id = (SELECT organization_id FROM tenants WHERE id = ?)", tenantID).
		Where("ecosystem = ?", ecosystem).
		Where("NOT tenant_only OR tenant_id = ?", tenantID).
		OrderExpr("created_at, id").Scan(ctx)
	if err != nil {
		return nil, err
	}
	return toDomainList(rows), nil
}

func isPgError(err error, code string) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == code
}

var _ reservations.Store = (*Store)(nil)
