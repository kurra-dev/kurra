package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	regA     = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	regB     = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	regOther = "cccccccc-cccc-4ccc-8ccc-cccccccccccc" // belongs to tenant t2
	regNone  = "dddddddd-dddd-4ddd-8ddd-dddddddddddd" // exists nowhere
)

// tokenRegistryStore answers Get for the registries a tenant owns; the other
// methods are never reached.
type tokenRegistryStore struct {
	registries.Store
	owned map[string]string // registry id -> tenant id
}

func (s tokenRegistryStore) Get(_ context.Context, tenantID, id string) (registries.Registry, error) {
	if s.owned[id] == tenantID {
		return registries.Registry{ID: id, TenantID: tenantID}, nil
	}
	return registries.Registry{}, registries.ErrNotFound
}

func mintMine(t *testing.T, caller auth.Principal, body map[string]any) (*httptest.ResponseRecorder, *fakeMyTokenStore) {
	t.Helper()
	tokens := &fakeMyTokenStore{}
	deps := Deps{Tokens: tokens, Registries: tokenRegistryStore{owned: map[string]string{regA: "t1", regB: "t1", regOther: "t2"}}}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body["name"] = "n"
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(principalContextKey, caller)
	createMyTokenHandler(deps)(c)
	return rec, tokens
}

func memberCaller() auth.Principal {
	return auth.Principal{
		TenantID: "t1", OrganizationID: "o1", UserID: "u1", Role: tenancy.RolePublisher,
		Permissions: keys(rbac.PermissionOCIPull, rbac.PermissionNPMPull, rbac.PermissionNPMPublish, rbac.PermissionTokensSelf, rbac.PermissionTokensWrite, rbac.PermissionUsersRead),
	}
}

func TestCreateToken_RegistryScope(t *testing.T) {
	t.Run("no registries means every registry of the tenant", func(t *testing.T) {
		for name, ids := range map[string][]string{"omitted": nil, "empty": {}} {
			rec, tokens := mintMine(t, memberCaller(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull, rbac.PermissionUsersRead), "registry_ids": ids})
			if rec.Code != http.StatusCreated {
				t.Fatalf("%s: status = %d body %s, want 201", name, rec.Code, rec.Body)
			}
			if got := tokens.tokens[0].Scope; got.RegistryScope != auth.RegistryScopeAll || len(got.RegistryIDs) != 0 {
				t.Fatalf("%s: scope = %+v, want all registries", name, got)
			}
		}
	})

	t.Run("one registry", func(t *testing.T) {
		rec, tokens := mintMine(t, memberCaller(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_ids": []string{regA}})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d body %s, want 201", rec.Code, rec.Body)
		}
		if got := tokens.tokens[0].Scope; got.RegistryScope != auth.RegistryScopeSelected || len(got.RegistryIDs) != 1 || got.RegistryIDs[0] != regA {
			t.Fatalf("scope = %+v, want only %s", got, regA)
		}
	})

	t.Run("several registries, sorted and deduplicated", func(t *testing.T) {
		rec, tokens := mintMine(t, memberCaller(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_ids": []string{regB, regA, regB}})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d body %s, want 201", rec.Code, rec.Body)
		}
		if got := tokens.tokens[0].Scope.RegistryIDs; len(got) != 2 || got[0] != regA || got[1] != regB {
			t.Fatalf("registries = %v, want [%s %s]", got, regA, regB)
		}
	})

	t.Run("a tenant-wide permission cannot be limited to a registry", func(t *testing.T) {
		rec, tokens := mintMine(t, memberCaller(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull, rbac.PermissionTokensWrite, rbac.PermissionUsersRead), "registry_ids": []string{regA}})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d body %s, want 422", rec.Code, rec.Body)
		}
		if details := decodeErr(t, rec).Error.Details; len(details) != 2 {
			t.Fatalf("details = %+v, want %s and %s named", details, rbac.PermissionTokensWrite, rbac.PermissionUsersRead)
		}
		if len(tokens.tokens) != 0 {
			t.Fatal("a token was minted")
		}
	})

	t.Run("a registry that does not exist, is another tenant's, or is not an id", func(t *testing.T) {
		for name, id := range map[string]string{"unknown": regNone, "another tenant": regOther, "malformed": "not-an-id"} {
			rec, tokens := mintMine(t, memberCaller(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_ids": []string{id}})
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("%s: status = %d body %s, want 422", name, rec.Code, rec.Body)
			}
			if len(tokens.tokens) != 0 {
				t.Fatalf("%s: a token was minted", name)
			}
		}
	})
}

// A token limited to some registries can never mint one that reaches more.
// In practice such a token holds no tokens:write and is stopped before this
// point, so these checks are a second line of defence; the caller here models
// a principal that nonetheless got through.
func TestCreateToken_RegistryLimitedCaller(t *testing.T) {
	limited := func() auth.Principal {
		p := memberCaller()
		p.TokenID = "tok-parent"
		p.RegistryScope = auth.RegistryScopeSelected
		p.RegistryIDs = idSet(regA)
		p.Permissions = keys(rbac.PermissionNPMPull, rbac.PermissionTokensSelf, rbac.PermissionTokensWrite)
		return p
	}

	t.Run("choosing none inherits the caller's registries instead of widening to all", func(t *testing.T) {
		rec, tokens := mintMine(t, limited(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull)})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d body %s, want 201", rec.Code, rec.Body)
		}
		got := tokens.tokens[0].Scope
		if got.RegistryScope != auth.RegistryScopeSelected || len(got.RegistryIDs) != 1 || got.RegistryIDs[0] != regA {
			t.Fatalf("scope = %+v, want limited to %s", got, regA)
		}
	})

	t.Run("a registry outside the caller's own is refused", func(t *testing.T) {
		rec, tokens := mintMine(t, limited(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_ids": []string{regA, regB}})
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodePermissionEscalation {
			t.Fatalf("status = %d body %s, want 403 permission_escalation", rec.Code, rec.Body)
		}
		if len(tokens.tokens) != 0 {
			t.Fatal("a token was minted")
		}
	})

	t.Run("a subset of the caller's own is allowed", func(t *testing.T) {
		rec, _ := mintMine(t, limited(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_ids": []string{regA}})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d body %s, want 201", rec.Code, rec.Body)
		}
	})
}
