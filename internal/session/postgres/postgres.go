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
	db  *bun.DB
	rev *Revocations
	// loginMethod is the login type sessions are signed in under; see
	// RequireLoginMethod.
	loginMethod string
}

// RequireLoginMethod implements session.LoginMethodBound.
func (s *Store) RequireLoginMethod(method string) { s.loginMethod = method }

var _ session.LoginMethodBound = (*Store)(nil)

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database, rev: NewRevocations(database)}
}

// Revocations is the Postgres-backed session.Revocations fence over the
// session_revocations table. It is shared by the Postgres session store
// and injected into the Valkey store, so both fence from the same stamps.
type Revocations struct {
	db *bun.DB
}

// NewRevocations wraps an already-migrated database.
func NewRevocations(database *bun.DB) *Revocations {
	return &Revocations{db: database}
}

func (r *Revocations) StampUser(ctx context.Context, userID string) error {
	return r.stamp(ctx, userID, session.ZeroTenant)
}

func (r *Revocations) StampUserTenant(ctx context.Context, userID, tenantID string) error {
	return r.stamp(ctx, userID, tenantID)
}

func (r *Revocations) stamp(ctx context.Context, userID, tenantID string) error {
	row := &dbSessionRevocation{UserID: userID, TenantID: tenantID, RevokedAt: time.Now()}
	_, err := r.db.NewInsert().Model(row).
		On("CONFLICT (user_id, tenant_id) DO UPDATE").
		Set("revoked_at = GREATEST(srev.revoked_at, EXCLUDED.revoked_at)").
		Exec(ctx)
	return err
}

func (r *Revocations) RevokedAfter(ctx context.Context, userID, tenantID string) (time.Time, time.Time, error) {
	var rows []dbSessionRevocation
	err := r.db.NewSelect().Model(&rows).
		Where("user_id = ?", userID).
		Where("tenant_id IN (?, ?)", session.ZeroTenant, tenantID).
		Scan(ctx)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	var userStamp, tenantStamp time.Time
	for _, row := range rows {
		if row.TenantID == session.ZeroTenant {
			userStamp = row.RevokedAt
		} else {
			tenantStamp = row.RevokedAt
		}
	}
	return userStamp, tenantStamp, nil
}

var _ session.Revocations = (*Revocations)(nil)

// maxUserAgentLen bounds what gets stored — a browser's User-Agent
// header has no protocol-defined limit, and this is metadata for a
// future "list my sessions" screen, not something anything parses.
const maxUserAgentLen = 512

func (s *Store) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time) (string, session.Session, error) {
	return s.create(ctx, userID, tenantID, userAgent, ip, maxLifetime, idleTimeout, authTime, nil)
}

// CreateDerived implements session.DerivedCreator.
func (s *Store) CreateDerived(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, origin session.Origin) (string, session.Session, error) {
	var root *string
	if origin.RootUserID != "" && origin.RootUserID != userID {
		root = &origin.RootUserID
	}
	return s.create(ctx, userID, tenantID, userAgent, ip, maxLifetime, idleTimeout, origin.AuthTime, root)
}

func (s *Store) create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time, root *string) (string, session.Session, error) {
	plaintext, hash, err := session.GenerateSessionID()
	if err != nil {
		return "", session.Session{}, err
	}
	if len(userAgent) > maxUserAgentLen {
		userAgent = userAgent[:maxUserAgentLen]
	}
	// A fresh sign-in has no parent lineage: its auth_time is now. A derived
	// session carries its parent's older auth_time, so it is fenced by any
	// revoke that reached the parent.
	if authTime.IsZero() {
		authTime = time.Now()
	}

	row := &dbSession{
		UserID:        userID,
		TenantID:      tenantID,
		SessionHash:   hash,
		UserAgent:     userAgent,
		IP:            nullableIP(ip),
		AuthTime:      authTime,
		ExpiresAt:     time.Now().Add(maxLifetime),
		IdleTimeoutMS: idleTimeout.Milliseconds(),
		RootUserID:    root,
		LoginMethod:   s.loginMethod,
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
	// A session of another login type than this server signs in with ends
	// here (see session.LoginMethodBound).
	if s.loginMethod != "" && row.LoginMethod != s.loginMethod {
		return auth.Principal{}, session.ErrInvalidSession
	}

	// The revocation fence: a session whose lineage is no newer than a
	// revoke covering it (user-wide, or its tenant) is rejected — this is
	// what makes a revoke a fence rather than a point-in-time sweep, so a
	// session created during the revoke cannot survive it.
	userStamp, tenantStamp, err := s.rev.RevokedAfter(ctx, row.UserID, session.FenceTenant(row.TenantID))
	if err != nil {
		return auth.Principal{}, err
	}
	if !userStamp.Before(row.AuthTime) || !tenantStamp.Before(row.AuthTime) {
		return auth.Principal{}, session.ErrInvalidSession
	}

	// A session derived across users is also fenced by a user-wide revoke of
	// the user whose sign-in it descends from.
	rootUserID := row.UserID
	if row.RootUserID != nil && *row.RootUserID != row.UserID {
		rootUserID = *row.RootUserID
		rootStamp, _, err := s.rev.RevokedAfter(ctx, rootUserID, session.ZeroTenant)
		if err != nil {
			return auth.Principal{}, err
		}
		if !rootStamp.Before(row.AuthTime) {
			return auth.Principal{}, session.ErrInvalidSession
		}
	}

	if row.TenantID == "" {
		var organizationID string
		err := s.db.NewSelect().Table("users").Column("organization_id").
			Where("id = ?", row.UserID).Scan(ctx, &organizationID)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Principal{}, session.ErrInvalidSession
		}
		if err != nil {
			return auth.Principal{}, err
		}
		s.touch(ctx, hash)
		return auth.Principal{
			OrganizationID:    organizationID,
			UserID:            row.UserID,
			SessionID:         row.ID,
			SessionExpiresAt:  row.ExpiresAt,
			SessionAuthTime:   row.AuthTime,
			SessionRootUserID: rootUserID,
		}, nil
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

	s.touch(ctx, hash)

	return auth.Principal{
		TenantID:         row.TenantID,
		OrganizationID:   organizationID,
		UserID:           row.UserID,
		Role:             role,
		RoleID:           roleID,
		SessionID:        row.ID,
		SessionExpiresAt: row.ExpiresAt,
		SessionAuthTime:  row.AuthTime,

		SessionRootUserID: rootUserID,
	}, nil
}

// touch bumps last_seen_at, best-effort: a failure here shouldn't fail a
// request that already authenticated successfully.
func (s *Store) touch(ctx context.Context, hash []byte) {
	_, _ = s.db.NewUpdate().Model((*dbSession)(nil)).
		Set("last_seen_at = now()").
		Where("session_hash = ?", hash).
		Exec(ctx)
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
		Where("(user_id = ? OR root_user_id = ?)", userID, userID).
		Where("revoked_at IS NULL").
		Exec(ctx)
	if err != nil {
		return err
	}
	// The stamp is the fence; the row update above only keeps
	// ListSessionsForUser consistent. A session created after this stamp
	// but during the row update is still fenced by Verify.
	return s.rev.StampUser(ctx, userID)
}

func (s *Store) RevokeAllForUserInTenant(ctx context.Context, userID, tenantID string) error {
	q := s.db.NewUpdate().Model((*dbSession)(nil)).
		Set("revoked_at = now()").
		Where("user_id = ?", userID).
		Where("revoked_at IS NULL")
	if tenantID == "" {
		q = q.Where("tenant_id IS NULL")
	} else {
		q = q.Where("tenant_id = ?", tenantID)
	}
	if _, err := q.Exec(ctx); err != nil {
		return err
	}
	return s.rev.StampUserTenant(ctx, userID, session.FenceTenant(tenantID))
}

func (s *Store) ListSessionsForUser(ctx context.Context, userID string) ([]session.Session, error) {
	var rows []dbSession
	q := s.db.NewSelect().Model(&rows).
		Where("user_id = ?", userID).
		Where("revoked_at IS NULL").
		Where("expires_at > now()")
	if s.loginMethod != "" {
		q = q.Where("login_method = ?", s.loginMethod)
	}
	err := q.OrderExpr("last_seen_at DESC").Scan(ctx)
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
		Where("(user_id = ? OR root_user_id = ?)", userID, userID).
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
var _ session.DerivedCreator = (*Store)(nil)
