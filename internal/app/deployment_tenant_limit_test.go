package app

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/entitlement"
)

type limitsChecker struct {
	entitlement.Static
	limits entitlement.Limits
	err    error
}

func (c limitsChecker) LimitsFor(context.Context, string) (entitlement.Limits, error) {
	return c.limits, c.err
}

func TestDeploymentTenantLimit(t *testing.T) {
	cases := []struct {
		name     string
		checker  limitsChecker
		ceilings entitlement.Ceilings
		want     int
	}{
		{"unlicensed gets the ceiling", limitsChecker{}, entitlement.DefaultCeilings, 2},
		{"a license that sets tenants lifts it", limitsChecker{limits: entitlement.Limits{MaxTenants: 50}}, entitlement.DefaultCeilings, 0},
		{"a license that sets other limits does not", limitsChecker{limits: entitlement.Limits{MaxHostedRegistries: 9}}, entitlement.DefaultCeilings, 2},
		{"an edition with no ceiling is unlimited", limitsChecker{}, entitlement.Ceilings{}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := deploymentTenantLimit(tc.checker, tc.ceilings)(t.Context())
			if err != nil || got != tc.want {
				t.Fatalf("limit = %d, %v; want %d", got, err, tc.want)
			}
		})
	}

	boom := errors.New("lookup failed")
	if _, err := deploymentTenantLimit(limitsChecker{err: boom}, entitlement.DefaultCeilings)(t.Context()); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want the lookup error", err)
	}
}
