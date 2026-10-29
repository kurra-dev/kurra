package postgres_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type scopeEnv struct {
	ctx      context.Context
	database *bun.DB
	tokens   *authpg.Store
	tenancy  *tenancypg.Store
	orgID    string
	tenantID string
}

func newScopeEnv(t *testing.T) scopeEnv {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return scopeEnv{
		ctx:      ctx,
		database: database,
		tokens:   authpg.New(database, rbacStore),
		tenancy:  tenancyStore,
		orgID:    organization.ID,
		tenantID: tenant.ID,
	}
}

func (e scopeEnv) member(t *testing.T, role tenancy.Role) string {
	t.Helper()
	user, err := e.tenancy.CreateUser(e.ctx, e.orgID, uniqueSlug("user")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := e.tenancy.AddMembership(e.ctx, user.ID, e.tenantID, role); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	return user.ID
}

func (e scopeEnv) registry(t *testing.T, tenantID string) string {
	t.Helper()
	var id string
	err := e.database.NewRaw(
		`INSERT INTO registries (tenant_id, ecosystem, kind, addressing, slug, display_name, strict_mode)
		 VALUES (?, 'npm', 'hosted', 'path', ?, 'r', false) RETURNING id`,
		tenantID, uniqueSlug("reg"),
	).Scan(e.ctx, &id)
	if err != nil {
		t.Fatalf("insert registry: %v", err)
	}
	return id
}

func TestCreateScopedToken_RoundTrip(t *testing.T) {
	e := newScopeEnv(t)
	owner := e.member(t, tenancy.RoleAdmin)
	regA, regB := e.registry(t, e.tenantID), e.registry(t, e.tenantID)

	scope := auth.TokenScope{
		Permissions:   rbactest.Keys(rbac.PermissionOCIPull),
		RegistryScope: auth.RegistryScopeSelected,
		RegistryIDs:   []string{regB, regA},
	}
	created, err := e.tokens.CreateScopedToken(e.ctx, e.tenantID, "ci", tenancy.RoleAdmin, owner, nil, scope)
	if err != nil {
		t.Fatalf("CreateScopedToken: %v", err)
	}
	if !slices.Equal(created.Scope.RegistryIDs, normalizedIDs(regA, regB)) {
		t.Errorf("created registry ids = %v", created.Scope.RegistryIDs)
	}

	principal, err := e.tokens.VerifyToken(e.ctx, created.Plaintext)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if _, ok := principal.TokenPermissions[string(rbac.PermissionOCIPull)]; len(principal.TokenPermissions) != 1 || !ok {
		t.Errorf("TokenPermissions = %v, want only %s", principal.TokenPermissions, rbac.PermissionOCIPull)
	}
	if principal.RegistryScope != auth.RegistryScopeSelected || len(principal.RegistryIDs) != 2 {
		t.Errorf("registry scope = %q %v", principal.RegistryScope, principal.RegistryIDs)
	}
	if principal.OwnerRoleID == "" {
		t.Error("OwnerRoleID is empty for an owned token")
	}

	page, err := e.tokens.ListTokens(e.ctx, e.tenantID, auth.TokenListFilter{CreatedBy: owner})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("ListTokens: %v, %d records", err, len(page.Records))
	}
	if got := page.Records[0].Scope; got.RegistryScope != auth.RegistryScopeSelected || len(got.Permissions) != 1 || len(got.RegistryIDs) != 2 {
		t.Errorf("listed scope = %+v", got)
	}
}

// A token minted without an explicit scope snapshots its role and reaches
// every registry.
func TestCreateToken_SnapshotsRole(t *testing.T) {
	e := newScopeEnv(t)
	created, err := e.tokens.CreateToken(e.ctx, e.tenantID, "ci", tenancy.RoleReader, e.member(t, tenancy.RoleReader))
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if created.Scope.RegistryScope != auth.RegistryScopeAll || len(created.Scope.Permissions) == 0 {
		t.Fatalf("scope = %+v, want all registries and the role's permissions", created.Scope)
	}
	principal, err := e.tokens.VerifyToken(e.ctx, created.Plaintext)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if principal.OwnerRoleID != principal.RoleID {
		t.Errorf("token ceiling = %q, want its reader owner's role %q", principal.OwnerRoleID, principal.RoleID)
	}
}

func TestVerifyToken_OwnerRemoved(t *testing.T) {
	e := newScopeEnv(t)
	owner := e.member(t, tenancy.RoleAdmin)
	created, err := e.tokens.CreateToken(e.ctx, e.tenantID, "ci", tenancy.RoleAdmin, owner)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if _, err := e.tokens.VerifyToken(e.ctx, created.Plaintext); err != nil {
		t.Fatalf("VerifyToken before removal: %v", err)
	}
	if err := e.tenancy.RemoveMembership(e.ctx, owner, e.tenantID); err != nil {
		t.Fatalf("RemoveMembership: %v", err)
	}
	if _, err := e.tokens.VerifyToken(e.ctx, created.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("VerifyToken after owner removal: got %v, want ErrInvalidToken", err)
	}
}

func TestCreateScopedToken_Rejects(t *testing.T) {
	e := newScopeEnv(t)
	otherTenant, err := e.tenancy.CreateTenant(e.ctx, e.orgID, "Other", uniqueSlug("other"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	foreignRegistry := e.registry(t, otherTenant.ID)
	ownRegistry := e.registry(t, e.tenantID)

	cases := map[string]auth.TokenScope{
		"unknown permission":       {Permissions: []string{"no:such"}, RegistryScope: auth.RegistryScopeAll},
		"registry in other tenant": {Permissions: rbactest.Keys(rbac.PermissionOCIPull), RegistryScope: auth.RegistryScopeSelected, RegistryIDs: []string{foreignRegistry}},
		"ids under all":            {Permissions: rbactest.Keys(rbac.PermissionOCIPull), RegistryScope: auth.RegistryScopeAll, RegistryIDs: []string{ownRegistry}},
		"unknown scope":            {Permissions: rbactest.Keys(rbac.PermissionOCIPull), RegistryScope: "some"},
		"selected with none":       {Permissions: rbactest.Keys(rbac.PermissionOCIPull), RegistryScope: auth.RegistryScopeSelected},
	}
	for name, scope := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := e.tokens.CreateScopedToken(e.ctx, e.tenantID, "ci", tenancy.RoleAdmin, "", nil, scope); err == nil {
				t.Fatal("CreateScopedToken succeeded, want error")
			}
		})
	}

	page, err := e.tokens.ListTokens(e.ctx, e.tenantID, auth.TokenListFilter{})
	if err != nil {
		t.Fatalf("ListTokens: %v", err)
	}
	if len(page.Records) != 0 {
		t.Errorf("%d tokens persisted after rejected creates, want 0", len(page.Records))
	}
}

func normalizedIDs(ids ...string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}
