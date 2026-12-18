package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var unmappedResource = planlimit.New("limits_test_unmapped")

func TestWriteLimitError(t *testing.T) {
	write := func(err error, msg ...string) (*httptest.ResponseRecorder, bool) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/x", nil)
		return rec, WriteLimitError(c, err, msg...)
	}

	cases := []struct {
		name string
		err  error
		msg  []string
		code int
		want string
	}{
		{"tenants", &planlimit.Error{Resource: planlimit.Tenants, Limit: 3, Used: 3}, nil, http.StatusForbidden, "organization has reached its tenant limit (3)"},
		{"mirrors", &planlimit.Error{Resource: planlimit.Mirrors, Limit: 2, Used: 2}, nil, http.StatusForbidden, "tenant has reached its mirror limit (2); more mirrors need an enterprise license"},
		{"deployment tenants", &planlimit.Error{Resource: planlimit.DeploymentTenants, Limit: 2, Used: 2}, nil, http.StatusForbidden, "this deployment has reached its tenant limit (2); more tenants need an enterprise license"},
		{"hosted registries", &planlimit.Error{Resource: planlimit.HostedRegistries, Limit: 3, Used: 3}, nil, http.StatusForbidden, "tenant has reached its hosted registry limit (3); more hosted registries need an enterprise license"},
		{"unmapped resource still fails closed", &planlimit.Error{Resource: unmappedResource, Limit: 7, Used: 7}, nil, http.StatusForbidden, "plan limit reached (7)"},
		{"message override", &planlimit.Error{Resource: planlimit.Tenants, Limit: 3, Used: 3}, []string{"custom"}, http.StatusForbidden, "custom"},
		{"busy", planlimit.ErrBusy, nil, http.StatusServiceUnavailable, "retry shortly"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, handled := write(tc.err, tc.msg...)
			if !handled || rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("handled=%v status=%d body=%s", handled, rec.Code, rec.Body.String())
			}
			if tc.code == http.StatusForbidden && decodeErr(t, rec).Error.Code != CodeQuotaExceeded {
				t.Fatalf("code = %q", decodeErr(t, rec).Error.Code)
			}
			if tc.code == http.StatusServiceUnavailable && rec.Header().Get("Retry-After") == "" {
				t.Fatal("503 without Retry-After")
			}
		})
	}
	if rec, handled := write(nil); handled || rec.Code != http.StatusOK {
		t.Fatalf("nil error handled: %v %d", handled, rec.Code)
	}
	if _, handled := write(context.Canceled); handled {
		t.Fatal("an unrelated error was handled")
	}
}

type busyTenancy struct{ *fakeOrgTenantTenancy }

func (busyTenancy) CreateTenantWithinLimit(context.Context, string, string, string, tenancy.TenantLimits) (tenancy.Tenant, error) {
	return tenancy.Tenant{}, planlimit.ErrBusy
}

func TestCreateOrgTenantHandler_BusyLockIs503(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}
	deps := Deps{Org: orgStore, Tenancy: busyTenancy{newFakeOrgTenantTenancy()}}
	c, rec := newCreateOrgTenantRequest("org1")
	c.Set(principalContextKey, withOrgRolePermissions(auth.Principal{OrganizationID: "org1", UserID: testOrgOwner, Role: tenancy.RoleAdmin}, tenancy.OrgRoleOwner))
	createOrgTenantHandler(deps)(c)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
}

func TestRestoreOrgTenant_OverLimit403(t *testing.T) {
	store := rbactest.NewStore()
	owner := orgOwner(t, store, "t1")
	params := gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "gone"}}

	restore := func(max, live int) (*httptest.ResponseRecorder, *fakeOrgTenantTenancy) {
		ft := newFakeOrgTenantTenancy(alice)
		ft.tenantsPerOrg = live
		ft.removed["gone"] = tenancy.Tenant{ID: "gone", OrganizationID: "org1", Name: "Gone", Slug: "gone"}
		deps := orgDeps(ft, store)
		deps.Org = &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}
		deps.Entitlement = &fakeEntitlementChecker{limits: entitlement.Limits{MaxTenants: max}}
		c, w := orgTenantRequest(t, http.MethodPost, "/x", nil, owner, params)
		restoreOrgTenantHandler(deps)(c)
		return w, ft
	}

	rec, ft := restore(1, 1)
	if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeQuotaExceeded || !strings.Contains(rec.Body.String(), "(1)") {
		t.Fatalf("at the limit: status = %d (%s)", rec.Code, rec.Body)
	}
	if _, stillRemoved := ft.removed["gone"]; !stillRemoved {
		t.Fatal("a refused restore must leave the tenant removed")
	}
	if rec, _ := restore(2, 1); rec.Code != http.StatusOK {
		t.Fatalf("with room: status = %d (%s)", rec.Code, rec.Body)
	}
	if rec, _ := restore(0, 5); rec.Code != http.StatusOK {
		t.Fatalf("unlimited: status = %d (%s)", rec.Code, rec.Body)
	}
}

// The mirror ceiling does not apply to a hosted registry.
func TestRegistries_HostedCreateIgnoresMirrorQuota(t *testing.T) {
	e := newRegistryEnv(t, withCeilings(entitlement.Ceilings{MaxMirrors: 1}))
	e.mustCreate(t, mirrorBody("a"))
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", mirrorBody("b")); rec.Code != http.StatusForbidden {
		t.Fatalf("second mirror: %d %s", rec.Code, rec.Body.String())
	}
	e.mustCreate(t, map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "internal"})
}

// A restore past retention is a 409 even when the tenant is full; inside
// retention a full tenant is a 403.
func TestRestoreRegistryHandler_RetentionVsQuotaOrder(t *testing.T) {
	e := newRegistryEnv(t, withCeilings(entitlement.Ceilings{MaxMirrors: 1}))
	a := e.mustCreate(t, mirrorBody("a"))
	if rec := e.do(http.MethodDelete, registriesPath+"/"+a.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	e.mustCreate(t, mirrorBody("b"))

	restore := func() *httptest.ResponseRecorder {
		return e.do(http.MethodPost, registriesPath+"/"+a.ID+"/restore", "tok-admin", nil)
	}
	if rec := restore(); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "quota_exceeded") {
		t.Fatalf("inside retention: %d %s", rec.Code, rec.Body.String())
	}

	e.store.mu.Lock()
	row := e.store.rows[a.ID]
	old := time.Now().AddDate(0, 0, -(registries.DefaultRetentionDays + 1))
	row.DeletedAt = &old
	e.store.rows[a.ID] = row
	e.store.mu.Unlock()
	if rec := restore(); rec.Code != http.StatusConflict {
		t.Fatalf("past retention while full: %d %s", rec.Code, rec.Body.String())
	}
}

// A license that sets no limit leaves the deployment's ceilings in force, and a
// ceiling of 0 is no limit.
func TestEffectiveLimits_FallBackToCeilings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ceilings entitlement.Ceilings
		want     [4]int
	}{
		{"default ceilings", entitlement.DefaultCeilings, [4]int{2, 3, 10, 3}},
		{"no ceilings", entitlement.Ceilings{}, [4]int{}},
	} {
		deps := Deps{Entitlement: entitlement.Static{}, Ceilings: tc.ceilings}
		var got [4]int
		for i, limit := range []func(context.Context, Deps, string) (int, error){
			effectiveMaxTenants, effectiveMaxHosted, effectiveMaxMirrors, effectiveMaxRegistryHostnames,
		} {
			n, err := limit(t.Context(), deps, "org")
			if err != nil {
				t.Fatal(err)
			}
			got[i] = n
		}
		if got != tc.want {
			t.Errorf("%s: tenants/hosted/mirrors/hostnames = %v, want %v", tc.name, got, tc.want)
		}
	}
}
