package api

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/settings"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

func TestAdvisoryCheckForDetail(t *testing.T) {
	ctx := context.Background()
	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	licensed := &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureAdvisoryBlock: true}}
	deps := func(r cache.SettingsResolver, ent entitlement.Checker) Deps {
		gw := cache.New(storagetest.Shared{Store: storagetest.NewPresignStore()})
		gw.Settings = r
		return Deps{Gateway: gw, Entitlement: ent}
	}
	bothOn := fakeSettingsResolver{settings: map[string]any{
		settings.KeyAdvisoryBlockEnabled:   true,
		settings.KeyAdvisoryBlockFirstPull: true,
	}}

	got := advisoryCheckForDetail(ctx, deps(bothOn, licensed), principal, "t1")
	if got == nil || !got.Enabled || !got.FirstPull {
		t.Errorf("both on = %+v", got)
	}

	// Advisory blocking is opt-in: nothing set means off.
	got = advisoryCheckForDetail(ctx, deps(fakeSettingsResolver{settings: map[string]any{}}, licensed), principal, "t1")
	if got == nil || got.Enabled || got.FirstPull {
		t.Errorf("nothing set = %+v, want both off", got)
	}

	// Unlicensed, the settings decide nothing, so nothing is reported.
	if got := advisoryCheckForDetail(ctx, deps(bothOn, &fakeEntitlementChecker{}), principal, "t1"); got != nil {
		t.Errorf("unlicensed = %+v, want omitted", got)
	}
	if got := advisoryCheckForDetail(ctx, deps(bothOn, &fakeEntitlementChecker{err: errors.New("down")}), principal, "t1"); got != nil {
		t.Errorf("failed licence lookup = %+v, want omitted", got)
	}
	if got := advisoryCheckForDetail(ctx, deps(fakeSettingsResolver{err: errors.New("down")}, licensed), principal, "t1"); got != nil {
		t.Errorf("failed read = %+v, want omitted", got)
	}
	if got := advisoryCheckForDetail(ctx, Deps{}, principal, "t1"); got != nil {
		t.Errorf("no gateway = %+v, want omitted", got)
	}
}
