// Package postgres is the PostgreSQL implementation of
// netallowlist.Store.
package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/netallowlist"
	"github.com/kurra-dev/kurra/internal/planlimit"
)

type dbEntry struct {
	bun.BaseModel `bun:"table:private_network_allowlist_entries,alias:pnae"`

	ID             string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	OrganizationID string    `bun:"organization_id,notnull"`
	Prefix         string    `bun:"prefix,notnull"`
	Description    string    `bun:"description,notnull"`
	CreatedBy      *string   `bun:"created_by"`
	CreatedAt      time.Time `bun:"created_at,notnull,default:now()"`

	// CreatedByName is read-only: the creator's display name.
	CreatedByName *string `bun:"created_by_name,scanonly"`
}

func (r dbEntry) toDomain() netallowlist.Entry {
	return netallowlist.Entry{
		ID:             r.ID,
		OrganizationID: r.OrganizationID,
		Prefix:         r.Prefix,
		Description:    r.Description,
		CreatedBy:      strVal(r.CreatedBy),
		CreatedByName:  strVal(r.CreatedByName),
		CreatedAt:      r.CreatedAt,
	}
}

// createdByNameExpr is the creator's display name as far as the core schema
// knows it: the name on their GitHub identity, else their email; NULL without
// a creator. Names held by another login provider (an enterprise SSO
// connection) are filled in by the route layer through the profile resolver,
// so this query touches core tables only.
const createdByNameExpr = `(SELECT COALESCE(
	NULLIF((SELECT max(gi.name) FROM github_identities gi WHERE gi.tenancy_user_id = u.id), ''),
	u.email)
 FROM users u WHERE u.id = pnae.created_by)`

// created_by is a nullable uuid column: a caller with no attributed user
// (e.g. the bootstrap admin token) has an empty netallowlist.Entry.CreatedBy,
// which isn't valid uuid syntax — store it as NULL instead. Mirrors
// internal/auth/postgres/models.go's api_tokens.created_by handling.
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

// Store implements netallowlist.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) AddEntry(ctx context.Context, orgID, prefix, description, createdBy string) (netallowlist.Entry, error) {
	var full dbEntry
	err := planlimit.Insert(ctx, s.db,
		planlimit.Claim{Resource: netallowlist.Resource, Scope: orgID, Limit: netallowlist.MaxEntriesPerOrganization},
		func(ctx context.Context, q bun.IDB) (int, error) {
			return q.NewSelect().Model((*dbEntry)(nil)).Where("pnae.organization_id = ?", orgID).Count(ctx)
		},
		func(ctx context.Context, tx bun.Tx) error {
			row := &dbEntry{OrganizationID: orgID, Prefix: prefix, Description: description, CreatedBy: strPtr(createdBy)}
			if _, err := tx.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
				if isUniqueViolation(err) {
					return netallowlist.ErrPrefixTaken
				}
				return err
			}
			return tx.NewSelect().Model(&full).ColumnExpr("pnae.*").ColumnExpr(createdByNameExpr+" AS created_by_name").
				Where("pnae.id = ?", row.ID).Scan(ctx)
		})
	if err != nil {
		return netallowlist.Entry{}, err
	}
	return full.toDomain(), nil
}

func (s *Store) ListEntries(ctx context.Context, orgID string) ([]netallowlist.Entry, error) {
	var rows []dbEntry
	if err := s.db.NewSelect().Model(&rows).ColumnExpr("pnae.*").ColumnExpr(createdByNameExpr+" AS created_by_name").
		Where("pnae.organization_id = ?", orgID).OrderExpr("pnae.created_at ASC, pnae.id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]netallowlist.Entry, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

// RemoveEntry deletes entryID, scoped to orgID so one organization can
// never remove another's entry by guessing/reusing an id — see
// netallowlist.ErrNotFound's doc on why a wrong-org id and a nonexistent
// one are deliberately indistinguishable.
func (s *Store) RemoveEntry(ctx context.Context, orgID, entryID string) (netallowlist.Entry, error) {
	var row dbEntry
	res, err := s.db.NewDelete().Model(&row).
		Where("id = ?", entryID).
		Where("organization_id = ?", orgID).
		Returning("*").
		Exec(ctx)
	if err != nil {
		return netallowlist.Entry{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return netallowlist.Entry{}, err
	}
	if affected == 0 {
		return netallowlist.Entry{}, netallowlist.ErrNotFound
	}
	return row.toDomain(), nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505) — same helper as internal/upstream/postgres's own.
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ netallowlist.Store = (*Store)(nil)
