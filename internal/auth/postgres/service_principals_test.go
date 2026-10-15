package postgres_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func (e scopeEnv) systemRoleID(t *testing.T, name tenancy.Role) string {
	t.Helper()
	role, err := rbacpg.New(e.database).GetSystemRoleByName(e.ctx, string(name))
	if err != nil {
		t.Fatalf("GetSystemRoleByName(%s): %v", name, err)
	}
	return role.ID
}

var pullAll = auth.TokenScope{Permissions: rbactest.Keys(rbac.PermissionNPMPull), RegistryScope: auth.RegistryScopeAll}

func TestServicePrincipals_CRUD(t *testing.T) {
	e := newScopeEnv(t)
	publisher := e.systemRoleID(t, tenancy.RolePublisher)
	reader := e.systemRoleID(t, tenancy.RoleReader)
	creator := e.member(t, tenancy.RoleAdmin)

	sp, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "CI", "builds", publisher, creator)
	if err != nil {
		t.Fatalf("CreateServicePrincipal: %v", err)
	}
	if sp.Role != tenancy.RolePublisher || sp.CreatedBy != creator || sp.Disabled || sp.Description != "builds" {
		t.Fatalf("created = %+v", sp)
	}
	if _, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", reader, ""); !errors.Is(err, auth.ErrServicePrincipalNameTaken) {
		t.Fatalf("duplicate name: err = %v, want ErrServicePrincipalNameTaken", err)
	}

	disabled, name := true, "ci-renamed"
	got, err := e.tokens.UpdateServicePrincipal(e.ctx, e.tenantID, sp.ID, auth.ServicePrincipalUpdate{Name: &name, RoleID: &reader, Disabled: &disabled})
	if err != nil {
		t.Fatalf("UpdateServicePrincipal: %v", err)
	}
	if got.Name != name || got.Role != tenancy.RoleReader || !got.Disabled || got.DisabledAt == nil || got.Description != "builds" {
		t.Fatalf("updated = %+v", got)
	}

	page, err := e.tokens.ListServicePrincipals(e.ctx, e.tenantID, auth.ServicePrincipalListFilter{})
	if err != nil || len(page.Records) != 1 || page.Records[0].ID != sp.ID {
		t.Fatalf("list = %+v, %v", page, err)
	}

	if _, err := e.tokens.DeleteServicePrincipal(e.ctx, e.tenantID, sp.ID); err != nil {
		t.Fatalf("DeleteServicePrincipal: %v", err)
	}
	if _, err := e.tokens.GetServicePrincipal(e.ctx, e.tenantID, sp.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("get deleted: err = %v, want ErrNotFound", err)
	}
	if _, err := e.tokens.DeleteServicePrincipal(e.ctx, e.tenantID, sp.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("delete twice: err = %v, want ErrNotFound", err)
	}
	if _, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, name, "", reader, ""); err != nil {
		t.Fatalf("a deleted principal's name is free again: %v", err)
	}
}

// token_count is the principal's live tokens, on every read of it.
func TestServicePrincipals_TokenCount(t *testing.T) {
	e := newScopeEnv(t)
	reader := e.systemRoleID(t, tenancy.RoleReader)
	sp, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", reader, "")
	if err != nil {
		t.Fatalf("CreateServicePrincipal: %v", err)
	}
	if sp.TokenCount != 0 {
		t.Fatalf("created token_count = %d, want 0", sp.TokenCount)
	}
	other, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "deploy", "", reader, "")
	if err != nil {
		t.Fatalf("CreateServicePrincipal: %v", err)
	}

	future := time.Now().Add(time.Hour)
	mint := func(id, name string, expiresAt *time.Time) auth.Token {
		t.Helper()
		tok, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, id, name, expiresAt, pullAll)
		if err != nil {
			t.Fatalf("CreateServicePrincipalToken(%s): %v", name, err)
		}
		return tok
	}
	mint(sp.ID, "never-expires", nil)
	mint(sp.ID, "expires-later", &future)
	revoked := mint(sp.ID, "revoked", nil)
	expired := mint(sp.ID, "expired", &future)
	mint(other.ID, "other", nil)
	if err := e.tokens.RevokeServicePrincipalToken(e.ctx, e.tenantID, sp.ID, revoked.ID); err != nil {
		t.Fatalf("RevokeServicePrincipalToken: %v", err)
	}
	if _, err := e.database.NewRaw(`UPDATE api_tokens SET expires_at = now() - interval '1 minute' WHERE id = ?`, expired.ID).Exec(e.ctx); err != nil {
		t.Fatalf("expire token: %v", err)
	}

	got, err := e.tokens.GetServicePrincipal(e.ctx, e.tenantID, sp.ID)
	if err != nil || got.TokenCount != 2 {
		t.Fatalf("get token_count = %d, %v, want 2 (revoked and expired excluded)", got.TokenCount, err)
	}
	page, err := e.tokens.ListServicePrincipals(e.ctx, e.tenantID, auth.ServicePrincipalListFilter{})
	if err != nil || len(page.Records) != 2 {
		t.Fatalf("list = %+v, %v", page.Records, err)
	}
	counts := map[string]int{}
	for _, r := range page.Records {
		counts[r.ID] = r.TokenCount
	}
	if counts[sp.ID] != 2 || counts[other.ID] != 1 {
		t.Fatalf("list token_count = %v, want %s:2 %s:1", counts, sp.ID, other.ID)
	}
	disabled := true
	updated, err := e.tokens.UpdateServicePrincipal(e.ctx, e.tenantID, sp.ID, auth.ServicePrincipalUpdate{Disabled: &disabled})
	if err != nil || updated.TokenCount != 2 {
		t.Fatalf("update token_count = %d, %v, want 2", updated.TokenCount, err)
	}
}

func TestServicePrincipals_TenantIsolation(t *testing.T) {
	e := newScopeEnv(t)
	reader := e.systemRoleID(t, tenancy.RoleReader)
	other, err := e.tenancy.CreateTenant(e.ctx, e.orgID, "Other", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	theirs, err := e.tokens.CreateServicePrincipal(e.ctx, other.ID, "ci", "", reader, "")
	if err != nil {
		t.Fatalf("CreateServicePrincipal: %v", err)
	}
	theirToken, err := e.tokens.CreateServicePrincipalToken(e.ctx, other.ID, theirs.ID, "t", nil, pullAll)
	if err != nil {
		t.Fatalf("CreateServicePrincipalToken: %v", err)
	}
	// The same name is free in another tenant.
	mine, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", reader, "")
	if err != nil {
		t.Fatalf("same name in another tenant: %v", err)
	}

	disabled := true
	for name, err := range map[string]error{
		"get": func() error { _, err := e.tokens.GetServicePrincipal(e.ctx, e.tenantID, theirs.ID); return err }(),
		"update": func() error {
			_, err := e.tokens.UpdateServicePrincipal(e.ctx, e.tenantID, theirs.ID, auth.ServicePrincipalUpdate{Disabled: &disabled})
			return err
		}(),
		"delete": func() error { _, err := e.tokens.DeleteServicePrincipal(e.ctx, e.tenantID, theirs.ID); return err }(),
		"mint": func() error {
			_, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, theirs.ID, "t", nil, pullAll)
			return err
		}(),
		"revoke":            e.tokens.RevokeServicePrincipalToken(e.ctx, e.tenantID, theirs.ID, theirToken.ID),
		"revoke via mine":   e.tokens.RevokeServicePrincipalToken(e.ctx, e.tenantID, mine.ID, theirToken.ID),
		"revoke other's sp": e.tokens.RevokeServicePrincipalToken(e.ctx, other.ID, mine.ID, theirToken.ID),
	} {
		if !errors.Is(err, tenancy.ErrNotFound) {
			t.Errorf("%s across tenants: err = %v, want ErrNotFound", name, err)
		}
	}
	if _, err := e.tokens.VerifyToken(e.ctx, theirToken.Plaintext); err != nil {
		t.Fatalf("the other tenant's token was touched: %v", err)
	}
	page, err := e.tokens.ListServicePrincipals(e.ctx, e.tenantID, auth.ServicePrincipalListFilter{})
	if err != nil || len(page.Records) != 1 || page.Records[0].ID != mine.ID {
		t.Fatalf("list = %+v, %v, want only this tenant's principal", page.Records, err)
	}

	// The database refuses a token pointing at another tenant's principal.
	_, err = e.database.NewRaw(
		`INSERT INTO api_tokens (tenant_id, name, token_hash, role_id, service_principal_id) VALUES (?, 'x', ?, ?, ?)`,
		e.tenantID, []byte(uuid.NewString()), reader, theirs.ID,
	).Exec(e.ctx)
	if err == nil {
		t.Fatal("a token of this tenant was bound to another tenant's service principal")
	}
}

func TestServicePrincipalToken_Verify(t *testing.T) {
	e := newScopeEnv(t)
	publisher := e.systemRoleID(t, tenancy.RolePublisher)
	reader := e.systemRoleID(t, tenancy.RoleReader)
	creator := e.member(t, tenancy.RoleAdmin)
	reg := e.registry(t, e.tenantID)

	sp, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", publisher, creator)
	if err != nil {
		t.Fatalf("CreateServicePrincipal: %v", err)
	}
	if _, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, sp.ID, "t", nil, auth.TokenScope{RegistryScope: auth.RegistryScopeAll}); err == nil {
		t.Fatal("a token with no permissions was minted")
	}
	tok, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, sp.ID, auth.BootstrapTokenName, nil,
		auth.TokenScope{Permissions: rbactest.Keys(rbac.PermissionNPMPull, rbac.PermissionNPMPublish), RegistryScope: auth.RegistryScopeSelected, RegistryIDs: []string{reg}})
	if err != nil {
		t.Fatalf("CreateServicePrincipalToken: %v", err)
	}
	if tok.ServicePrincipalID != sp.ID || tok.CreatedBy != "" || tok.Role != tenancy.RolePublisher {
		t.Fatalf("token = %+v", tok)
	}

	verify := func(what string) auth.Principal {
		t.Helper()
		p, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext)
		if err != nil {
			t.Fatalf("%s: VerifyToken: %v", what, err)
		}
		return p
	}
	refused := func(what string) {
		t.Helper()
		if _, err := e.tokens.VerifyToken(e.ctx, tok.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("%s: VerifyToken err = %v, want ErrInvalidToken", what, err)
		}
	}

	p := verify("fresh")
	if p.ServicePrincipalID != sp.ID || p.UserID != "" || p.OwnerRoleID != publisher || p.BootstrapToken ||
		p.RegistryScope != auth.RegistryScopeSelected || len(p.TokenPermissions) != 2 {
		t.Fatalf("principal = %+v", p)
	}
	if p.Actor() != auth.ServicePrincipalActorPrefix+sp.ID {
		t.Fatalf("actor = %q", p.Actor())
	}

	t.Run("survives its creator leaving", func(t *testing.T) {
		if err := e.tenancy.RemoveMembership(e.ctx, creator, e.tenantID); err != nil {
			t.Fatalf("RemoveMembership: %v", err)
		}
		if err := e.tenancy.DeleteUser(e.ctx, creator); err != nil {
			t.Fatalf("DeleteUser: %v", err)
		}
		verify("creator gone")
		got, err := e.tokens.GetServicePrincipal(e.ctx, e.tenantID, sp.ID)
		if err != nil || got.CreatedBy != "" {
			t.Fatalf("principal after its creator was deleted = %+v, %v", got, err)
		}
	})

	t.Run("bounded by the live role", func(t *testing.T) {
		if _, err := e.tokens.UpdateServicePrincipal(e.ctx, e.tenantID, sp.ID, auth.ServicePrincipalUpdate{RoleID: &reader}); err != nil {
			t.Fatalf("UpdateServicePrincipal: %v", err)
		}
		if p := verify("narrowed"); p.OwnerRoleID != reader {
			t.Fatalf("owner role = %s, want reader's %s", p.OwnerRoleID, reader)
		}
	})

	t.Run("disabling and enabling apply to the next request", func(t *testing.T) {
		on, off := true, false
		if _, err := e.tokens.UpdateServicePrincipal(e.ctx, e.tenantID, sp.ID, auth.ServicePrincipalUpdate{Disabled: &on}); err != nil {
			t.Fatal(err)
		}
		refused("disabled")
		if _, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, sp.ID, "t2", nil, pullAll); !errors.Is(err, auth.ErrServicePrincipalDisabled) {
			t.Fatalf("mint while disabled: err = %v", err)
		}
		if _, err := e.tokens.UpdateServicePrincipal(e.ctx, e.tenantID, sp.ID, auth.ServicePrincipalUpdate{Disabled: &off}); err != nil {
			t.Fatal(err)
		}
		verify("enabled")
	})

	t.Run("listed with its owner and revoked through it", func(t *testing.T) {
		extra, err := e.tokens.CreateServicePrincipalToken(e.ctx, e.tenantID, sp.ID, "extra", nil, pullAll)
		if err != nil {
			t.Fatal(err)
		}
		page, err := e.tokens.ListTokens(e.ctx, e.tenantID, auth.TokenListFilter{ServicePrincipalID: sp.ID})
		if err != nil || len(page.Records) != 2 {
			t.Fatalf("list = %+v, %v, want 2", page.Records, err)
		}
		for _, r := range page.Records {
			if r.ServicePrincipalID != sp.ID || r.CreatedBy != "" {
				t.Fatalf("listed token = %+v", r)
			}
		}
		if err := e.tokens.RevokeServicePrincipalToken(e.ctx, e.tenantID, sp.ID, extra.ID); err != nil {
			t.Fatalf("RevokeServicePrincipalToken: %v", err)
		}
		if err := e.tokens.RevokeServicePrincipalToken(e.ctx, e.tenantID, sp.ID, extra.ID); err != nil {
			t.Fatalf("revoking twice: %v", err)
		}
		if _, err := e.tokens.VerifyToken(e.ctx, extra.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("revoked token verified: %v", err)
		}
	})

	t.Run("deleting revokes its tokens", func(t *testing.T) {
		revoked, err := e.tokens.DeleteServicePrincipal(e.ctx, e.tenantID, sp.ID)
		if err != nil || revoked != 1 {
			t.Fatalf("DeleteServicePrincipal = %d, %v, want 1 revoked", revoked, err)
		}
		refused("deleted")
		page, err := e.tokens.ListTokens(e.ctx, e.tenantID, auth.TokenListFilter{ServicePrincipalID: sp.ID})
		if err != nil || len(page.Records) != 0 {
			t.Fatalf("live tokens after delete = %+v, %v", page.Records, err)
		}
	})
}

func TestServicePrincipalToken_SingleOwner(t *testing.T) {
	e := newScopeEnv(t)
	reader := e.systemRoleID(t, tenancy.RoleReader)
	user := e.member(t, tenancy.RoleReader)
	sp, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", reader, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.database.NewRaw(
		`INSERT INTO api_tokens (tenant_id, name, token_hash, role_id, created_by, service_principal_id) VALUES (?, 'x', ?, ?, ?, ?)`,
		e.tenantID, []byte(uuid.NewString()), reader, user, sp.ID,
	).Exec(e.ctx)
	if err == nil {
		t.Fatal("a token was owned by both a user and a service principal")
	}
}

func TestServicePrincipals_RoleInUse(t *testing.T) {
	e := newScopeEnv(t)
	rbacStore := rbacpg.New(e.database)
	role, err := rbacStore.CreateRole(e.ctx, e.tenantID, uniqueSlug("ci-role"), "", rbactest.Keys(rbac.PermissionNPMPull))
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	if _, err := e.tokens.CreateServicePrincipal(e.ctx, e.tenantID, "ci", "", role.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := rbacStore.DeleteRole(e.ctx, role.ID); err == nil {
		t.Fatal("a role bounding a service principal was deleted")
	}
}
