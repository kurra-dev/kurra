// Package postgres is the PostgreSQL implementation of auth.TokenStore,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/shardmap"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Store implements auth.TokenStore against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db   *bun.DB
	rbac rbac.Store

	principals *principalCache
	// lastUsed debounces the last_used_at write: token id -> time of the
	// last write attempt on this instance.
	lastUsed *shardmap.Map[time.Time]
	// lastUsedWrites tracks the writes in flight, for tests.
	lastUsedWrites sync.WaitGroup
}

// New wraps an already-connected, already-migrated database. rbacStore
// resolves a `role` request field to a role_id — a system role, or one
// of tenantID's own custom roles — see
// rbac.Store.ResolveRoleForTenant's doc.
//
// New adds a query hook to database that invalidates the store's cache of
// verified tokens whenever a statement run through database writes what a
// verification reads, so every store sharing database keeps it correct.
// Call it before database serves queries.
func New(database *bun.DB, rbacStore rbac.Store) *Store {
	s := &Store{
		db:         database,
		rbac:       rbacStore,
		principals: newPrincipalCache(),
		lastUsed:   shardmap.New[time.Time](shardmap.DefaultShards),
	}
	database.AddQueryHook(writeWatcher{s.principals})
	return s
}

// InvalidatePrincipals drops every cached verification, for a change made
// by another instance. It implements invalidation.PrincipalsTarget.
func (s *Store) InvalidatePrincipals() { s.principals.invalidate() }

// InvalidateTokenPrincipal drops one token's cached verification, by its
// hex-encoded hash, for a change made by another instance. Anything but a
// token hash drops every one. It implements invalidation.PrincipalsTarget.
func (s *Store) InvalidateTokenPrincipal(tokenHash string) {
	raw, err := hex.DecodeString(tokenHash)
	if err != nil || len(raw) != sha256.Size {
		s.principals.invalidate()
		return
	}
	s.principals.invalidateToken(string(raw))
}

// NotifyPrincipalChanges sets fn to be called after a write through this
// instance invalidates its cached verifications, so the other instances can
// be told. fn runs on its own goroutine and calls are coalesced.
func (s *Store) NotifyPrincipalChanges(fn func()) { s.principals.notify.Store(&fn) }

// NotifyTokenPrincipalChanges sets fn to be called, on its own goroutine,
// with a token's hex-encoded hash after a write through this instance
// changes that token alone. Until it is set, such a write is notified
// through NotifyPrincipalChanges's fn instead.
func (s *Store) NotifyTokenPrincipalChanges(fn func(tokenHash string)) {
	s.principals.notifyToken.Store(&fn)
}

func (s *Store) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	return s.createToken(ctx, tenantID, name, role, createdBy, nil, nil)
}

// CreateTokenWithExpiry implements auth.TokenExpirer.
func (s *Store) CreateTokenWithExpiry(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt time.Time) (auth.Token, error) {
	return s.createToken(ctx, tenantID, name, role, createdBy, &expiresAt, nil)
}

// CreateScopedToken implements auth.ScopedTokenCreator.
func (s *Store) CreateScopedToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt *time.Time, scope auth.TokenScope) (auth.Token, error) {
	return s.createToken(ctx, tenantID, name, role, createdBy, expiresAt, &scope)
}

// validateScope checks scope's shape. No registries under "all" and at least
// one under "selected" are the only valid combinations: choosing none is how
// a caller asks for "all", so the store never holds an empty selection.
func validateScope(scope auth.TokenScope) error {
	switch scope.RegistryScope {
	case auth.RegistryScopeAll:
		if len(scope.RegistryIDs) > 0 {
			return errors.New("auth: registry_ids must be empty when registry_scope is \"all\"")
		}
	case auth.RegistryScopeSelected:
		if len(scope.RegistryIDs) == 0 {
			return errors.New("auth: registry_scope \"selected\" needs at least one registry")
		}
	default:
		return fmt.Errorf("auth: unknown registry_scope %q", scope.RegistryScope)
	}
	return nil
}

// createToken mints a token; a nil scope snapshots the role's current
// permissions and reaches every registry.
func (s *Store) createToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt *time.Time, scope *auth.TokenScope) (auth.Token, error) {
	plaintext, hash, err := auth.GenerateToken()
	if err != nil {
		return auth.Token{}, err
	}

	resolved, err := s.rbac.ResolveRoleForTenant(ctx, tenantID, string(role))
	if err != nil {
		return auth.Token{}, fmt.Errorf("resolve role %q for tenant %q: %w", role, tenantID, err)
	}
	roleID := resolved.ID

	if scope == nil {
		perms, err := s.rbac.PermissionsForRole(ctx, roleID)
		if err != nil {
			return auth.Token{}, fmt.Errorf("resolve permissions for role %q: %w", role, err)
		}
		scope = &auth.TokenScope{Permissions: sortedKeys(perms), RegistryScope: auth.RegistryScopeAll}
	}
	if err := validateScope(*scope); err != nil {
		return auth.Token{}, err
	}

	row := &apiToken{
		TenantID:      tenantID,
		Name:          name,
		TokenHash:     hash,
		RoleID:        roleID,
		CreatedBy:     strPtr(createdBy),
		ExpiresAt:     expiresAt,
		RegistryScope: string(scope.RegistryScope),
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		return insertToken(ctx, tx, row, *scope)
	})
	if err != nil {
		return auth.Token{}, err
	}

	return auth.Token{
		ID:        row.ID,
		TenantID:  row.TenantID,
		Name:      row.Name,
		Role:      role, // the validated input, not a re-read of the row
		Plaintext: plaintext,
		CreatedAt: row.CreatedAt,
		ExpiresAt: row.ExpiresAt,
		CreatedBy: createdBy,
		Scope:     normalizedScope(*scope),
	}, nil
}

// insertToken writes row and its scope inside tx. A token's scope rows are
// written here, once, and never changed after, which is why minting
// invalidates no cached verification.
func insertToken(ctx context.Context, tx bun.Tx, row *apiToken, scope auth.TokenScope) error {
	if _, err := tx.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return err
	}
	if len(scope.Permissions) > 0 {
		perms := make([]apiTokenPermission, len(scope.Permissions))
		for i, key := range scope.Permissions {
			perms[i] = apiTokenPermission{TokenID: row.ID, PermissionKey: key}
		}
		if _, err := tx.NewInsert().Model(&perms).Exec(ctx); err != nil {
			return err
		}
	}
	if len(scope.RegistryIDs) > 0 {
		regs := make([]apiTokenRegistry, len(scope.RegistryIDs))
		for i, id := range scope.RegistryIDs {
			regs[i] = apiTokenRegistry{TokenID: row.ID, TenantID: row.TenantID, RegistryID: id}
		}
		if _, err := tx.NewInsert().Model(&regs).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// normalizedScope returns scope with sorted, non-nil lists so JSON never
// renders null and responses are stable.
func normalizedScope(scope auth.TokenScope) auth.TokenScope {
	perms := append([]string{}, scope.Permissions...)
	ids := append([]string{}, scope.RegistryIDs...)
	sort.Strings(perms)
	sort.Strings(ids)
	return auth.TokenScope{Permissions: perms, RegistryScope: scope.RegistryScope, RegistryIDs: ids}
}

func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// loadScopes returns each token's scope, keyed by token id.
func (s *Store) loadScopes(ctx context.Context, rows []apiToken) (map[string]auth.TokenScope, error) {
	scopes := make(map[string]auth.TokenScope, len(rows))
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
		scopes[r.ID] = auth.TokenScope{RegistryScope: auth.RegistryScope(r.RegistryScope)}
	}
	if len(ids) == 0 {
		return scopes, nil
	}

	var perms []apiTokenPermission
	if err := s.db.NewSelect().Model(&perms).Where("token_id = ANY(?)", pgdialect.Array(ids)).Scan(ctx); err != nil {
		return nil, err
	}
	var regs []apiTokenRegistry
	if err := s.db.NewSelect().Model(&regs).Where("token_id = ANY(?)", pgdialect.Array(ids)).Scan(ctx); err != nil {
		return nil, err
	}
	for _, p := range perms {
		sc := scopes[p.TokenID]
		sc.Permissions = append(sc.Permissions, p.PermissionKey)
		scopes[p.TokenID] = sc
	}
	for _, r := range regs {
		sc := scopes[r.TokenID]
		sc.RegistryIDs = append(sc.RegistryIDs, r.RegistryID)
		scopes[r.TokenID] = sc
	}
	for id, sc := range scopes {
		scopes[id] = normalizedScope(sc)
	}
	return scopes, nil
}

// roleNameByID resolves roleID's name in the roles table — the display
// name for a token, sourced from the role_id join rather than a stored
// enum value; VerifyToken/ListTokens's role display comes from here. A
// role_id the roles table doesn't recognize (shouldn't happen — the FK
// constraint prevents it) is an error, not a silent "": there's no enum
// column to fall back to.
func roleNameByID(ctx context.Context, database *bun.DB, roleID string) (tenancy.Role, error) {
	var name string
	err := database.NewSelect().Table("roles").Column("name").Where("id = ?", roleID).Scan(ctx, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("role_id %q: %w", roleID, sql.ErrNoRows)
	}
	if err != nil {
		return "", err
	}
	return tenancy.Role(name), nil
}

// VerifyToken serves a token verified in the last principalCacheTTL from
// memory, still refusing it from its expiry on. Every other verification,
// including every refusal, reads the database.
func (s *Store) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	if !auth.HasTokenPrefix(plaintext) {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	hash := auth.HashToken(plaintext)
	principal, err := s.principals.get(ctx, string(hash), func(ctx context.Context) (auth.Principal, *time.Time, error) {
		return s.lookupToken(ctx, hash)
	})
	if err != nil {
		return auth.Principal{}, err
	}
	s.touchLastUsed(ctx, principal.TokenID)
	return principal, nil
}

// lastUsedInterval is the debounce window for last_used_at, in memory and in
// the UPDATE's own condition, so a token's last use is accurate to within it.
const lastUsedInterval = time.Minute

// lastUsedTimeout bounds the best-effort write.
const lastUsedTimeout = 3 * time.Second

// touchLastUsed records tokenID's use at most once a lastUsedInterval per
// instance, on its own goroutine: a failure never fails the request, and a
// fleet sharing one token does not queue on its row.
func (s *Store) touchLastUsed(ctx context.Context, tokenID string) {
	now := time.Now()
	due := false
	s.lastUsed.UpdateBounded(tokenID, s.principals.perShardMax, func(prev time.Time, ok bool) (time.Time, bool) {
		if ok && now.Sub(prev) < lastUsedInterval {
			return prev, true
		}
		due = true
		return now, true
	})
	if !due {
		return
	}
	writeCtx := withoutInvalidation(context.WithoutCancel(ctx))
	s.lastUsedWrites.Add(1)
	go func() {
		defer s.lastUsedWrites.Done()
		ctx, cancel := context.WithTimeout(writeCtx, lastUsedTimeout)
		defer cancel()
		_, err := s.db.NewUpdate().Model((*apiToken)(nil)).
			Set("last_used_at = now()").
			Where("id = ?", tokenID).
			Where("last_used_at IS NULL OR last_used_at < now() - interval '1 minute'").
			Exec(ctx)
		if err != nil {
			slog.DebugContext(ctx, "api token last_used_at write failed", "error", err)
		}
	}()
}

// lookupToken verifies hash against the database, returning the principal
// and the token's expiry.
func (s *Store) lookupToken(ctx context.Context, hash []byte) (auth.Principal, *time.Time, error) {
	row := new(apiToken)
	err := s.db.NewSelect().Model(row).
		Where("token_hash = ?", hash).
		Where("revoked_at IS NULL").
		Where("expires_at IS NULL OR expires_at > now()").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Principal{}, nil, auth.ErrInvalidToken
	}
	if err != nil {
		return auth.Principal{}, nil, err
	}

	// Only the bootstrap token is minted with neither a user nor a service
	// principal behind it. Any other such token lost its owner when the
	// user row was deleted: nothing live bounds it, so it is refused.
	bootstrap := row.CreatedBy == nil && row.ServicePrincipalID == nil && row.Name == auth.BootstrapTokenName
	if row.CreatedBy == nil && row.ServicePrincipalID == nil && !bootstrap {
		return auth.Principal{}, nil, auth.ErrInvalidToken
	}

	// Resolved via a live join against tenants rather than duplicated
	// onto api_tokens itself — avoids drift if a tenant's org ever
	// changed, and doubles as the soft-delete check: a tenant that's
	// been deleted since this token was issued makes it invalid on its
	// very next use, no separate revocation sweep needed.
	var organizationID string
	err = s.db.NewSelect().Table("tenants").
		Column("organization_id").
		Where("id = ? AND deleted_at IS NULL", row.TenantID).
		Scan(ctx, &organizationID)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Principal{}, nil, auth.ErrInvalidToken
	}
	if err != nil {
		return auth.Principal{}, nil, err
	}

	// Display role name, sourced from role_id — see roleNameByID's doc.
	roleName, err := roleNameByID(ctx, s.db, row.RoleID)
	if err != nil {
		return auth.Principal{}, nil, err
	}

	// The owner's live membership is the ceiling for the token's own
	// subset. An owner who has left the tenant takes their tokens with
	// them. A service principal's live role is its tokens' ceiling, and a
	// disabled or deleted principal's tokens stop working at once. The
	// bootstrap token is bounded by its own role.
	ownerRoleID := row.RoleID
	switch {
	case row.ServicePrincipalID != nil:
		err = s.db.NewSelect().Model((*servicePrincipal)(nil)).
			Column("role_id").
			Where("id = ? AND tenant_id = ?", *row.ServicePrincipalID, row.TenantID).
			Where("deleted_at IS NULL AND disabled_at IS NULL").
			Scan(ctx, &ownerRoleID)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Principal{}, nil, auth.ErrInvalidToken
		}
		if err != nil {
			return auth.Principal{}, nil, err
		}
	case row.CreatedBy != nil:
		err = s.db.NewSelect().Table("memberships").
			Column("role_id").
			Where("user_id = ? AND tenant_id = ?", *row.CreatedBy, row.TenantID).
			Scan(ctx, &ownerRoleID)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.Principal{}, nil, auth.ErrInvalidToken
		}
		if err != nil {
			return auth.Principal{}, nil, err
		}
	}

	scopes, err := s.loadScopes(ctx, []apiToken{*row})
	if err != nil {
		return auth.Principal{}, nil, err
	}
	scope := scopes[row.ID]
	tokenPerms := make(map[string]struct{}, len(scope.Permissions))
	for _, p := range scope.Permissions {
		tokenPerms[p] = struct{}{}
	}
	registryIDs := make(map[string]struct{}, len(scope.RegistryIDs))
	for _, id := range scope.RegistryIDs {
		registryIDs[id] = struct{}{}
	}

	return auth.Principal{
		TenantID:           row.TenantID,
		OrganizationID:     organizationID,
		UserID:             strVal(row.CreatedBy),
		Role:               roleName,
		RoleID:             row.RoleID,
		TokenID:            row.ID,
		OwnerRoleID:        ownerRoleID,
		TokenPermissions:   tokenPerms,
		RegistryScope:      scope.RegistryScope,
		RegistryIDs:        registryIDs,
		BootstrapToken:     bootstrap,
		ServicePrincipalID: strVal(row.ServicePrincipalID),
	}, row.ExpiresAt, nil
}

// CountTokens counts the live tokens ListTokens lists.
func (s *Store) CountTokens(ctx context.Context, tenantID string) (int, error) {
	return s.db.NewSelect().Model((*apiToken)(nil)).
		Where("tenant_id = ?", tenantID).
		Where("revoked_at IS NULL").
		Where("expires_at IS NULL OR expires_at > now()").
		Count(ctx)
}

// ListTokens keyset-paginates by (created_at, id) — id as the tiebreaker
// since created_at alone isn't unique.
func (s *Store) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().Model((*apiToken)(nil)).
		Where("tenant_id = ?", tenantID).
		Where("revoked_at IS NULL").
		Where("expires_at IS NULL OR expires_at > now()")
	if filter.CreatedBy != "" {
		q = q.Where("created_by = ?", filter.CreatedBy)
	}
	if filter.ServicePrincipalID != "" {
		q = q.Where("service_principal_id = ?", filter.ServicePrincipalID)
	}
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return auth.TokenPage{}, fmt.Errorf("auth: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return auth.TokenPage{}, fmt.Errorf("auth: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(created_at, id) > (?, ?)", createdAt, id)
	}

	var rows []apiToken
	if err := q.OrderExpr("created_at ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return auth.TokenPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	// Display role name per row, sourced from role_id — see
	// roleNameByID's doc. Cached per role_id: a tenant's tokens mostly
	// share one of the five system roles, so this avoids re-querying
	// roles once per token.
	scopes, err := s.loadScopes(ctx, rows)
	if err != nil {
		return auth.TokenPage{}, err
	}
	roleNames := make(map[string]tenancy.Role, len(rows))
	page := auth.TokenPage{Records: make([]auth.Token, len(rows)), HasMore: hasMore}
	for i, row := range rows {
		roleName, ok := roleNames[row.RoleID]
		if !ok {
			var err error
			roleName, err = roleNameByID(ctx, s.db, row.RoleID)
			if err != nil {
				return auth.TokenPage{}, err
			}
			roleNames[row.RoleID] = roleName
		}
		page.Records[i] = auth.Token{
			ID:         row.ID,
			TenantID:   row.TenantID,
			Name:       row.Name,
			Role:       roleName,
			CreatedAt:  row.CreatedAt,
			LastUsedAt: row.LastUsedAt,
			ExpiresAt:  row.ExpiresAt,
			CreatedBy:  strVal(row.CreatedBy),
			Scope:      scopes[row.ID],

			ServicePrincipalID: strVal(row.ServicePrincipalID),
		}
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

func (s *Store) RevokeToken(ctx context.Context, tenantID, id string) error {
	// An id that is not a UUID names no token, the same as one nothing has.
	if _, err := uuid.Parse(id); err != nil {
		return tenancy.ErrNotFound
	}
	return s.updateOneToken(ctx, s.db.NewUpdate().Model((*apiToken)(nil)).
		Set("revoked_at = now()").
		Where("id = ?", id).
		Where("tenant_id = ?", tenantID))
}

// updateOneToken runs q, an UPDATE of at most one api_tokens row, and
// invalidates only that token's cached principal. No row is ErrNotFound.
func (s *Store) updateOneToken(ctx context.Context, q *bun.UpdateQuery) error {
	return s.changeOneToken(ctx, func(ctx context.Context) ([][]byte, error) {
		var rows []struct {
			TokenHash []byte `bun:"token_hash"`
		}
		if err := q.Returning("token_hash").Scan(ctx, &rows); err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, tenancy.ErrNotFound
		}
		hashes := make([][]byte, len(rows))
		for i, r := range rows {
			hashes[i] = r.TokenHash
		}
		return hashes, nil
	})
}

func (s *Store) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	var rows []struct {
		CreatedBy  string    `bun:"created_by"`
		LastUsedAt time.Time `bun:"last_used_at"`
	}
	err := s.db.NewSelect().Model((*apiToken)(nil)).
		ColumnExpr("created_by, MAX(last_used_at) AS last_used_at").
		Where("tenant_id = ?", tenantID).
		Where("created_by = ANY(?)", pgdialect.Array(userIDs)).
		Where("last_used_at IS NOT NULL").
		Group("created_by").
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		out[r.CreatedBy] = r.LastUsedAt
	}
	return out, nil
}

var _ auth.TokenStore = (*Store)(nil)
var _ auth.TokenExpirer = (*Store)(nil)
