package tenancy

import (
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/settings"
)

// Settings keys for registry signature verification. The organization sets
// a floor and a tenant can only match or tighten it (see EffectiveSettings).
const (
	// SignaturePolicyKey is the mode for every ecosystem that publishes
	// registry signatures: "off" (default), "warn" or "require".
	SignaturePolicyKey = settings.KeySignaturePolicy
	// SignaturePolicyOverridesKey maps an ecosystem to its own mode. The
	// effective mode for an ecosystem is the stricter of this and
	// SignaturePolicyKey, so an override can only tighten the base.
	SignaturePolicyOverridesKey = settings.KeySignaturePolicyOverrides
)

const (
	SignatureOff     = "off"
	SignatureWarn    = "warn"
	SignatureRequire = "require"
)

var signatureModes = []string{SignatureOff, SignatureWarn, SignatureRequire}

func signatureRank(mode any) (int, bool) {
	s, ok := mode.(string)
	if !ok {
		return 0, false
	}
	i := slices.Index(signatureModes, s)
	if i < 0 {
		return 0, false
	}
	return i, true
}

// SignaturePolicy resolves the mode for ecosystem from effective settings.
// A malformed value counts as absent.
func SignaturePolicy(settings map[string]any, ecosystem string) string {
	rank, _ := signatureRank(settings[SignaturePolicyKey])
	if overrides, ok := settings[SignaturePolicyOverridesKey].(map[string]any); ok {
		if o, ok := signatureRank(overrides[ecosystem]); ok {
			rank = max(rank, o)
		}
	}
	return signatureModes[rank]
}

// mergeSignatureSetting folds one organization signature key into effective
// (which already holds the tenant's value): the stricter mode wins, and a
// malformed value on either side counts as absent.
func mergeSignatureSetting(effective map[string]any, key string, orgVal any) bool {
	switch key {
	case SignaturePolicyKey:
		o, oOK := signatureRank(orgVal)
		t, tOK := signatureRank(effective[key])
		switch {
		case oOK && tOK:
			effective[key] = signatureModes[max(o, t)]
		case oOK:
			effective[key] = signatureModes[o]
		}
	case SignaturePolicyOverridesKey:
		effective[key] = mergeSignatureOverrides(orgVal, effective[key])
	default:
		return false
	}
	return true
}

func mergeSignatureOverrides(orgVal, tenantVal any) map[string]any {
	merged := map[string]any{}
	for _, src := range []any{tenantVal, orgVal} {
		m, _ := src.(map[string]any)
		for eco, v := range m {
			r, ok := signatureRank(v)
			if !ok {
				continue
			}
			if prev, ok := signatureRank(merged[eco]); !ok || r > prev {
				merged[eco] = signatureModes[r]
			}
		}
	}
	return merged
}

// SignatureIssue names one signature setting a write got wrong.
type SignatureIssue struct {
	Key     string
	Message string
}

// ValidateSignatureSettings checks the shape of the signature keys present
// in settings.
func ValidateSignatureSettings(settings map[string]any) []SignatureIssue {
	var issues []SignatureIssue
	want := "must be one of " + strings.Join(signatureModes, ", ")
	if v, ok := settings[SignaturePolicyKey]; ok && v != nil {
		if _, ok := signatureRank(v); !ok {
			issues = append(issues, SignatureIssue{SignaturePolicyKey, want})
		}
	}
	if v, ok := settings[SignaturePolicyOverridesKey]; ok && v != nil {
		m, isMap := v.(map[string]any)
		if !isMap {
			issues = append(issues, SignatureIssue{SignaturePolicyOverridesKey, "must map an ecosystem to a mode"})
		}
		for eco, mode := range m {
			if _, ok := signatureRank(mode); !ok || strings.TrimSpace(eco) == "" {
				issues = append(issues, SignatureIssue{SignaturePolicyOverridesKey + "." + eco, want})
			}
		}
	}
	return issues
}

// ValidateSignatureFloors reports each signature value in
// proposedTenantSettings that is looser than the organization's, so the
// tenant settings write can reject it rather than persist a value that
// EffectiveSettings would override on every read. A malformed value on
// either side is not a violation here; ValidateSignatureSettings covers it.
func ValidateSignatureFloors(proposedTenantSettings, orgSettings map[string]any) []SignatureIssue {
	var issues []SignatureIssue
	orgRank, _ := signatureRank(orgSettings[SignaturePolicyKey])
	orgOverrides, _ := orgSettings[SignaturePolicyOverridesKey].(map[string]any)

	if t, ok := signatureRank(proposedTenantSettings[SignaturePolicyKey]); ok && t < orgRank {
		issues = append(issues, SignatureIssue{SignaturePolicyKey, "must be at least " + signatureModes[orgRank] + " — your organization requires it"})
	}
	if overrides, ok := proposedTenantSettings[SignaturePolicyOverridesKey].(map[string]any); ok {
		for eco, v := range overrides {
			t, ok := signatureRank(v)
			if !ok {
				continue
			}
			floor := orgRank
			if o, ok := signatureRank(orgOverrides[eco]); ok {
				floor = max(floor, o)
			}
			if t < floor {
				issues = append(issues, SignatureIssue{SignaturePolicyOverridesKey + "." + eco, "must be at least " + signatureModes[floor] + " — your organization requires it"})
			}
		}
	}
	return issues
}
