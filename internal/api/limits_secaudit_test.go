package api

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/entitlement"
)

// An organization with no plan (SaaS: no subscription row, or a canceled one)
// resolves to zero Limits, and the SaaS edition declares zero Ceilings, so
// every effective limit comes out 0, which every caller reads as unlimited.
// The OSS defaults, by contrast, cap the same organization.
func TestSecaudit_NoPlanAndNoCeilingsIsUnlimited(t *testing.T) {
	ctx := t.Context()
	saas := Deps{Entitlement: entitlement.Static{}, Ceilings: entitlement.Ceilings{}}
	oss := Deps{Entitlement: entitlement.Static{}, Ceilings: entitlement.DefaultCeilings}

	check := func(name string, deps Deps, want [4]int) {
		t.Helper()
		tenants, _ := effectiveMaxTenants(ctx, deps, "org")
		hosted, _ := effectiveMaxHosted(ctx, deps, "org")
		mirrors, _ := effectiveMaxMirrors(ctx, deps, "org")
		hosts, _ := effectiveMaxRegistryHostnames(ctx, deps, "org")
		if got := [4]int{tenants, hosted, mirrors, hosts}; got != want {
			t.Errorf("%s: tenants/hosted/mirrors/hostnames = %v, want %v", name, got, want)
		}
	}
	check("oss defaults", oss, [4]int{2, 3, 10, 3})
	check("saas zero ceilings, org without a plan", saas, [4]int{0, 0, 0, 0})
}
