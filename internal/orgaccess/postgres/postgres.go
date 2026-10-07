// Package postgres is the PostgreSQL implementation of orgaccess.Store.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type dbMembership struct {
	bun.BaseModel `bun:"table:org_memberships,alias:om"`

	UserID         string          `bun:"user_id,pk"`
	OrganizationID string          `bun:"organization_id,pk"`
	Role           tenancy.OrgRole `bun:"role,notnull"`
	CreatedAt      time.Time       `bun:"created_at,notnull,default:now()"`
}

func (m dbMembership) toDomain() orgaccess.Membership {
	return orgaccess.Membership{
		UserID:         m.UserID,
		OrganizationID: m.OrganizationID,
		Role:           m.Role,
		CreatedAt:      m.CreatedAt,
	}
}

// Store implements orgaccess.Store on an already-migrated database.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

var _ orgaccess.Store = (*Store)(nil)

// isInvalidUUID reports Postgres's invalid_text_representation error: an
// id that is not a uuid cannot name any row.
func isInvalidUUID(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "22P02"
}

// LockOwners serializes owner-affecting writes for one organization until
// tx ends. Exported for stores that delete users, whose memberships go
// with them.
func LockOwners(ctx context.Context, tx bun.IDB, organizationID string) error {
	_, err := tx.NewRaw("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "kurra.org_owners:"+organizationID).Exec(ctx)
	return err
}

// CountOwners counts organizationID's owners.
func CountOwners(ctx context.Context, idb bun.IDB, organizationID string) (int, error) {
	var n int
	err := idb.NewRaw("SELECT count(*) FROM org_memberships WHERE organization_id = ? AND role = ?",
		organizationID, tenancy.OrgRoleOwner).Scan(ctx, &n)
	return n, err
}

func (s *Store) GetMembership(ctx context.Context, userID, organizationID string) (orgaccess.Membership, error) {
	row := new(dbMembership)
	err := s.db.NewSelect().Model(row).
		Where("user_id = ?", userID).
		Where("organization_id = ?", organizationID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) || isInvalidUUID(err) {
		return orgaccess.Membership{}, orgaccess.ErrNotFound
	}
	if err != nil {
		return orgaccess.Membership{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListMemberships(ctx context.Context, organizationID string) ([]orgaccess.Membership, error) {
	var rows []dbMembership
	err := s.db.NewSelect().Model(&rows).
		Where("organization_id = ?", organizationID).
		OrderExpr("created_at ASC, user_id ASC").
		Scan(ctx)
	if isInvalidUUID(err) {
		return []orgaccess.Membership{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]orgaccess.Membership, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GrantOrgRole(ctx context.Context, userID, organizationID string, role tenancy.OrgRole) (orgaccess.Membership, tenancy.OrgRole, error) {
	if !orgaccess.ValidRole(role) {
		return orgaccess.Membership{}, "", orgaccess.ErrInvalidRole
	}
	var out orgaccess.Membership
	var previous tenancy.OrgRole
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := LockOwners(ctx, tx, organizationID); err != nil {
			return err
		}
		current := new(dbMembership)
		err := tx.NewSelect().Model(current).
			Where("user_id = ? AND organization_id = ?", userID, organizationID).
			Scan(ctx)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			previous = current.Role
		}
		if previous == tenancy.OrgRoleOwner && role != tenancy.OrgRoleOwner {
			owners, err := CountOwners(ctx, tx, organizationID)
			if err != nil {
				return err
			}
			if owners <= 1 {
				return orgaccess.ErrLastOwner
			}
		}
		row := &dbMembership{UserID: userID, OrganizationID: organizationID, Role: role}
		if _, err := tx.NewInsert().Model(row).
			On("CONFLICT (user_id, organization_id) DO UPDATE").
			Set("role = EXCLUDED.role").
			Returning("*").
			Exec(ctx); err != nil {
			return err
		}
		out = row.toDomain()
		return nil
	})
	if err != nil {
		return orgaccess.Membership{}, "", err
	}
	return out, previous, nil
}

func (s *Store) GrantFirstOwner(ctx context.Context, userID, organizationID string) (orgaccess.Membership, error) {
	var out orgaccess.Membership
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := LockOwners(ctx, tx, organizationID); err != nil {
			return err
		}
		owners, err := CountOwners(ctx, tx, organizationID)
		if err != nil {
			return err
		}
		if owners > 0 {
			return orgaccess.ErrOwnerExists
		}
		row := &dbMembership{UserID: userID, OrganizationID: organizationID, Role: tenancy.OrgRoleOwner}
		if _, err := tx.NewInsert().Model(row).
			On("CONFLICT (user_id, organization_id) DO UPDATE").
			Set("role = EXCLUDED.role").
			Returning("*").
			Exec(ctx); err != nil {
			return err
		}
		out = row.toDomain()
		return nil
	})
	return out, err
}

func (s *Store) RemoveMembership(ctx context.Context, userID, organizationID string) (tenancy.OrgRole, error) {
	var removed tenancy.OrgRole
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := LockOwners(ctx, tx, organizationID); err != nil {
			return err
		}
		current := new(dbMembership)
		err := tx.NewSelect().Model(current).
			Where("user_id = ? AND organization_id = ?", userID, organizationID).
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return orgaccess.ErrNotFound
		}
		if err != nil {
			return err
		}
		if current.Role == tenancy.OrgRoleOwner {
			owners, err := CountOwners(ctx, tx, organizationID)
			if err != nil {
				return err
			}
			if owners <= 1 {
				return orgaccess.ErrLastOwner
			}
		}
		if _, err := tx.NewDelete().Model((*dbMembership)(nil)).
			Where("user_id = ? AND organization_id = ?", userID, organizationID).
			Exec(ctx); err != nil {
			return err
		}
		removed = current.Role
		return nil
	})
	if isInvalidUUID(err) {
		return "", orgaccess.ErrNotFound
	}
	return removed, err
}
