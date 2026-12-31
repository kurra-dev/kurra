// Package settings is the one place the keys of a tenant's and an
// organization's settings are named, typed and described.
//
// Settings are a JSON object, so nothing in the type system stops a key being
// misspelled or given the wrong kind of value. Every reader treats such a value
// as absent, so the mistake does not fail: the setting is stored and does
// nothing. Check catches it where the settings are written, and the accessors
// read values the same forgiving way every reader already does.
//
// Keys are defined here, and a package that reads one refers to this constant
// rather than repeating the string. A key that a deployment stores for its own
// purposes, and that is nowhere near a known one, is accepted and reported
// instead of refused.
package settings

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Keys of a tenant's and an organization's settings.
const (
	KeyAdvisoryBlockEnabled   = "advisory_block_enabled"
	KeyAdvisoryBlockSeverity  = "advisory_block_severity"
	KeyAdvisoryBlockFirstPull = "advisory_block_first_pull"
	KeyAdvisoryFailClosed     = "advisory_fail_closed"
	KeyGovernanceFailClosed   = "governance_fail_closed"

	KeyAdvisoryImageMode                 = "advisory_image_mode"
	KeyAdvisoryImageBlockUnknownSeverity = "advisory_image_block_unknown_severity"

	KeyDisabledEcosystems = "disabled_ecosystems"
	KeyFetchMode          = "fetch_mode"
	KeyFetchModeOverrides = "fetch_mode_overrides"
	KeyDeliveryMode       = "delivery_mode"

	KeyRateLimitRPS         = "rate_limit_rps"
	KeyRateLimitBurst       = "rate_limit_burst"
	KeyRateLimitConcurrency = "rate_limit_concurrency"

	KeyTokenMaxLifetimeDays = "token_max_lifetime_days"

	KeyMinAgeDays              = "min_age_days"
	KeyMinAgeOverrides         = "min_age_overrides"
	KeyMinAgeUnknownAction     = "min_age_unknown_action"
	KeyMinAgeSecurityFixBypass = "min_age_security_fix_bypass"
	KeyMinAgeFirstSeen         = "min_age_first_seen"

	KeyReputationAction = "reputation_action"

	KeySignaturePolicy            = "signature_policy"
	KeySignaturePolicyOverrides   = "signature_policy_overrides"
	KeyAttestationPolicy          = "attestation_policy"
	KeyAttestationPolicyOverrides = "attestation_policy_overrides"
	KeyAttestationScope           = "attestation_scope"
	KeyAttestationPublishers      = "attestation_publishers"

	KeySessionIdleTimeoutMinutes = "session_idle_timeout_minutes"
	KeySessionMaxLifetimeMinutes = "session_max_lifetime_minutes"

	KeyWorkloadIdentityTTLSeconds = "workload_identity_token_ttl_seconds"
	KeyProvenanceTrustRoot        = "provenance_trust_root"

	KeyFloorExceptions = "floor_exceptions"
)

// Kind is the JSON type a setting's value must have.
type Kind int

const (
	KindBool Kind = iota
	KindNumber
	KindEnum
	KindStringList
	KindObject
)

func (k Kind) String() string {
	switch k {
	case KindBool:
		return "a boolean"
	case KindNumber:
		return "a number"
	case KindEnum:
		return "a string"
	case KindStringList:
		return "a list of strings"
	case KindObject:
		return "an object"
	}
	return "a value"
}

// Definition describes one known setting.
type Definition struct {
	Key  string
	Kind Kind
	// Enum lists the values offered for a KindEnum setting. A retired value
	// (see retiredValues) is accepted too, but not offered.
	Enum []string
	Doc  string
}

// orgOnly are settings an organization sets for all its tenants and a tenant
// may not set for itself. Their value decides whether an organization-level
// floor is met (the trust root a required attestation/signature policy is
// verified against), so letting a tenant write its own would let the tenant
// defeat the floor. See the 2026-10-18 security audit Finding 2.
var orgOnly = map[string]bool{
	KeyProvenanceTrustRoot: true,
	// Whether a tenant's exceptions may waive the organization's floors.
	KeyFloorExceptions: true,
	// Whether the minimum release age also counts from when a registry first
	// saw a version a publisher states the time of.
	KeyMinAgeFirstSeen: true,
}

// IsOrgOnly reports whether key may be set only at the organization level, not
// by a tenant for itself.
func IsOrgOnly(key string) bool { return orgOnly[key] }

// retiredValues are values a KindEnum setting still accepts, for ever, though
// they are no longer offered: direct fetch mode now means cache_first.
var retiredValues = map[string][]string{
	KeyFetchMode: {"direct"},
}

var definitions = []Definition{
	{KeyAdvisoryBlockEnabled, KindBool, nil, "Block packages with a known advisory at or above the severity threshold."},
	{KeyAdvisoryBlockSeverity, KindEnum, []string{"low", "moderate", "high", "critical"}, "Lowest advisory severity that blocks; an organization's value is a floor for its tenants."},
	{KeyAdvisoryBlockFirstPull, KindBool, nil, "Check advisories on the first pull of a package, before it is cached."},
	{KeyAdvisoryFailClosed, KindBool, nil, "Refuse a first pull when the advisory source cannot be reached."},
	{KeyGovernanceFailClosed, KindBool, nil, "Refuse a request when the blocklist cannot answer, instead of allowing it."},

	{KeyAdvisoryImageMode, KindEnum, []string{"off", "report", "block"}, "What a container image's packages are checked against advisories for, from its SBOM, after it is cached: off, report the findings, or also refuse later pulls of an image with a fixable finding at or above the advisory block severity. The first pull is never refused. Unset means report."},
	{KeyAdvisoryImageBlockUnknownSeverity, KindBool, nil, "Whether an image finding whose advisory gives no severity can refuse a pull in block mode. Unset means it cannot."},

	{KeyDisabledEcosystems, KindStringList, nil, "Ecosystems whose artifacts and package documents are refused."},
	{KeyFetchMode, KindEnum, []string{"cache_first"}, "How a cache miss is served: every miss is fetched once, checked and stored before it is served. The retired direct is still accepted and means the same."},
	{KeyFetchModeOverrides, KindObject, nil, "Fetch mode per ecosystem; every value, direct included, means cache_first."},
	{KeyDeliveryMode, KindEnum, []string{"proxy", "redirect"}, "Default delivery mode of registries that set none."},

	{KeyRateLimitRPS, KindNumber, nil, "Requests per second allowed per tenant."},
	{KeyRateLimitBurst, KindNumber, nil, "Burst size of the per-tenant request limit."},
	{KeyRateLimitConcurrency, KindNumber, nil, "Requests in flight allowed per tenant."},

	{KeyTokenMaxLifetimeDays, KindNumber, nil, "Longest lifetime, in days, of a newly issued user token; an organization's value is a ceiling."},

	{KeyMinAgeDays, KindNumber, nil, "Days a version must have been published before it can be consumed. Unset means 7; 0 turns the check off."},
	{KeyMinAgeOverrides, KindObject, nil, "Minimum age in days per ecosystem."},
	{KeyMinAgeUnknownAction, KindEnum, []string{"block", "allow"}, "What happens to a version with no known publish time."},
	{KeyMinAgeSecurityFixBypass, KindEnum, []string{"off", "auto"}, "Whether a version that fixes a known advisory skips the age check. Unset means auto."},
	{KeyMinAgeFirstSeen, KindEnum, []string{"enforce", "off"}, "Whether a version whose publish time the publisher states is also held for the minimum age after a registry first saw it. Off still records when versions are first seen. Unset means off."},

	{KeyReputationAction, KindEnum, []string{"warn", "block"}, "What a package whose name closely resembles a popular one gets: warn serves it with a warning header, block refuses it. An organization's block is a floor for its tenants. Unset means warn."},

	{KeySignaturePolicy, KindEnum, []string{"off", "warn", "require"}, "Registry signature policy for every ecosystem that publishes signatures."},
	{KeySignaturePolicyOverrides, KindObject, nil, "Registry signature policy per ecosystem."},
	{KeyAttestationPolicy, KindEnum, []string{"off", "warn", "require"}, "Build attestation policy for every ecosystem that publishes attestations."},
	{KeyAttestationPolicyOverrides, KindObject, nil, "Build attestation policy per ecosystem."},
	{KeyAttestationScope, KindStringList, nil, "Package name patterns that must have a verified attestation."},
	{KeyAttestationPublishers, KindStringList, nil, "Publisher patterns whose attestations are accepted."},

	{KeySessionIdleTimeoutMinutes, KindNumber, nil, "Idle timeout of a console session, in minutes."},
	{KeySessionMaxLifetimeMinutes, KindNumber, nil, "Longest lifetime of a console session, in minutes."},

	{KeyWorkloadIdentityTTLSeconds, KindNumber, nil, "Lifetime of a workload identity exchange token, in seconds (60 to 3600)."},
	{KeyProvenanceTrustRoot, KindObject, nil, "Trust root used to verify build provenance."},
	{KeyFloorExceptions, KindEnum, []string{"forbid", "allow"}, "Whether a tenant's governance exceptions may waive the checks this organization requires (minimum release age, registry signatures, build attestations, advisory blocking). Unset means forbid."},
}

var byKey = func() map[string]Definition {
	m := make(map[string]Definition, len(definitions))
	for _, d := range definitions {
		m[d.Key] = d
	}
	return m
}()

// Definitions returns every known setting, in the order they are declared.
func Definitions() []Definition { return slices.Clone(definitions) }

// Known reports whether key is a defined setting.
func Known(key string) bool { _, ok := byKey[key]; return ok }

// Problem is one reason a settings write should be refused.
type Problem struct {
	Key     string
	Message string
}

// Check reports what is wrong with a settings object being written. A known key
// with a value of the wrong type or outside its allowed values, and a key
// within a couple of edits of a known one, are problems. Any other key is
// returned in unknown, sorted, for the caller to accept and log.
func Check(settings map[string]any) (problems []Problem, unknown []string) {
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		value := settings[key]
		def, known := byKey[key]
		if !known {
			if near, ok := nearestKey(key); ok {
				problems = append(problems, Problem{Key: key, Message: fmt.Sprintf("is not a setting; did you mean %q?", near)})
			} else {
				unknown = append(unknown, key)
			}
			continue
		}
		if value == nil {
			continue
		}
		if msg := def.check(value); msg != "" {
			problems = append(problems, Problem{Key: key, Message: msg})
		}
	}
	return problems, unknown
}

func (d Definition) check(v any) string {
	switch d.Kind {
	case KindBool:
		if _, ok := v.(bool); !ok {
			return "must be " + d.Kind.String()
		}
	case KindNumber:
		if _, ok := asNumber(v); !ok {
			return "must be " + d.Kind.String()
		}
	case KindEnum:
		s, ok := v.(string)
		if !ok {
			return "must be " + d.Kind.String()
		}
		if !slices.Contains(d.Enum, s) && !slices.Contains(retiredValues[d.Key], s) {
			if len(d.Enum) == 1 {
				return "must be " + d.Enum[0]
			}
			return "must be one of " + strings.Join(d.Enum, ", ")
		}
	case KindStringList:
		if _, ok := asStringList(v); !ok {
			return "must be " + d.Kind.String()
		}
	case KindObject:
		if _, ok := v.(map[string]any); !ok {
			return "must be " + d.Kind.String()
		}
	}
	return ""
}

// nearestKey returns the known key closest to key when it is a plausible typo
// of it: within two edits, and for a short key within one.
func nearestKey(key string) (string, bool) {
	best, bestDist := "", 1<<30
	for _, d := range definitions {
		if dist := editDistance(key, d.Key); dist < bestDist {
			best, bestDist = d.Key, dist
		}
	}
	limit := 2
	if len(key) < 8 {
		limit = 1
	}
	return best, bestDist <= limit
}

// editDistance is the Levenshtein distance between a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func asNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func asStringList(v any) ([]string, bool) {
	switch l := v.(type) {
	case []string:
		return l, true
	case []any:
		out := make([]string, 0, len(l))
		for _, item := range l {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}

// Bool reads key as a boolean; false when it is absent or not one.
func Bool(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}

// String reads key as a string; "" when it is absent or not one.
func String(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// Number reads key as a number; ok is false when it is absent or not one.
func Number(m map[string]any, key string) (float64, bool) {
	return asNumber(m[key])
}

// StringList reads key as a list of strings; nil when it is absent or not one.
func StringList(m map[string]any, key string) []string {
	l, _ := asStringList(m[key])
	return l
}
