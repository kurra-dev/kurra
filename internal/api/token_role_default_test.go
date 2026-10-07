package api

import (
	"net/http"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
)

// A caller that names only a role, as every script and client written before
// per-token permissions does, gets a token with that role's permissions.
func TestCreateTenantToken_RoleAloneGivesTheRolesPermissions(t *testing.T) {
	store := rbactest.NewStore()
	admin := principalWithRole(t, store, "admin", uidAlice)
	mint := func(body map[string]any) (int, *fakeMyTokenStore) {
		tokens := &fakeMyTokenStore{}
		deps := Deps{Tenancy: newFakeMemberTenancy(), RBAC: store, Tokens: tokens}
		body["name"] = "n"
		c, rec := memberRequest(t, http.MethodPost, "/tokens", body, admin, nil)
		createTokenHandler(deps)(c)
		return rec.Code, tokens
	}

	t.Run("the role's permissions, and no others", func(t *testing.T) {
		code, tokens := mint(map[string]any{"role": "reader"})
		if code != http.StatusCreated {
			t.Fatalf("status = %d, want 201", code)
		}
		want, err := store.PermissionsForRole(t.Context(), "reader")
		if err != nil {
			t.Fatal(err)
		}
		got := tokens.tokens[0].Scope
		if len(got.Permissions) != len(want) {
			t.Fatalf("permissions = %d, want the %d of reader", len(got.Permissions), len(want))
		}
		for _, p := range got.Permissions {
			if _, ok := want[p]; !ok {
				t.Errorf("token holds %q, which reader does not", p)
			}
		}
		if slices.Contains(got.Permissions, "tokens:write") {
			t.Error("a reader token holds tokens:write")
		}
		if got.RegistryScope != "all" {
			t.Errorf("registry scope = %q, want all", got.RegistryScope)
		}
	})

	t.Run("naming permissions narrows below the role", func(t *testing.T) {
		code, tokens := mint(map[string]any{"role": "admin", "permissions": []string{"npm:pull"}})
		if code != http.StatusCreated {
			t.Fatalf("status = %d, want 201", code)
		}
		if got := tokens.tokens[0].Scope.Permissions; len(got) != 1 || got[0] != "npm:pull" {
			t.Fatalf("permissions = %v, want only npm:pull", got)
		}
	})

	t.Run("a role the caller can't grant is still refused", func(t *testing.T) {
		caller := principalWithRole(t, store, "reader", uidAlice)
		tokens := &fakeMyTokenStore{}
		deps := Deps{Tenancy: newFakeMemberTenancy(), RBAC: store, Tokens: tokens}
		c, rec := memberRequest(t, http.MethodPost, "/tokens", map[string]any{"name": "n", "role": "admin"}, caller, nil)
		createTokenHandler(deps)(c)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if len(tokens.tokens) != 0 {
			t.Fatal("a token was minted")
		}
	})
}
