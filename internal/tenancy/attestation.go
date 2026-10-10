package tenancy

import (
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/settings"
)

// Settings keys for build attestation verification: a signed statement, kept
// with a cached file, of who built it. The organization sets a floor and a
// tenant can only match or tighten it (see EffectiveSettings).
const (
	// AttestationPolicyKey is the mode for every ecosystem that publishes build
	// attestations: "off" (default), "warn" or "require". The modes are those of
	// the registry signature policy.
	AttestationPolicyKey = settings.KeyAttestationPolicy
	// AttestationPolicyOverridesKey maps an ecosystem to its own mode; the
	// effective mode is the stricter of it and AttestationPolicyKey.
	AttestationPolicyOverridesKey = settings.KeyAttestationPolicyOverrides
	// AttestationScopeKey lists the packages, by name pattern, that must have a
	// verified attestation. A package outside it may have none. An attestation
	// that fails to verify, or names a publisher that is not allowed, is a
	// failure for any package. Organization and tenant lists are added together.
	AttestationScopeKey = settings.KeyAttestationScope
	// AttestationPublishersKey lists the publishers, by pattern, whose
	// attestations are accepted. Empty accepts any publisher that verifies. The
	// organization's list and the tenant's both apply: a publisher must match
	// each list that is set.
	AttestationPublishersKey = settings.KeyAttestationPublishers
)

// Bounds on a pattern list, so a settings write cannot grow without limit.
const (
	maxAttestationPatterns   = 200
	maxAttestationPatternLen = 256
)

// AttestationPolicy resolves the mode for ecosystem from effective settings.
// A malformed value counts as absent.
func AttestationPolicy(settings map[string]any, ecosystem string) string {
	rank, _ := signatureRank(settings[AttestationPolicyKey])
	if overrides, ok := settings[AttestationPolicyOverridesKey].(map[string]any); ok {
		if o, ok := signatureRank(overrides[ecosystem]); ok {
			rank = max(rank, o)
		}
	}
	return signatureModes[rank]
}

// AttestationScope returns the package name patterns that must be attested.
func AttestationScope(settings map[string]any) []string {
	return patternList(settings[AttestationScopeKey])
}

// AttestationPublishers returns the publisher constraints: a publisher must
// match at least one pattern of every list returned. None means any publisher.
func AttestationPublishers(settings map[string]any) [][]string {
	raw, ok := settings[AttestationPublishersKey].([]any)
	if !ok || len(raw) == 0 {
		if list, ok := settings[AttestationPublishersKey].([]string); ok && len(list) > 0 {
			return [][]string{list}
		}
		return nil
	}
	// Nested lists are the merged form of an organization and a tenant list.
	if _, nested := raw[0].([]any); nested {
		var out [][]string
		for _, l := range raw {
			if p := patternList(l); len(p) > 0 {
				out = append(out, p)
			}
		}
		return out
	}
	if p := patternList(raw); len(p) > 0 {
		return [][]string{p}
	}
	return nil
}

// patternList reads v as a list of non-empty strings; anything else is empty.
func patternList(v any) []string {
	var out []string
	switch list := v.(type) {
	case []string:
		for _, s := range list {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case []any:
		for _, e := range list {
			if s, ok := e.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// MatchPattern reports whether s matches pattern, where "*" stands for any run
// of characters (including "/") and everything else matches itself exactly.
func MatchPattern(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}

// MatchesAny reports whether s matches any of patterns.
func MatchesAny(patterns []string, s string) bool {
	for _, p := range patterns {
		if MatchPattern(p, s) {
			return true
		}
	}
	return false
}

// mergeAttestationSetting folds one organization attestation key into
// effective (which already holds the tenant's value): the stricter mode wins,
// scopes are added together, and publisher lists both stay in force.
func mergeAttestationSetting(effective map[string]any, key string, orgVal any) bool {
	switch key {
	case AttestationPolicyKey:
		o, oOK := signatureRank(orgVal)
		t, tOK := signatureRank(effective[key])
		switch {
		case oOK && tOK:
			effective[key] = signatureModes[max(o, t)]
		case oOK:
			effective[key] = signatureModes[o]
		}
	case AttestationPolicyOverridesKey:
		effective[key] = mergeSignatureOverrides(orgVal, effective[key])
	case AttestationScopeKey:
		merged := patternList(orgVal)
		for _, p := range patternList(effective[key]) {
			if !slices.Contains(merged, p) {
				merged = append(merged, p)
			}
		}
		out := make([]any, len(merged))
		for i, p := range merged {
			out[i] = p
		}
		effective[key] = out
	case AttestationPublishersKey:
		var lists []any
		for _, src := range []any{orgVal, effective[key]} {
			for _, l := range nestedLists(src) {
				lists = append(lists, l)
			}
		}
		effective[key] = lists
	default:
		return false
	}
	return true
}

// nestedLists returns v as a list of pattern lists, whether it is one flat
// list or already the merged nested form.
func nestedLists(v any) [][]any {
	var out [][]any
	add := func(p []string) {
		if len(p) == 0 {
			return
		}
		l := make([]any, len(p))
		for i, s := range p {
			l[i] = s
		}
		out = append(out, l)
	}
	if raw, ok := v.([]any); ok && len(raw) > 0 {
		if _, nested := raw[0].([]any); nested {
			for _, l := range raw {
				add(patternList(l))
			}
			return out
		}
	}
	add(patternList(v))
	return out
}

// ValidateAttestationSettings checks the shape of the attestation keys present
// in settings.
func ValidateAttestationSettings(settings map[string]any) []SignatureIssue {
	var issues []SignatureIssue
	want := "must be one of " + strings.Join(signatureModes, ", ")
	if v, ok := settings[AttestationPolicyKey]; ok && v != nil {
		if _, ok := signatureRank(v); !ok {
			issues = append(issues, SignatureIssue{AttestationPolicyKey, want})
		}
	}
	if v, ok := settings[AttestationPolicyOverridesKey]; ok && v != nil {
		m, isMap := v.(map[string]any)
		if !isMap {
			issues = append(issues, SignatureIssue{AttestationPolicyOverridesKey, "must map an ecosystem to a mode"})
		}
		for eco, mode := range m {
			if _, ok := signatureRank(mode); !ok || strings.TrimSpace(eco) == "" {
				issues = append(issues, SignatureIssue{AttestationPolicyOverridesKey + "." + eco, want})
			}
		}
	}
	for _, key := range []string{AttestationScopeKey, AttestationPublishersKey} {
		v, ok := settings[key]
		if !ok || v == nil {
			continue
		}
		if msg := validatePatternList(v); msg != "" {
			issues = append(issues, SignatureIssue{key, msg})
		}
	}
	return issues
}

func validatePatternList(v any) string {
	var list []any
	switch l := v.(type) {
	case []any:
		list = l
	case []string:
		list = make([]any, len(l))
		for i, s := range l {
			list[i] = s
		}
	default:
		return "must be a list of patterns"
	}
	if len(list) > maxAttestationPatterns {
		return "must have at most 200 patterns"
	}
	for _, e := range list {
		s, ok := e.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return "every pattern must be a non-empty string"
		}
		if len(s) > maxAttestationPatternLen {
			return "a pattern is longer than 256 characters"
		}
	}
	return ""
}

// ValidateAttestationFloors reports each attestation mode in
// proposedTenantSettings that is looser than the organization's, like
// ValidateSignatureFloors. Lists need no floor: the organization's always apply.
func ValidateAttestationFloors(proposedTenantSettings, orgSettings map[string]any) []SignatureIssue {
	var issues []SignatureIssue
	orgRank, _ := signatureRank(orgSettings[AttestationPolicyKey])
	orgOverrides, _ := orgSettings[AttestationPolicyOverridesKey].(map[string]any)

	if t, ok := signatureRank(proposedTenantSettings[AttestationPolicyKey]); ok && t < orgRank {
		issues = append(issues, SignatureIssue{AttestationPolicyKey, "must be at least " + signatureModes[orgRank] + " — your organization requires it"})
	}
	if overrides, ok := proposedTenantSettings[AttestationPolicyOverridesKey].(map[string]any); ok {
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
				issues = append(issues, SignatureIssue{AttestationPolicyOverridesKey + "." + eco, "must be at least " + signatureModes[floor] + " — your organization requires it"})
			}
		}
	}
	return issues
}
