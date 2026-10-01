package advisory

import (
	"encoding/json"
	"strings"
)

// RawAdvisory is the subset of one npm advisory JSON object's fields
// worth serializing back to a client — same fields
// enterprise/advisoryquarantine/evaluate.go's own rawAdvisory already
// parses for verdict evaluation, and bulk.go/quick.go's own ad hoc
// structs already read for their two response shapes. This is the
// OSS-tier, ecosystem-agnostic twin: raw npm advisory data has no
// kurra-side judgment or per-tenant cost to compute, so it's the first
// time this exact shape is serialized back to a client rather than just
// consulted internally — see the security advisories UI design.
//
// ID is json.Number, not string: npm's own advisory ids are JSON numbers
// on the wire, but every caller of this type wants a plain string (a
// future non-npm ecosystem's advisory ids need not be numeric at all).
type RawAdvisory struct {
	ID       json.Number `json:"id"`
	URL      string      `json:"url"`
	Title    string      `json:"title"`
	Severity string      `json:"severity"`

	// The fields below are npm's own advisories/bulk fields, persisted
	// untouched in the cache row (Resolver writes upstream's objects as
	// they came). They are json.RawMessage so an unexpected type in one
	// of them can never fail the whole array; the accessors below
	// decode each leniently and report "absent" on any mismatch.
	VulnerableVersions json.RawMessage `json:"vulnerable_versions"`
	PatchedVersions    json.RawMessage `json:"patched_versions"`
	CWE                json.RawMessage `json:"cwe"`
	CVSS               json.RawMessage `json:"cvss"`
	Aliases            json.RawMessage `json:"aliases"`
	Published          json.RawMessage `json:"published"`
	Modified           json.RawMessage `json:"modified"`
}

// ParseRawAdvisories decodes one Entry.Advisories array. A malformed or
// empty array (including nil) decodes to a nil slice with no error — a
// cache row's advisories field is upstream-controlled JSON, and a parse
// failure here must never surface as a 500 to a read-only detail-page
// GET; it just means nothing is reported.
func ParseRawAdvisories(raw json.RawMessage) []RawAdvisory {
	if len(raw) == 0 {
		return nil
	}
	var out []RawAdvisory
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// severityOrder is npm's own five-tier advisory severity vocabulary,
// weakest to strongest — the same set bulk.go's BuildQuickResponse
// already seeds its vulnerability-count map with. The ordering the
// Security advisories page's "at least X" floor filter and worst-
// severity column both key off.
var severityOrder = []string{"info", "low", "moderate", "high", "critical"}

// SeverityRank returns s's position in severityOrder (case-insensitive),
// or -1 for an unrecognized/empty severity string — ranked below every
// real severity, the same fail-safe direction
// enterprise/advisoryquarantine/evaluate.go's npmAdvisorySeverity already
// takes for unrecognized input.
func SeverityRank(s string) int {
	for i, v := range severityOrder {
		if strings.EqualFold(v, s) {
			return i
		}
	}
	return -1
}

// SeveritiesAtLeast returns every recognized severity string ranked at
// or above floor (inclusive), weakest to strongest. Used to expand a
// "minimum severity" filter into a concrete set before it reaches SQL —
// severity itself lives inside each cached row's raw advisories JSON,
// not a queryable column (see postgres.Store.ListForTenant). An
// unrecognized floor (including "") ranks below every real severity, so
// every recognized severity qualifies.
func SeveritiesAtLeast(floor string) []string {
	min := SeverityRank(floor)
	out := make([]string, 0, len(severityOrder))
	for _, s := range severityOrder {
		if SeverityRank(s) >= min {
			out = append(out, s)
		}
	}
	return out
}

// WorstSeverity returns the highest-ranked severity string among
// advisories, or "" for an empty list — the Security advisories page's
// worst-severity column and the Vulnerabilities card's summary both use
// this rather than assuming advisories is already sorted.
func WorstSeverity(advisories []RawAdvisory) string {
	worst, worstRank := "", -1
	for _, a := range advisories {
		if r := SeverityRank(a.Severity); r > worstRank {
			worst, worstRank = a.Severity, r
		}
	}
	return worst
}
