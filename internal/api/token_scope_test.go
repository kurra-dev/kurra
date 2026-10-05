package api

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func keys(ks ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(ks))
	for _, k := range ks {
		out[k] = struct{}{}
	}
	return out
}

func TestEffectivePermissions(t *testing.T) {
	ceiling := keys("npm:pull", "npm:publish")
	cases := []struct {
		name    string
		subset  map[string]struct{}
		want    map[string]struct{}
		wantNil bool
	}{
		{name: "no subset leaves the owner's set", subset: nil, want: ceiling},
		{name: "subset narrows", subset: keys("npm:pull"), want: keys("npm:pull")},
		{name: "subset cannot exceed the owner", subset: keys("npm:pull", "tokens:write"), want: keys("npm:pull")},
		{name: "empty subset grants nothing", subset: keys(), want: keys()},
	}
	for _, tc := range cases {
		got := effectivePermissions(tc.subset, ceiling)
		if got == nil || len(got) != len(tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
			continue
		}
		for k := range tc.want {
			if _, ok := got[k]; !ok {
				t.Errorf("%s: missing %s in %v", tc.name, k, got)
			}
		}
	}
}

func TestResolvePrincipalPermissions_TokenBoundedByOwner(t *testing.T) {
	resolver := testPermissionResolver()
	resolve := func(p auth.Principal) auth.Principal {
		resolvePrincipalPermissions(t.Context(), resolver, &p)
		return p
	}

	t.Run("a scoped token holds its subset of the owner's role", func(t *testing.T) {
		p := resolve(auth.Principal{
			RoleID: string(tenancy.RoleAdmin), OwnerRoleID: string(tenancy.RolePublisher),
			TokenPermissions: keys("npm:pull", "users:write"),
		})
		if len(p.Permissions) != 1 {
			t.Fatalf("permissions = %v, want only npm:pull (the publisher owner lacks users:write)", p.Permissions)
		}
		if _, ok := p.Permissions["npm:pull"]; !ok {
			t.Fatalf("permissions = %v, want npm:pull", p.Permissions)
		}
	})

	t.Run("an owner downgraded after minting narrows the token", func(t *testing.T) {
		minted := auth.Principal{RoleID: string(tenancy.RoleAdmin), TokenPermissions: keys("npm:pull", "users:write")}
		minted.OwnerRoleID = string(tenancy.RoleAdmin)
		if got := resolve(minted); len(got.Permissions) != 2 {
			t.Fatalf("as admin: permissions = %v, want both", got.Permissions)
		}
		minted.OwnerRoleID = string(tenancy.RoleReader)
		if got := resolve(minted); len(got.Permissions) != 1 {
			t.Fatalf("after downgrade to reader: permissions = %v, want only npm:pull", got.Permissions)
		}
	})

	t.Run("an ownerless token is bounded by its own role", func(t *testing.T) {
		p := resolve(auth.Principal{
			RoleID: string(tenancy.RoleReader), OwnerRoleID: string(tenancy.RoleReader),
			TokenPermissions: keys("npm:pull", "users:write"),
		})
		if _, ok := p.Permissions["users:write"]; ok {
			t.Fatalf("permissions = %v: a reader token gained users:write", p.Permissions)
		}
	})

	t.Run("an empty subset grants nothing but is still resolved", func(t *testing.T) {
		p := resolve(auth.Principal{RoleID: string(tenancy.RoleAdmin), OwnerRoleID: string(tenancy.RoleAdmin), TokenPermissions: keys()})
		if p.Permissions == nil || len(p.Permissions) != 0 {
			t.Fatalf("permissions = %v, want resolved and empty", p.Permissions)
		}
	})

	t.Run("a session has no subset and keeps its role's permissions", func(t *testing.T) {
		p := resolve(auth.Principal{RoleID: string(tenancy.RolePublisher)})
		if _, ok := p.Permissions["npm:publish"]; !ok {
			t.Fatalf("permissions = %v, want the publisher role's", p.Permissions)
		}
	})
}

// A scoped token minted by an admin keeps the admin role id, which must not
// make it exempt from the escalation check.
func TestMissingPermissions_ScopedAdminTokenIsNotExempt(t *testing.T) {
	store := rbactest.NewStore()
	deps := Deps{RBAC: store}
	scoped := auth.Principal{RoleID: string(tenancy.RoleAdmin), TokenPermissions: keys("npm:pull"), Permissions: keys("npm:pull")}

	missing, err := missingPermissions(t.Context(), deps, scoped, string(tenancy.RolePublisher))
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) == 0 {
		t.Fatal("a token scoped to npm:pull was allowed to grant the publisher role")
	}

	session := auth.Principal{RoleID: string(tenancy.RoleAdmin)}
	if missing, _ := missingPermissions(t.Context(), deps, session, string(tenancy.RolePublisher)); len(missing) != 0 {
		t.Fatalf("an admin session lost its exemption: %v", missing)
	}
}

// A token holding only npm:pull reads npm and nothing else, whatever its
// owner can do.
func TestScopedToken_ReadsOnlyWhatItWasGiven(t *testing.T) {
	e := newResolutionEnv(t)
	tokens := newFakeTokenStore()
	tokens.tokens["tok-npm-only"] = auth.Principal{
		TenantID: "t1", OrganizationID: "o1", UserID: "u1",
		Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), OwnerRoleID: string(tenancy.RoleAdmin),
		TokenID: "tok-1", TokenPermissions: keys("npm:pull"),
	}
	engine := gin.New()
	permissions := testPermissionResolver()
	for _, eco := range []string{registries.NPM, registries.PyPI} {
		e.create(t, "t1", eco, "main")
		g := engine.Group("/"+eco+"/:slug", withNpmAuth(tokens, permissions), ResolveRegistry(e.resolver, eco, "slug"))
		g.GET("/*path", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	}

	if rec := e.request(engine, http.MethodGet, "/npm/main/x", "tok-npm-only"); rec.Code != http.StatusOK {
		t.Errorf("npm with npm:pull: status = %d, want 200", rec.Code)
	}
	if rec := e.request(engine, http.MethodGet, "/pypi/main/x", "tok-npm-only"); rec.Code != http.StatusForbidden {
		t.Errorf("pypi with only npm:pull: status = %d, want 403", rec.Code)
	}
}
