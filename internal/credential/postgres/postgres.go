// Package postgres is the PostgreSQL implementation of credential.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/pagination"
)

// Store implements credential.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) SetCredential(ctx context.Context, tenantID, ecosystem, upstreamID, scheme, username, secret string) (credential.Credential, error) {
	ciphertext, err := credential.Seal(secret)
	if err != nil {
		return credential.Credential{}, err
	}

	row := &dbCredential{
		TenantID:         tenantID,
		Ecosystem:        ecosystem,
		UpstreamID:       strPtr(upstreamID),
		Scheme:           scheme,
		Username:         username,
		SecretCiphertext: ciphertext,
	}

	// Two different partial unique indexes back this upsert (see the
	// upstream_credentials migration) depending on whether this
	// credential is scoped to a specific OCI upstream row or applies to
	// an ecosystem's one fixed upstream — each needs its own conflict
	// target naming the matching WHERE predicate.
	q := s.db.NewInsert().Model(row)
	if upstreamID == "" {
		q = q.On("CONFLICT (tenant_id, ecosystem) WHERE upstream_id IS NULL DO UPDATE")
	} else {
		q = q.On("CONFLICT (upstream_id) WHERE upstream_id IS NOT NULL DO UPDATE")
	}
	q = q.Set("scheme = EXCLUDED.scheme").
		Set("username = EXCLUDED.username").
		Set("secret_ciphertext = EXCLUDED.secret_ciphertext")

	if _, err := q.Returning("*").Exec(ctx); err != nil {
		return credential.Credential{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetCredential(ctx context.Context, tenantID, ecosystem, upstreamID string) (credential.Resolved, error) {
	row := new(dbCredential)
	q := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("ecosystem = ?", ecosystem)
	if upstreamID == "" {
		q = q.Where("upstream_id IS NULL")
	} else {
		q = q.Where("upstream_id = ?", upstreamID)
	}

	if err := q.Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return credential.Resolved{}, credential.ErrNotFound
		}
		return credential.Resolved{}, err
	}
	return row.toResolved()
}

// ListCredentials keyset-paginates by (created_at, id) — id as the
// tiebreaker since created_at alone isn't unique.
func (s *Store) ListCredentials(ctx context.Context, tenantID string, filter credential.ListFilter) (credential.CredentialPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().Model((*dbCredential)(nil)).Where("tenant_id = ?", tenantID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return credential.CredentialPage{}, fmt.Errorf("credential: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return credential.CredentialPage{}, fmt.Errorf("credential: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(created_at, id) > (?, ?)", createdAt, id)
	}

	var rows []dbCredential
	if err := q.OrderExpr("created_at ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return credential.CredentialPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := credential.CredentialPage{Records: make([]credential.Credential, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

func (s *Store) DeleteCredential(ctx context.Context, tenantID, id string) error {
	res, err := s.db.NewDelete().Model((*dbCredential)(nil)).
		Where("id = ?", id).
		Where("tenant_id = ?", tenantID).
		Exec(ctx)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return credential.ErrNotFound
	}
	return nil
}

var _ credential.Store = (*Store)(nil)
