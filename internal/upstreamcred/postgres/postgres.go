// Package postgres is the PostgreSQL implementation of upstreamcred.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// Store implements upstreamcred.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) Create(ctx context.Context, tenantID string, in upstreamcred.New) (upstreamcred.Credential, error) {
	if err := upstreamcred.Validate(in.Name, in.Description, in.Scheme, in.Username); err != nil {
		return upstreamcred.Credential{}, err
	}
	if err := upstreamcred.ValidateSecret(in.Secret); err != nil {
		return upstreamcred.Credential{}, err
	}
	ciphertext, err := credential.Seal(in.Secret)
	if err != nil {
		return upstreamcred.Credential{}, err
	}

	row := &dbCredential{
		TenantID:         tenantID,
		Name:             in.Name,
		Description:      in.Description,
		Scheme:           in.Scheme,
		Username:         in.Username,
		SecretCiphertext: ciphertext,
	}
	if _, err := s.db.NewInsert().Model(row).Returning(strings.Join(metaColumns, ", ")).Exec(ctx); err != nil {
		if isPgError(err, "23505") {
			return upstreamcred.Credential{}, upstreamcred.ErrNameTaken
		}
		return upstreamcred.Credential{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) Get(ctx context.Context, tenantID, id string) (upstreamcred.Credential, error) {
	row := new(dbCredential)
	err := s.db.NewSelect().Model(row).Column(metaColumns...).
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) || isInvalidUUID(err) {
		return upstreamcred.Credential{}, upstreamcred.ErrNotFound
	}
	if err != nil {
		return upstreamcred.Credential{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) Resolve(ctx context.Context, tenantID, id string) (upstreamcred.Resolved, error) {
	row := new(dbCredential)
	err := s.db.NewSelect().Model(row).
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) || isInvalidUUID(err) {
		return upstreamcred.Resolved{}, upstreamcred.ErrNotFound
	}
	if err != nil {
		return upstreamcred.Resolved{}, err
	}
	return row.toResolved()
}

// List keyset-paginates by (created_at, id).
func (s *Store) List(ctx context.Context, tenantID string, filter upstreamcred.ListFilter) (upstreamcred.Page, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().Model((*dbCredential)(nil)).Column(metaColumns...).
		Where("tenant_id = ? AND deleted_at IS NULL", tenantID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return upstreamcred.Page{}, fmt.Errorf("upstreamcred: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return upstreamcred.Page{}, fmt.Errorf("upstreamcred: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(created_at, id) > (?, ?)", createdAt, id)
	}

	var rows []dbCredential
	if err := q.OrderExpr("created_at ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return upstreamcred.Page{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := upstreamcred.Page{Records: make([]upstreamcred.Credential, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

func (s *Store) Update(ctx context.Context, tenantID, id string, u upstreamcred.Update) (upstreamcred.Credential, error) {
	if u.Secret != nil {
		if err := upstreamcred.ValidateSecret(*u.Secret); err != nil {
			return upstreamcred.Credential{}, err
		}
	}
	var out upstreamcred.Credential
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := new(dbCredential)
		err := tx.NewSelect().Model(row).Column(metaColumns...).
			Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) || isInvalidUUID(err) {
			return upstreamcred.ErrNotFound
		}
		if err != nil {
			return err
		}

		if u.Name != nil {
			row.Name = *u.Name
		}
		if u.Description != nil {
			row.Description = *u.Description
		}
		if u.Scheme != nil {
			row.Scheme = *u.Scheme
		}
		if u.Username != nil {
			row.Username = *u.Username
		}
		if err := upstreamcred.Validate(row.Name, row.Description, row.Scheme, row.Username); err != nil {
			return err
		}
		row.UpdatedAt = time.Now()

		cols := []string{"name", "description", "scheme", "username", "updated_at"}
		if u.Secret != nil {
			ciphertext, err := credential.Seal(*u.Secret)
			if err != nil {
				return err
			}
			row.SecretCiphertext = ciphertext
			cols = append(cols, "secret_ciphertext")
		}
		if _, err := tx.NewUpdate().Model(row).Column(cols...).WherePK().Exec(ctx); err != nil {
			if isPgError(err, "23505") {
				return upstreamcred.ErrNameTaken
			}
			return err
		}
		out = row.toDomain()
		return nil
	})
	return out, err
}

func (s *Store) Delete(ctx context.Context, tenantID, id string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// The row lock serialises with a registry being pointed at this
		// credential: the database trigger takes a share lock on the row.
		row := new(dbCredential)
		err := tx.NewSelect().Model(row).Column("id").
			Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) || isInvalidUUID(err) {
			return upstreamcred.ErrNotFound
		}
		if err != nil {
			return err
		}

		// Removed registries count too: restoring one must not find its
		// credential gone.
		var ids []string
		if err := tx.NewSelect().Table("registries").Column("id").
			Where("tenant_id = ? AND upstream_credential_id = ?", tenantID, id).
			OrderExpr("created_at, id").Scan(ctx, &ids); err != nil {
			return err
		}
		if len(ids) > 0 {
			return &upstreamcred.InUseError{RegistryIDs: ids}
		}

		_, err = tx.NewUpdate().Model((*dbCredential)(nil)).
			Set("deleted_at = now()").
			Set("updated_at = now()").
			Set("secret_ciphertext = ''::bytea").
			Where("id = ?", id).Exec(ctx)
		return err
	})
}

func isPgError(err error, code string) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == code
}

// isInvalidUUID reports a malformed id (22P02): a path parameter that is not
// a uuid names nothing.
func isInvalidUUID(err error) bool { return isPgError(err, "22P02") }

var _ upstreamcred.Store = (*Store)(nil)
