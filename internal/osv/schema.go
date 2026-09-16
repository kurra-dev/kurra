// Package osv is the ecosystem-agnostic OSV (https://osv.dev) data model
// and persistence boundary — the generic replacement for
// internal/advisory's npm-specific, upstream-API-shaped Store. It's
// OSS-core even though the proactive sync engine that populates it
// (enterprise/osvingest) is enterprise-gated: both the OSS ad-hoc path
// (a generalized internal/advisory.Resolver, future work) and the
// enterprise proactive path read/write the same Store, so the shared
// vocabulary can't live behind a build tag. See
// the OSV ingestion design for the full design.
package osv

import (
	"encoding/json"
	"time"
)

// Vulnerability is one OSV record (github.com/ossf/osv-schema), as
// ingested from either a bootstrap archive entry or a delta-sync
// per-ID fetch — both sources produce byte-identical JSON, so one
// parser (ParseVulnerability) serves both.
type Vulnerability struct {
	ID            string    `json:"id"`
	SchemaVersion string    `json:"schema_version"`
	Summary       string    `json:"summary"`
	Details       string    `json:"details"`
	Aliases       []string  `json:"aliases"`
	Related       []string  `json:"related"`
	Published     time.Time `json:"published"`
	Modified      time.Time `json:"modified"`

	// Withdrawn is the zero time for a live (non-retracted) record — a
	// non-zero value means this ID has been formally withdrawn by OSV
	// and must never be used to justify a new block/quarantine decision.
	Withdrawn time.Time `json:"withdrawn"`

	Affected         []Affected      `json:"affected"`
	Severity         []Severity      `json:"severity"`
	References       []Reference     `json:"references"`
	Credits          []Credit        `json:"credits"`
	DatabaseSpecific json.RawMessage `json:"database_specific"`

	// Raw is the untouched, exact bytes this record was parsed from.
	// Every field above is a convenience projection of Raw for
	// querying/indexing; Raw is the forward-compatible source of truth —
	// an OSV schema field this struct doesn't model yet is never lost,
	// just not queryable until a later change adds it. See
	// ParseVulnerability.
	Raw json.RawMessage `json:"-"`
}

// Affected is one OSV `affected[]` entry: a package (in one ecosystem)
// and the version ranges/enumerated versions of it this Vulnerability
// applies to.
type Affected struct {
	Package           Package         `json:"package"`
	Ranges            []Range         `json:"ranges"`
	Versions          []string        `json:"versions"`
	EcosystemSpecific json.RawMessage `json:"ecosystem_specific"`
	DatabaseSpecific  json.RawMessage `json:"database_specific"`
}

// Package identifies the affected package within Affected.
type Package struct {
	// Ecosystem is OSV's own string, exactly as OSV wrote it — e.g.
	// "npm", "PyPI", "Go", "Alpine:v3.17". Never normalized here;
	// normalization happens at read/query time (NormalizeEcosystem) so a
	// future OSV ecosystem this repo doesn't understand yet still
	// round-trips losslessly through storage.
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Purl      string `json:"purl"`
}

// Range is one OSV `ranges[]` entry — a typed (SEMVER/ECOSYSTEM/GIT)
// ordered list of introduced/fixed/last_affected/limit events. Range
// *evaluation* ("is version X inside this range") is ecosystem-specific
// (semver vs. PEP 440 vs. ...) and deliberately not done in this
// package — see the OSV ingestion design §8 on reusing
// internal/advisory/npm_version.go's comparator, one per ecosystem, as a
// separate concern from ingestion/storage. Affected.Versions (an exact
// enumerated list, when OSV provides one) answers many lookups without
// ever needing range evaluation at all.
type Range struct {
	Type   string  `json:"type"`
	Repo   string  `json:"repo"`
	Events []Event `json:"events"`
}

// Event is one point in a Range — exactly one of its fields is set,
// matching OSV's own union-shaped event objects.
type Event struct {
	Introduced   string `json:"introduced,omitempty"`
	Fixed        string `json:"fixed,omitempty"`
	LastAffected string `json:"last_affected,omitempty"`
	Limit        string `json:"limit,omitempty"`
}

// Severity is one OSV `severity[]` entry.
type Severity struct {
	Type  string `json:"type"`  // e.g. "CVSS_V3", "CVSS_V4"
	Score string `json:"score"` // vector string or ecosystem-specific label
}

// Reference is one OSV `references[]` entry.
type Reference struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

// Credit is one OSV `credits[]` entry.
type Credit struct {
	Name    string   `json:"name"`
	Contact []string `json:"contact"`
	Type    string   `json:"type"`
}

// ParseVulnerability decodes one OSV JSON record. Unknown fields are
// silently ignored by encoding/json's default struct-decode behavior —
// exactly the forward compatibility an OSV schema_version bump needs,
// since a new field never fails parsing, it's just not modeled/queryable
// until a later change picks it up. raw is retained verbatim as
// Vulnerability.Raw.
func ParseVulnerability(raw json.RawMessage) (Vulnerability, error) {
	var v Vulnerability
	if err := json.Unmarshal(raw, &v); err != nil {
		return Vulnerability{}, err
	}
	v.Raw = append(json.RawMessage(nil), raw...)
	return v, nil
}
