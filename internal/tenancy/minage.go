package tenancy

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/settings"
)

// Settings keys for the minimum release age policy. Every one merges
// toward the stricter side: the organization sets a floor, and a tenant
// can only match or tighten it (see EffectiveSettings).
const (
	// MinAgeDaysKey is the number of days a version must have been
	// published before it can be consumed: DefaultMinAgeDays when unset, and
	// 0 means no policy.
	MinAgeDaysKey = settings.KeyMinAgeDays
	// MinAgeOverridesKey maps an ecosystem to its own day count. The
	// effective age for an ecosystem is the larger of this and
	// MinAgeDaysKey, so an override can only tighten the base.
	MinAgeOverridesKey = settings.KeyMinAgeOverrides
	// MinAgeUnknownActionKey says what happens when an ecosystem that
	// carries publish times has none for a version: "block" (default) or
	// "allow".
	MinAgeUnknownActionKey = settings.KeyMinAgeUnknownAction
	// MinAgeSecurityFixBypassKey lets a version that fixes a known
	// advisory skip the age check: "auto" (default) or "off".
	MinAgeSecurityFixBypassKey = settings.KeyMinAgeSecurityFixBypass
	// MinAgeFirstSeenKey is an organization-only setting: "off" (default)
	// or "enforce". Enforced, a version whose publish time the publisher
	// states is also held for the minimum age after the registry first saw
	// it; off still records when versions are first seen.
	MinAgeFirstSeenKey = settings.KeyMinAgeFirstSeen
)

// DefaultMinAgeDays is the minimum age when none is set.
const DefaultMinAgeDays = 7.0

const (
	MinAgeActionBlock = "block"
	MinAgeActionAllow = "allow"

	MinAgeBypassOff  = "off"
	MinAgeBypassAuto = "auto"

	MinAgeFirstSeenEnforce = "enforce"
	MinAgeFirstSeenOff     = "off"
)

// MinAgePolicy is the resolved minimum-age policy for one ecosystem.
type MinAgePolicy struct {
	// Age is how old a version must be; zero means no policy.
	Age time.Duration
	// BlockUnknown is true when a missing publish time blocks.
	BlockUnknown bool
	// SecurityFixBypass is true when a version that fixes an advisory
	// skips the age check.
	SecurityFixBypass bool
	// FirstSeenFloor is true when the organization enforces it: a version
	// whose publish time a publisher states is held until the age has passed
	// since the registry first saw it.
	FirstSeenFloor bool
}

// MinAge resolves the policy for ecosystem from effective settings.
func MinAge(settings map[string]any, ecosystem string) MinAgePolicy {
	days, ok := nonNegativeDays(settings[MinAgeDaysKey])
	if !ok {
		days = DefaultMinAgeDays
	}
	if overrides, ok := settings[MinAgeOverridesKey].(map[string]any); ok {
		if o, ok := nonNegativeDays(overrides[ecosystem]); ok {
			days = max(days, o)
		}
	}
	return MinAgePolicy{
		Age:               time.Duration(days * float64(24*time.Hour)),
		BlockUnknown:      settings[MinAgeUnknownActionKey] != MinAgeActionAllow,
		SecurityFixBypass: settings[MinAgeSecurityFixBypassKey] != MinAgeBypassOff,
		FirstSeenFloor:    settings[MinAgeFirstSeenKey] == MinAgeFirstSeenEnforce,
	}
}

func nonNegativeDays(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, n >= 0
	case int:
		return float64(n), n >= 0
	case int64:
		return float64(n), n >= 0
	}
	return 0, false
}

// mergeMinAgeSetting folds one organization min-age key into effective
// (which already holds the tenant's value): the larger day count wins, the
// strictest enum wins, and a malformed value on either side counts as
// absent.
func mergeMinAgeSetting(effective map[string]any, key string, orgVal any) bool {
	switch key {
	case MinAgeDaysKey:
		o, oOK := nonNegativeDays(orgVal)
		t, tOK := nonNegativeDays(effective[key])
		switch {
		case oOK && tOK:
			effective[key] = max(o, t)
		case oOK:
			effective[key] = o
		}
	case MinAgeOverridesKey:
		effective[key] = mergeMinAgeOverrides(orgVal, effective[key])
	case MinAgeUnknownActionKey:
		if orgVal == MinAgeActionBlock || effective[key] != MinAgeActionBlock && orgVal == MinAgeActionAllow {
			effective[key] = orgVal
		}
	case MinAgeSecurityFixBypassKey:
		if orgVal == MinAgeBypassOff || effective[key] != MinAgeBypassOff && orgVal == MinAgeBypassAuto {
			effective[key] = orgVal
		}
	default:
		return false
	}
	return true
}

// orgRequiresMinAge reports whether an organization sets a minimum age, for
// every ecosystem or for one.
func orgRequiresMinAge(org map[string]any) bool {
	if d, _ := nonNegativeDays(org[MinAgeDaysKey]); d > 0 {
		return true
	}
	overrides, _ := org[MinAgeOverridesKey].(map[string]any)
	for _, v := range overrides {
		if d, _ := nonNegativeDays(v); d > 0 {
			return true
		}
	}
	return false
}

// orgRequiresMinAgeFor reports whether an organization sets a minimum age that
// applies to ecosystem. The default age is the tenant's to turn off, so it is
// no requirement.
func orgRequiresMinAgeFor(org map[string]any, ecosystem string) bool {
	if d, _ := nonNegativeDays(org[MinAgeDaysKey]); d > 0 {
		return true
	}
	overrides, _ := org[MinAgeOverridesKey].(map[string]any)
	d, _ := nonNegativeDays(overrides[ecosystem])
	return d > 0
}

// orgHoldsStrict reports whether the organization holds its tenants to the
// strict value of an enum key: it set it, or it requires a minimum age and has
// not set the loose one, so its own policy runs on the strict default.
func orgHoldsStrict(org map[string]any, key, strict, loose string) bool {
	return org[key] == strict || org[key] != loose && orgRequiresMinAge(org)
}

// applyMinAgeDefaults overrides a tenant's loose enum value where the
// organization relies on the strict default. The security-fix bypass
// defaults to the loose value, so only an organization that sets it off
// holds its tenants to off, which the merge already does.
func applyMinAgeDefaults(effective, org map[string]any) {
	if effective[MinAgeUnknownActionKey] == MinAgeActionAllow && orgHoldsStrict(org, MinAgeUnknownActionKey, MinAgeActionBlock, MinAgeActionAllow) {
		effective[MinAgeUnknownActionKey] = MinAgeActionBlock
	}
}

func mergeMinAgeOverrides(orgVal, tenantVal any) map[string]any {
	merged := map[string]any{}
	for _, src := range []any{tenantVal, orgVal} {
		m, _ := src.(map[string]any)
		for eco, v := range m {
			d, ok := nonNegativeDays(v)
			if !ok {
				continue
			}
			if prev, ok := merged[eco].(float64); !ok || d > prev {
				merged[eco] = d
			}
		}
	}
	return merged
}

// MinAgeIssue names one min-age setting a write got wrong.
type MinAgeIssue struct {
	Key     string
	Message string
}

// ValidateMinAgeSettings checks the shape of the min-age keys present in
// settings.
func ValidateMinAgeSettings(settings map[string]any) []MinAgeIssue {
	var issues []MinAgeIssue
	if v, ok := settings[MinAgeDaysKey]; ok && v != nil {
		if _, ok := nonNegativeDays(v); !ok {
			issues = append(issues, MinAgeIssue{MinAgeDaysKey, "must be a number of days, 0 or more"})
		}
	}
	if v, ok := settings[MinAgeOverridesKey]; ok && v != nil {
		m, isMap := v.(map[string]any)
		if !isMap {
			issues = append(issues, MinAgeIssue{MinAgeOverridesKey, "must map an ecosystem to a number of days"})
		}
		for eco, d := range m {
			if _, ok := nonNegativeDays(d); !ok || strings.TrimSpace(eco) == "" {
				issues = append(issues, MinAgeIssue{MinAgeOverridesKey + "." + eco, "must be a number of days, 0 or more"})
			}
		}
	}
	issues = appendEnumIssue(issues, settings, MinAgeUnknownActionKey, MinAgeActionBlock, MinAgeActionAllow)
	issues = appendEnumIssue(issues, settings, MinAgeSecurityFixBypassKey, MinAgeBypassOff, MinAgeBypassAuto)
	return issues
}

func appendEnumIssue(issues []MinAgeIssue, settings map[string]any, key string, allowed ...string) []MinAgeIssue {
	v, ok := settings[key]
	if !ok || v == nil {
		return issues
	}
	if s, isStr := v.(string); isStr && slices.Contains(allowed, s) {
		return issues
	}
	return append(issues, MinAgeIssue{key, "must be one of " + strings.Join(allowed, ", ")})
}

// ValidateMinAgeFloors reports each min-age value in proposedTenantSettings
// that is looser than the organization's. Written for the tenant settings
// write to reject such a value with a 422 rather than silently persist one
// that EffectiveSettings would override on every read. A malformed value
// on either side is not a violation here; ValidateMinAgeSettings covers it.
func ValidateMinAgeFloors(proposedTenantSettings, orgSettings map[string]any) []MinAgeIssue {
	var issues []MinAgeIssue
	orgDays, _ := nonNegativeDays(orgSettings[MinAgeDaysKey])
	orgOverrides, _ := orgSettings[MinAgeOverridesKey].(map[string]any)

	if t, ok := nonNegativeDays(proposedTenantSettings[MinAgeDaysKey]); ok && t < orgDays {
		issues = append(issues, MinAgeIssue{MinAgeDaysKey, "must be at least " + formatMinAgeDays(orgDays) + " — your organization requires it"})
	}
	if overrides, ok := proposedTenantSettings[MinAgeOverridesKey].(map[string]any); ok {
		for eco, v := range overrides {
			t, ok := nonNegativeDays(v)
			if !ok {
				continue
			}
			floor := orgDays
			if o, ok := nonNegativeDays(orgOverrides[eco]); ok {
				floor = max(floor, o)
			}
			if t < floor {
				issues = append(issues, MinAgeIssue{MinAgeOverridesKey + "." + eco, "must be at least " + formatMinAgeDays(floor) + " — your organization requires it"})
			}
		}
	}
	if proposedTenantSettings[MinAgeUnknownActionKey] == MinAgeActionAllow && orgHoldsStrict(orgSettings, MinAgeUnknownActionKey, MinAgeActionBlock, MinAgeActionAllow) {
		issues = append(issues, MinAgeIssue{MinAgeUnknownActionKey, "must be block — your organization requires it"})
	}
	if proposedTenantSettings[MinAgeSecurityFixBypassKey] == MinAgeBypassAuto && orgSettings[MinAgeSecurityFixBypassKey] == MinAgeBypassOff {
		issues = append(issues, MinAgeIssue{MinAgeSecurityFixBypassKey, "must be off — your organization requires it"})
	}
	return issues
}

func formatMinAgeDays(d float64) string { return fmt.Sprintf("%g days", d) }
