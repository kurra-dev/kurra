// Package postgres is the PostgreSQL implementation of session.Store,
// built on bun (github.com/uptrace/bun) — the session-cookie analog of
// internal/auth/postgres.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Store implements session.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// maxUserAgentLen bounds what gets stored — a browser's User-Agent
// header has no protocol-defined limit, and this is metadata for a
// future "list my sessions" screen, not something anything parses.
const maxUserAgentLen = 512

func (s *Store) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration) (string, session.Session, error) {
	plaintext, hash, err := session.GenerateSessionID()
	if err != nil {
		return "", session.Session{}, err
	}
	if len(userAgent) > maxUserAgentLen {
		userAgent = userAgent[:maxUserAgentLen]
	}

	row := &dbSession{
		UserID:        userID,
		TenantID:      tenantID,
		SessionHash:   hash,
		UserAgent:     userAgent,
		IP:            nullableIP(ip),
		ExpiresAt:     time.Now().Add(maxLifetime),
		IdleTimeoutMS: idleTimeout.Milliseconds(),
	}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return "", session.Session{}, err
	}

	return plaintext, session.Session{
		ID:         row.ID,
		UserID:     row.UserID,
		TenantID:   row.TenantID,
		CreatedAt:  row.CreatedAt,
		LastSeenAt: row.LastSeenAt,
		ExpiresAt:  row.ExpiresAt,
		UserAgent:  row.UserAgent,
		IP:         ipString(row.IP),
	}, nil
}

// nullableIP maps an unknown (empty) address to NULL; anything else goes to
// the inet column as is, so Postgres rejects a malformed one.
func nullableIP(ip string) *string {
	if ip == "" {
		return nil
	}
	return &ip
}

func ipString(ip *string) string {
	if ip == nil {
		return ""
	}
	return *ip
}

func (s *Store) Verify(ctx context.Context, plaintext string) (auth.Principal, error) {
	hash := session.HashSessionID(plaintext)

	row := new(dbSession)
	err := s.db.NewSelect().Model(row).
		Where("session_hash = ?", hash).
		Where("revoked_at IS NULL").
		Where("expires_at > now()").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Principal{}, session.ErrInvalidSession
	}
	if err != nil {
		return auth.Principal{}, err
	}

	idleTimeout := time.Duration(row.IdleTimeoutMS) * time.Millisecond
	if idleTimeout > 0 && time.Since(row.LastSeenAt) > idleTimeout {
		return auth.Principal{}, session.ErrInvalidSession
	}

	// Resolved live, not cached on the session row — see
	// session.Store.Verify's doc for why. A removed membership (no row
	// at all) invalidates the session the same as an expired one. Joined
	// against roles via role_id: memberships has no role-name column, so
	// the display name comes from the join. role_id itself is selected
	// too, since permission resolution keys off auth.Principal.RoleID,
	// not the name.
	var roleID string
	var role tenancy.Role
	err = s.db.NewSelect().Table("memberships").
		Join("JOIN roles ON roles.id = memberships.role_id").
		ColumnExpr("memberships.role_id, roles.name").
		Where("memberships.user_id = ?", row.UserID).
		Where("memberships.tenant_id = ?", row.TenantID).
		Scan(ctx, &roleID, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Principal{}, session.ErrInvalidSession
	}
	if err != nil {
		return auth.Principal{}, err
	}

	// Resolved via a live join against tenants rather than duplicated
	// onto sessions itself — same as auth/postgres.Store.VerifyToken,
	// avoids drift if a tenant's org ever changed, and doubles as the
	// soft-delete check: a tenant deleted since this session was
	// created invalidates it on its very next use.
	var organizationID string
	err = s.db.NewSelect().Table("tenants").
		Column("organization_id").
		Where("id = ? AND deleted_at IS NULL", row.TenantID).
		Scan(ctx, &organizationID)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Principal{}, session.ErrInvalidSession
	}
	if err != nil {
		return auth.Principal{}, err
	}

	// Best-effort; a failure here shouldn't fail a request that already
	// authenticated successfully.
	_, _ = s.db.NewUpdate().Model((*dbSession)(nil)).
		Set("last_seen_at = now()").
		Where("session_hash = ?", hash).
		Exec(ctx)

	return auth.Principal{
		TenantID:         row.TenantID,
		OrganizationID:   organizationID,
		UserID:           row.UserID,
		Role:             role,
		RoleID:           roleID,
		SessionID:        row.ID,
		SessionExpiresAt: row.ExpiresAt,
	}, nil
}

func (s *Store) Revoke(ctx context.Context, plaintext string) error {
	hash := session.HashSessionID(plaintext)
	_, err := s.db.NewUpdate().Model((*dbSession)(nil)).
		Set("revoked_at = now()").
		Where("session_hash = ?", hash).
		Where("revoked_at IS NULL").
		Exec(ctx)
	return err
}

func (s *Store) RevokeAllForUser(ctx context.Context, userID string) error {
	_, err := s.db.NewUpdate().Model((*dbSession)(nil)).
		Set("revoked_at = now()").
		Where("user_id = ?", userID).
		Where("revoked_at IS NULL").
		Exec(ctx)
	return err
}

func (s *Store) RevokeAllForUserInTenant(ctx context.Context, userID, tenantID string) error {
	_, err := s.db.NewUpdate().Model((*dbSession)(nil)).
		Set("revoked_at = now()").
		Where("user_id = ?", userID).
		Where("tenant_id = ?", tenantID).
		Where("revoked_at IS NULL").
		Exec(ctx)
	return err
}

func (s *Store) ListSessionsForUser(ctx context.Context, userID string) ([]session.Session, error) {
	var rows []dbSession
	err := s.db.NewSelect().Model(&rows).
		Where("user_id = ?", userID).
		Where("revoked_at IS NULL").
		Where("expires_at > now()").
		OrderExpr("last_seen_at DESC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]session.Session, len(rows))
	for i, row := range rows {
		out[i] = session.Session{
			ID:         row.ID,
			UserID:     row.UserID,
			TenantID:   row.TenantID,
			CreatedAt:  row.CreatedAt,
			LastSeenAt: row.LastSeenAt,
			ExpiresAt:  row.ExpiresAt,
			UserAgent:  row.UserAgent,
			IP:         ipString(row.IP),
		}
	}
	return out, nil
}

func (s *Store) RevokeByID(ctx context.Context, id string) error {
	_, err := s.db.NewUpdate().Model((*dbSession)(nil)).
		Set("revoked_at = now()").
		Where("id = ?", id).
		Where("revoked_at IS NULL").
		Exec(ctx)
	return err
}

func (s *Store) RevokeAllForUserExcept(ctx context.Context, userID, exceptID string) error {
	q := s.db.NewUpdate().Model((*dbSession)(nil)).
		Set("revoked_at = now()").
		Where("user_id = ?", userID).
		Where("revoked_at IS NULL")
	if exceptID != "" {
		q = q.Where("id != ?", exceptID)
	}
	_, err := q.Exec(ctx)
	return err
}

func (s *Store) LastSeenForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	var rows []struct {
		UserID     string    `bun:"user_id"`
		LastSeenAt time.Time `bun:"last_seen_at"`
	}
	err := s.db.NewSelect().Model((*dbSession)(nil)).
		ColumnExpr("user_id, MAX(last_seen_at) AS last_seen_at").
		Where("tenant_id = ?", tenantID).
		Where("user_id = ANY(?)", pgdialect.Array(userIDs)).
		Group("user_id").
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		out[r.UserID] = r.LastSeenAt
	}
	return out, nil
}

// SessionsInTable implements session.TableBacked.
func (s *Store) SessionsInTable() bool { return true }

var _ session.Store = (*Store)(nil)
var _ session.TableBacked = (*Store)(nil)
