package tenancy

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/org"
)

// fakeEffectiveSettingsTenants is a Store double exercising only
// GetTenant — embedding the nil interface means any other method panics
// on use, same posture as this repo's other single-purpose fakes (e.g.
// cmd/kurra's fakeOnChangeTenancyStore).
type fakeEffectiveSettingsTenants struct {
	Store
	tenant Tenant
}

func (f fakeEffectiveSettingsTenants) GetTenant(context.Context, string) (Tenant, error) {
	return f.tenant, nil
}

// fakeEffectiveSettingsOrgs is an org.Store double exercising only
// GetOrganization.
type fakeEffectiveSettingsOrgs struct {
	org.Store
	organization org.Organization
}

func (f fakeEffectiveSettingsOrgs) GetOrganization(context.Context, string) (org.Organization, error) {
	return f.organization, nil
}

// effectiveSettingsFor is EffectiveSettings, wired to fakes carrying
// exactly tenantSettings/orgSettings — every test below only cares
// about the merge result, not tenant/org identity.
func effectiveSettingsFor(t *testing.T, tenantSettings, orgSettings map[string]any) map[string]any {
	t.Helper()
	tenants := fakeEffectiveSettingsTenants{tenant: Tenant{ID: "t1", OrganizationID: "o1", Settings: tenantSettings}}
	orgs := fakeEffectiveSettingsOrgs{organization: org.Organization{ID: "o1", Settings: orgSettings}}
	effective, err := EffectiveSettings(context.Background(), tenants, orgs, "t1")
	if err != nil {
		t.Fatalf("EffectiveSettings: %v", err)
	}
	return effective
}

func TestEffectiveSettings_NonFloorKey_OrganizationAlwaysOverrides(t *testing.T) {
	// Regression check: the floor exception must not leak onto every
	// other key — a plain boolean toggle like this one keeps the
	// original flat-override rule exactly.
	effective := effectiveSettingsFor(t,
		map[string]any{"advisory_block_enabled": false},
		map[string]any{"advisory_block_enabled": true},
	)
	if got := effective["advisory_block_enabled"]; got != true {
		t.Fatalf("expected the organization's value to win outright, got %v", got)
	}
}

// An organization's fetch_mode is not undone by a tenant's per-ecosystem
// overrides, which would otherwise win over it. A pin of the retired direct
// still pins.
func TestEffectiveSettings_OrgFetchModeDropsTenantOverrides(t *testing.T) {
	tenantOverrides := map[string]any{"fetch_mode_overrides": map[string]any{"npm": "direct"}}
	effective := effectiveSettingsFor(t, tenantOverrides, map[string]any{"fetch_mode": "cache_first"})
	if _, ok := effective["fetch_mode_overrides"]; ok || effective["fetch_mode"] != "cache_first" {
		t.Fatalf("effective = %v, want the organization's fetch_mode and no tenant overrides", effective)
	}

	effective = effectiveSettingsFor(t, map[string]any{"fetch_mode_overrides": map[string]any{"npm": "cache_first"}}, map[string]any{"fetch_mode": "direct"})
	if _, ok := effective["fetch_mode_overrides"]; ok || effective["fetch_mode"] != "direct" {
		t.Fatalf("effective = %v, want the organization's direct pin and no tenant overrides", effective)
	}

	orgOverrides := map[string]any{"fetch_mode": "cache_first", "fetch_mode_overrides": map[string]any{"go": "direct"}}
	effective = effectiveSettingsFor(t, tenantOverrides, orgOverrides)
	if got, _ := effective["fetch_mode_overrides"].(map[string]any); len(got) != 1 || got["go"] != "direct" {
		t.Fatalf("overrides = %v, want only the organization's own", effective["fetch_mode_overrides"])
	}

	effective = effectiveSettingsFor(t, tenantOverrides, map[string]any{})
	if got, _ := effective["fetch_mode_overrides"].(map[string]any); got["npm"] != "direct" {
		t.Fatalf("without an organization fetch_mode the tenant's overrides apply, got %v", effective)
	}
}

func TestEffectiveSettings_NonFloorKey_TenantOnlyKeepsTenantValue(t *testing.T) {
	effective := effectiveSettingsFor(t,
		map[string]any{"disabled_ecosystems": []string{"cargo"}},
		map[string]any{},
	)
	got, ok := effective["disabled_ecosystems"].([]string)
	if !ok || len(got) != 1 || got[0] != "cargo" {
		t.Fatalf("expected the tenant's own value untouched, got %#v", effective["disabled_ecosystems"])
	}
}

// TestEffectiveSettings_FloorKey_OrgFloor_PullsBelowFloorTenantUp is the
// worked example: org requires at least "high", a tenant with nothing
// set (severityRankOf reports not-ok, same as an unranked value) gets
// pulled up to the floor.
func TestEffectiveSettings_FloorKey_OrgFloor_PullsBelowFloorTenantUp(t *testing.T) {
	effective := effectiveSettingsFor(t,
		map[string]any{},
		map[string]any{AdvisoryBlockSeverityKey: "high"},
	)
	if got := effective[AdvisoryBlockSeverityKey]; got != "high" {
		t.Fatalf("expected the org's floor to apply to an unset tenant, got %v", got)
	}
}

// TestEffectiveSettings_FloorKey_TenantAlreadyAtFloor_TenantValueStands
// covers a tenant sitting exactly on the floor: no change needed either
// way, but must resolve to that shared value, not an error or a
// different one.
func TestEffectiveSettings_FloorKey_TenantAlreadyAtFloor_TenantValueStands(t *testing.T) {
	effective := effectiveSettingsFor(t,
		map[string]any{AdvisoryBlockSeverityKey: "high"},
		map[string]any{AdvisoryBlockSeverityKey: "high"},
	)
	if got := effective[AdvisoryBlockSeverityKey]; got != "high" {
		t.Fatalf("expected the tenant's at-the-floor value to stand, got %v", got)
	}
}

// TestEffectiveSettings_FloorKey_TenantAboveFloor_TenantValueStands is
// the wireframe's other worked example: a tenant on "critical" (further
// from the floor, towards the loosest end of the vocabulary) keeps its
// own value — the floor is a minimum position, not a pin, so a tenant
// past it is untouched.
func TestEffectiveSettings_FloorKey_TenantAboveFloor_TenantValueStands(t *testing.T) {
	effective := effectiveSettingsFor(t,
		map[string]any{AdvisoryBlockSeverityKey: "critical"},
		map[string]any{AdvisoryBlockSeverityKey: "high"},
	)
	if got := effective[AdvisoryBlockSeverityKey]; got != "critical" {
		t.Fatalf("expected the tenant's above-the-floor value to stand, got %v", got)
	}
}

// TestEffectiveSettings_FloorKey_TenantBelowFloor_OrgFloorWins is the
// direction-check that would silently invert if floorMergeSeverity's
// comparison were ever flipped: org requires at least "high", a tenant
// that tried to drop to "low" (below the floor's position in the
// vocabulary) gets overridden up to the floor.
func TestEffectiveSettings_FloorKey_TenantBelowFloor_OrgFloorWins(t *testing.T) {
	effective := effectiveSettingsFor(t,
		map[string]any{AdvisoryBlockSeverityKey: "low"},
		map[string]any{AdvisoryBlockSeverityKey: "high"},
	)
	if got := effective[AdvisoryBlockSeverityKey]; got != "high" {
		t.Fatalf("expected the org's floor to override the tenant's below-floor choice, got %v", got)
	}
}

func TestEffectiveSettings_FloorKey_EqualValues_EitherWayIsFine(t *testing.T) {
	effective := effectiveSettingsFor(t,
		map[string]any{AdvisoryBlockSeverityKey: "high"},
		map[string]any{AdvisoryBlockSeverityKey: "high"},
	)
	if got := effective[AdvisoryBlockSeverityKey]; got != "high" {
		t.Fatalf("expected \"high\" either way, got %v", got)
	}
}

// TestEffectiveSettings_FloorKey_MalformedOrgValue_FallsBackToTenant
// covers a real operational hazard: a typo'd org setting
// ("crtical") must never silently win a floor comparison — that would
// let a config mistake override every tenant's real, valid choice.
func TestEffectiveSettings_FloorKey_MalformedOrgValue_FallsBackToTenant(t *testing.T) {
	effective := effectiveSettingsFor(t,
		map[string]any{AdvisoryBlockSeverityKey: "high"},
		map[string]any{AdvisoryBlockSeverityKey: "crtical"},
	)
	if got := effective[AdvisoryBlockSeverityKey]; got != "high" {
		t.Fatalf("expected a malformed org value to fall back to the tenant's own, got %v", got)
	}
}

// TestEffectiveSettings_FloorKey_MalformedTenantValue_OrgFloorApplies
// is the malformed value's mirror: a tenant's wrong-typed/stale value
// (e.g. a bool left over from before this key meant anything) must be
// treated the same as "unset," not as an unrankable value that
// somehow beats the org's real floor.
func TestEffectiveSettings_FloorKey_MalformedTenantValue_OrgFloorApplies(t *testing.T) {
	effective := effectiveSettingsFor(t,
		map[string]any{AdvisoryBlockSeverityKey: true},
		map[string]any{AdvisoryBlockSeverityKey: "critical"},
	)
	if got := effective[AdvisoryBlockSeverityKey]; got != "critical" {
		t.Fatalf("expected the org's floor to apply over a malformed tenant value, got %v", got)
	}
}

func TestValidateSeverityFloors_BelowFloor_ReportsAViolation(t *testing.T) {
	violations := ValidateSeverityFloors(
		map[string]any{AdvisoryBlockSeverityKey: "low"},
		map[string]any{AdvisoryBlockSeverityKey: "high"},
	)
	if len(violations) != 1 || violations[0].Key != AdvisoryBlockSeverityKey || violations[0].Floor != "high" {
		t.Fatalf("expected one violation naming %s with floor \"high\", got %#v", AdvisoryBlockSeverityKey, violations)
	}
}

func TestValidateSeverityFloors_AtOrAboveFloor_NoViolation(t *testing.T) {
	for _, tenantVal := range []string{"high", "critical"} {
		violations := ValidateSeverityFloors(
			map[string]any{AdvisoryBlockSeverityKey: tenantVal},
			map[string]any{AdvisoryBlockSeverityKey: "high"},
		)
		if len(violations) != 0 {
			t.Fatalf("tenant value %q: expected no violation, got %#v", tenantVal, violations)
		}
	}
}

func TestValidateSeverityFloors_NoOrgFloorForThatKey_NoViolation(t *testing.T) {
	violations := ValidateSeverityFloors(
		map[string]any{AdvisoryBlockSeverityKey: "low"},
		map[string]any{}, // org hasn't set a floor for this key
	)
	if len(violations) != 0 {
		t.Fatalf("expected no violation when the org has no floor set, got %#v", violations)
	}
}

func TestValidateSeverityFloors_MalformedValueOnEitherSide_NoViolation(t *testing.T) {
	// Same "wrong-typed means absent" posture as floorMergeSeverity
	// itself — this validator isn't the place to catch a malformed
	// value, just a validly-ranked one that's genuinely below a
	// validly-ranked floor.
	violations := ValidateSeverityFloors(
		map[string]any{AdvisoryBlockSeverityKey: true},
		map[string]any{AdvisoryBlockSeverityKey: "high"},
	)
	if len(violations) != 0 {
		t.Fatalf("expected no violation for a malformed tenant value, got %#v", violations)
	}

	violations = ValidateSeverityFloors(
		map[string]any{AdvisoryBlockSeverityKey: "low"},
		map[string]any{AdvisoryBlockSeverityKey: "crtical"},
	)
	if len(violations) != 0 {
		t.Fatalf("expected no violation for a malformed org floor value, got %#v", violations)
	}
}

func TestValidateSeverityFloors_KeyNotInProposedSettings_NoViolation(t *testing.T) {
	// A settings PUT that doesn't touch this key at all must never be
	// rejected over a floor it isn't even proposing to change.
	violations := ValidateSeverityFloors(
		map[string]any{"disabled_ecosystems": []string{"cargo"}},
		map[string]any{AdvisoryBlockSeverityKey: "high"},
	)
	if len(violations) != 0 {
		t.Fatalf("expected no violation when the key isn't in the proposed settings, got %#v", violations)
	}
}

func TestValidateSeverityFloors_OtherKeysIgnored(t *testing.T) {
	violations := ValidateSeverityFloors(
		map[string]any{"some_other_severity": "low"},
		map[string]any{"some_other_severity": "high"},
	)
	if len(violations) != 0 {
		t.Fatalf("expected only the advisory severity key to be floored, got %#v", violations)
	}
}
