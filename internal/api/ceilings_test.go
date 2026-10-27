package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestEffectiveTenantLimits(t *testing.T) {
	cases := []struct {
		name string
		deps Deps
		want tenancy.TenantLimits
	}{
		{"a license replaces the ceiling", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxTenants: 50}}, Ceilings: entitlement.DefaultCeilings}, tenancy.TenantLimits{Organization: 50}},
		{"a license lower than the ceiling still wins", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxTenants: 1}}, Ceilings: entitlement.DefaultCeilings}, tenancy.TenantLimits{Organization: 1}},
		{"a license that sets none keeps the ceiling", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxMirrors: 50}}, Ceilings: entitlement.DefaultCeilings}, tenancy.TenantLimits{Deployment: 2}},
		{"no license: the deployment ceiling", Deps{Entitlement: entitlement.Static{}, Ceilings: entitlement.DefaultCeilings}, tenancy.TenantLimits{Deployment: 2}},
		{"no checker: the ceiling", Deps{Ceilings: entitlement.DefaultCeilings}, tenancy.TenantLimits{Deployment: 2}},
		{"no ceiling is unlimited", Deps{Entitlement: entitlement.Static{}}, tenancy.TenantLimits{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := effectiveTenantLimits(t.Context(), tc.deps, "o1")
			if err != nil || got != tc.want {
				t.Fatalf("limits = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestEffectiveMaxMirrors(t *testing.T) {
	cases := []struct {
		name string
		deps Deps
		want int
	}{
		{"the license's limit", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxMirrors: 40}}, Ceilings: entitlement.DefaultCeilings}, 40},
		{"a license lower than the ceiling still wins", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxMirrors: 4}}, Ceilings: entitlement.DefaultCeilings}, 4},
		{"a license that sets none keeps the ceiling", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxTenants: 50}}, Ceilings: entitlement.DefaultCeilings}, 10},
		{"no license", Deps{Entitlement: entitlement.Static{}, Ceilings: entitlement.DefaultCeilings}, 10},
		{"no ceiling is unlimited", Deps{Entitlement: entitlement.Static{}}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := effectiveMaxMirrors(t.Context(), tc.deps, "o1")
			if err != nil || got != tc.want {
				t.Fatalf("limit = %d, %v; want %d", got, err, tc.want)
			}
		})
	}
}

func TestEffectiveMaxTenants(t *testing.T) {
	cases := []struct {
		name string
		deps Deps
		want int
	}{
		{"the license's limit", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxTenants: 50}}, Ceilings: entitlement.DefaultCeilings}, 50},
		{"no license: the deployment ceiling", Deps{Entitlement: entitlement.Static{}, Ceilings: entitlement.DefaultCeilings}, 2},
		{"no ceiling is unlimited", Deps{Entitlement: entitlement.Static{}}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := effectiveMaxTenants(t.Context(), tc.deps, "o1")
			if err != nil || got != tc.want {
				t.Fatalf("limit = %d, %v; want %d", got, err, tc.want)
			}
		})
	}
}

func TestEffectiveMaxHosted(t *testing.T) {
	cases := []struct {
		name string
		deps Deps
		want int
	}{
		{"the license's limit", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxHostedRegistries: 40}}, Ceilings: entitlement.DefaultCeilings}, 40},
		{"a license that sets none keeps the ceiling", Deps{Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxTenants: 50}}, Ceilings: entitlement.DefaultCeilings}, 3},
		{"no license", Deps{Entitlement: entitlement.Static{}, Ceilings: entitlement.DefaultCeilings}, 3},
		{"no ceiling is unlimited", Deps{Entitlement: entitlement.Static{}}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := effectiveMaxHosted(t.Context(), tc.deps, "o1")
			if err != nil || got != tc.want {
				t.Fatalf("limit = %d, %v; want %d", got, err, tc.want)
			}
		})
	}
}

func withCeilings(c entitlement.Ceilings) func(*Deps) {
	return func(d *Deps) { d.Ceilings = c }
}

func TestRegistries_HostedCeiling(t *testing.T) {
	e := newRegistryEnv(t, withCeilings(entitlement.DefaultCeilings))
	npm := e.mustCreate(t, hostedBody("npm", "one"))
	e.mustCreate(t, hostedBody("pypi", "two"))
	e.mustCreate(t, hostedBody("cargo", "three"))

	// The fourth is refused whatever its ecosystem.
	rec := e.do(http.MethodPost, registriesPath, "tok-admin", hostedBody("maven", "four"))
	if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeQuotaExceeded ||
		!strings.Contains(rec.Body.String(), "hosted registry limit (3)") {
		t.Fatalf("fourth hosted: %d %s", rec.Code, rec.Body.String())
	}
	if len(e.store.rows) != 3 {
		t.Fatalf("the refused registry was stored: %d rows", len(e.store.rows))
	}

	// Mirrors are counted separately.
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", mirrorBody("mirror")); rec.Code != http.StatusCreated {
		t.Fatalf("mirror beside full hosted: %d %s", rec.Code, rec.Body.String())
	}

	// Removing one frees a slot; restoring it while the slot is taken is refused.
	if rec := e.do(http.MethodDelete, registriesPath+"/"+npm.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d", rec.Code)
	}
	e.mustCreate(t, hostedBody("maven", "four"))
	rec = e.do(http.MethodPost, registriesPath+"/"+npm.ID+"/restore", "tok-admin", nil)
	if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeQuotaExceeded {
		t.Fatalf("restore into a full tenant: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistries_HostedCeilingRaisedByLicense(t *testing.T) {
	e := newRegistryEnv(t, withCeilings(entitlement.DefaultCeilings), func(d *Deps) {
		d.Entitlement = &fakeEntitlementChecker{limits: entitlement.Limits{MaxHostedRegistries: 5}}
	})
	for i, eco := range []string{"npm", "pypi", "cargo", "maven", "nuget"} {
		if rec := e.do(http.MethodPost, registriesPath, "tok-admin", hostedBody(eco, "h"+string(rune('a'+i)))); rec.Code != http.StatusCreated {
			t.Fatalf("hosted %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", hostedBody("go", "sixth")); rec.Code != http.StatusForbidden {
		t.Fatalf("sixth hosted: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistries_HostedUnlimitedWithoutCeilings(t *testing.T) {
	e := newRegistryEnv(t)
	for i, eco := range []string{"npm", "pypi", "cargo", "maven"} {
		if rec := e.do(http.MethodPost, registriesPath, "tok-admin", hostedBody(eco, "h"+string(rune('a'+i)))); rec.Code != http.StatusCreated {
			t.Fatalf("hosted %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
}
