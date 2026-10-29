package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// TestVerifyToken_TenantSoftDeleted confirms the auth-invalidation half
// of soft-delete (see the architecture doc's "Extending kurra"/the
// Organization/Tenant CRUD plan): VerifyToken's live join against
// tenants makes a token issued against a since-soft-deleted tenant
// invalid on its very next use, with no separate revocation sweep.
func TestVerifyToken_TenantSoftDeleted(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	tokenStore := authpg.New(database, rbacStore)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	owner := tokenOwner(t, tenancyStore, organization.ID, tenant.ID, tenancy.RoleAdmin)
	token, err := tokenStore.CreateToken(ctx, tenant.ID, "ci", tenancy.RoleAdmin, owner)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}

	if _, err := tokenStore.VerifyToken(ctx, token.Plaintext); err != nil {
		t.Fatalf("VerifyToken (before delete): %v", err)
	}

	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatalf("DeleteTenant: %v", err)
	}

	if _, err := tokenStore.VerifyToken(ctx, token.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("VerifyToken (after tenant soft-delete): got %v, want auth.ErrInvalidToken", err)
	}
}

// TestListTokens_Pagination confirms ListTokens's keyset cursor walks a
// tenant's tokens without gaps or duplicates across page boundaries, and
// that a garbage cursor is rejected as ErrInvalidCursor rather than
// reaching Postgres as a raw value.
// A token that does not exist, or whose id is not even a UUID, is not found:
// it is not a failure of the store.
func TestRevokeToken_UnknownIDIsNotFound(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatal(err)
	}
	tokenStore := authpg.New(database, rbacpg.New(database))

	for _, id := range []string{"00000000-0000-0000-0000-000000000abc", "not-a-uuid", ""} {
		if err := tokenStore.RevokeToken(ctx, "00000000-0000-0000-0000-0000000000f1", id); !errors.Is(err, tenancy.ErrNotFound) {
			t.Errorf("RevokeToken(%q) = %v, want tenancy.ErrNotFound", id, err)
		}
	}
}

func TestListTokens_Pagination(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	tokenStore := authpg.New(database, rbacStore)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	if page, err := tokenStore.ListTokens(ctx, tenant.ID, auth.TokenListFilter{}); err != nil || len(page.Records) != 0 {
		t.Fatalf("ListTokens (empty tenant): got (%+v, %v), want (empty, nil)", page, err)
	}

	const n = 5
	created := make([]string, n)
	for i := range n {
		tok, err := tokenStore.CreateToken(ctx, tenant.ID, "token-"+strconv.Itoa(i), tenancy.RolePublisher, "")
		if err != nil {
			t.Fatalf("CreateToken %d: %v", i, err)
		}
		created[i] = tok.ID
	}

	var walked []string
	cursor := ""
	for page := 0; ; page++ {
		got, err := tokenStore.ListTokens(ctx, tenant.ID, auth.TokenListFilter{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatalf("ListTokens page %d: %v", page, err)
		}
		if len(got.Records) == 0 && got.HasMore {
			t.Fatalf("ListTokens page %d: empty page with HasMore=true", page)
		}
		for _, tok := range got.Records {
			walked = append(walked, tok.ID)
		}
		if !got.HasMore {
			break
		}
		cursor = got.NextCursor
		if page > n {
			t.Fatalf("ListTokens: walked more pages than tokens exist — cursor isn't advancing")
		}
	}

	if len(walked) != n {
		t.Fatalf("walked %d tokens across pages, want %d: %v", len(walked), n, walked)
	}
	seen := make(map[string]bool, n)
	for _, id := range walked {
		if seen[id] {
			t.Fatalf("token %q appeared twice across pages — keyset cursor produced a duplicate", id)
		}
		seen[id] = true
	}
	for _, id := range created {
		if !seen[id] {
			t.Fatalf("token %q created but never returned by any page", id)
		}
	}

	if _, err := tokenStore.ListTokens(ctx, tenant.ID, auth.TokenListFilter{Cursor: "not-a-valid-cursor"}); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Fatalf("ListTokens (garbage cursor): got %v, want pagination.ErrInvalidCursor", err)
	}
}

// TestCreateTokenWithExpiry confirms the auth.TokenExpirer path end to
// end: ExpiresAt round-trips through CreateTokenWithExpiry's response,
// an unexpired token verifies and lists normally, and a token minted
// already-expired behaves exactly like a revoked one — ErrInvalidToken
// from VerifyToken, absent from ListTokens — with no separate error
// case for either.
func TestCreateTokenWithExpiry(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	tokenStore := authpg.New(database, rbacStore)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	// Truncated to microseconds: Postgres timestamptz's own resolution,
	// so the value read back via Returning("*") compares equal to what
	// was sent rather than differing by a sub-microsecond rounding
	// artifact.
	future := time.Now().Add(time.Hour).Truncate(time.Microsecond).UTC()
	owner := tokenOwner(t, tenancyStore, organization.ID, tenant.ID, tenancy.RolePublisher)
	live, err := tokenStore.CreateTokenWithExpiry(ctx, tenant.ID, "live", tenancy.RolePublisher, owner, future)
	if err != nil {
		t.Fatalf("CreateTokenWithExpiry (live): %v", err)
	}
	if live.ExpiresAt == nil || !live.ExpiresAt.Equal(future) {
		t.Fatalf("live.ExpiresAt = %v, want %v", live.ExpiresAt, future)
	}
	if _, err := tokenStore.VerifyToken(ctx, live.Plaintext); err != nil {
		t.Fatalf("VerifyToken (not yet expired): %v", err)
	}

	past := time.Now().Add(-time.Hour).Truncate(time.Microsecond).UTC()
	expired, err := tokenStore.CreateTokenWithExpiry(ctx, tenant.ID, "expired", tenancy.RolePublisher, owner, past)
	if err != nil {
		t.Fatalf("CreateTokenWithExpiry (expired): %v", err)
	}
	if _, err := tokenStore.VerifyToken(ctx, expired.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("VerifyToken (expired): got %v, want auth.ErrInvalidToken", err)
	}

	page, err := tokenStore.ListTokens(ctx, tenant.ID, auth.TokenListFilter{})
	if err != nil {
		t.Fatalf("ListTokens: %v", err)
	}
	var sawLive, sawExpired bool
	for _, tok := range page.Records {
		switch tok.ID {
		case live.ID:
			sawLive = true
		case expired.ID:
			sawExpired = true
		}
	}
	if !sawLive {
		t.Errorf("ListTokens: unexpired token %q missing from results", live.ID)
	}
	if sawExpired {
		t.Errorf("ListTokens: expired token %q should be excluded, same as a revoked one", expired.ID)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

// tokenOwner creates a user who is role in tenantID, to own a token: only
// the bootstrap token verifies without an owner.
func tokenOwner(t *testing.T, store *tenancypg.Store, organizationID, tenantID string, role tenancy.Role) string {
	t.Helper()
	ctx := context.Background()
	user, err := store.CreateUser(ctx, organizationID, uniqueSlug("owner")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := store.AddMembership(ctx, user.ID, tenantID, role); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	return user.ID
}

// TestLastUsedForUsers covers: a used token attributed to a user comes
// back with a recent time; a token that was created but never verified
// is not enough on its own (LastUsedAt stays nil); a revoked token's
// past use still counts; and the lookup is scoped to tenantID.
func TestLastUsedForUsers(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	tokenStore := authpg.New(database, rbacStore)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	otherTenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Other", uniqueSlug("other-tenant"))
	if err != nil {
		t.Fatalf("CreateTenant (other): %v", err)
	}

	usedUser, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("used")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser (used): %v", err)
	}
	unusedUser, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("unused")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser (unused): %v", err)
	}
	revokedUser, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("revoked")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser (revoked): %v", err)
	}
	crossTenantUser, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("cross")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser (cross-tenant): %v", err)
	}

	// A token only verifies while its owner is still a member.
	for _, m := range []struct{ userID, tenantID string }{
		{usedUser.ID, tenant.ID},
		{revokedUser.ID, tenant.ID},
		{crossTenantUser.ID, otherTenant.ID},
	} {
		if _, err := tenancyStore.AddMembership(ctx, m.userID, m.tenantID, tenancy.RoleAdmin); err != nil {
			t.Fatalf("AddMembership: %v", err)
		}
	}

	usedToken, err := tokenStore.CreateToken(ctx, tenant.ID, "used", tenancy.RoleAdmin, usedUser.ID)
	if err != nil {
		t.Fatalf("CreateToken (used): %v", err)
	}
	if _, err := tokenStore.VerifyToken(ctx, usedToken.Plaintext); err != nil {
		t.Fatalf("VerifyToken (used): %v", err)
	}

	if _, err := tokenStore.CreateToken(ctx, tenant.ID, "unused", tenancy.RoleAdmin, unusedUser.ID); err != nil {
		t.Fatalf("CreateToken (unused): %v", err)
	}

	revokedToken, err := tokenStore.CreateToken(ctx, tenant.ID, "revoked", tenancy.RoleAdmin, revokedUser.ID)
	if err != nil {
		t.Fatalf("CreateToken (revoked): %v", err)
	}
	if _, err := tokenStore.VerifyToken(ctx, revokedToken.Plaintext); err != nil {
		t.Fatalf("VerifyToken (revoked): %v", err)
	}
	if err := tokenStore.RevokeToken(ctx, tenant.ID, revokedToken.ID); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}

	crossToken, err := tokenStore.CreateToken(ctx, otherTenant.ID, "cross", tenancy.RoleAdmin, crossTenantUser.ID)
	if err != nil {
		t.Fatalf("CreateToken (cross-tenant): %v", err)
	}
	if _, err := tokenStore.VerifyToken(ctx, crossToken.Plaintext); err != nil {
		t.Fatalf("VerifyToken (cross-tenant): %v", err)
	}

	tokenStore.WaitLastUsed()
	before := time.Now().Add(-time.Minute)
	got, err := tokenStore.LastUsedForUsers(ctx, tenant.ID, []string{usedUser.ID, unusedUser.ID, revokedUser.ID})
	if err != nil {
		t.Fatalf("LastUsedForUsers: %v", err)
	}

	if used, ok := got[usedUser.ID]; !ok || used.Before(before) {
		t.Errorf("used user: got %v, ok=%v; want a recent time", used, ok)
	}
	if used, ok := got[unusedUser.ID]; ok {
		t.Errorf("unused user: got %v, want absent (token created but never verified)", used)
	}
	if used, ok := got[revokedUser.ID]; !ok || used.Before(before) {
		t.Errorf("revoked user: got %v, ok=%v; want a recent time (revocation doesn't erase past use)", used, ok)
	}
	if _, ok := got[crossTenantUser.ID]; ok {
		t.Errorf("cross-tenant user wasn't even in the request, but somehow came back")
	}

	gotWrongTenant, err := tokenStore.LastUsedForUsers(ctx, tenant.ID, []string{crossTenantUser.ID})
	if err != nil {
		t.Fatalf("LastUsedForUsers (wrong tenant): %v", err)
	}
	if _, ok := gotWrongTenant[crossTenantUser.ID]; ok {
		t.Errorf("cross-tenant user: want absent when queried under a tenant they have no token in")
	}
}
