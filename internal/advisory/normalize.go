package advisory

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// CVSS is one advisory's CVSS vector. Vector is the source of truth;
// Score is only set when the source gave one.
type CVSS struct {
	// Version is "2.0", "3.0", "3.1" or "4.0", read from the vector's
	// "CVSS:x.y/" prefix; a vector without a prefix is CVSS 2.0.
	Version string
	Vector  string
	Score   *float64
}

func decodeString(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

// decodeStrings reads a JSON string or an array of strings (npm sends
// "cwe" as an array, other sources as one string); anything else is nil.
func decodeStrings(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var many []string
	if json.Unmarshal(raw, &many) != nil {
		one := decodeString(raw)
		if one == "" {
			return nil
		}
		many = []string{one}
	}
	var out []string
	seen := map[string]bool{}
	for _, v := range many {
		if v = strings.TrimSpace(v); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// VulnerableRange is the advisory's affected-version range as the
// source wrote it (npm semver range, e.g. ">=1.0.0 <1.11.1"); "" when
// absent.
func (a RawAdvisory) VulnerableRange() string { return decodeString(a.VulnerableVersions) }

// PatchedRange is the fixed-version range when the source gives one
// (npm's advisories/bulk does not; its older audit format does).
func (a RawAdvisory) PatchedRange() string { return decodeString(a.PatchedVersions) }

// CWEs returns the advisory's CWE ids ("CWE-79"), deduplicated.
func (a RawAdvisory) CWEs() []string { return decodeStrings(a.CWE) }

var ghsaInURL = regexp.MustCompile(`(?i)/advisories/(GHSA(?:-[0-9a-z]{4}){3})(?:[/?#]|$)`)

// AliasIDs returns the other ids the advisory is known by: the source's
// own "aliases" (CVE ids and so on), the records an OSV record derives from
// ("upstream", where a Homebrew record's CVE ids are), and the GHSA id read
// from a github.com/advisories URL (npm's numeric id is not a public id). The
// primary id is never repeated.
func (a RawAdvisory) AliasIDs() []string {
	var out []string
	seen := map[string]bool{a.ID.String(): true}
	add := func(v string) {
		if v = strings.TrimSpace(v); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if m := ghsaInURL.FindStringSubmatch(a.URL); m != nil {
		add(strings.ToUpper(m[1][:4]) + strings.ToLower(m[1][4:]))
	}
	for _, v := range decodeStrings(a.Aliases) {
		add(v)
	}
	for _, v := range decodeStrings(a.Upstream) {
		add(v)
	}
	return out
}

// CVSSInfo reads npm's {"score": 6.1, "vectorString": "CVSS:3.1/..."}.
// It returns nil when there is no vector and no score. A score without a
// vector keeps Version empty.
func (a RawAdvisory) CVSSInfo() *CVSS {
	if len(a.CVSS) == 0 {
		return nil
	}
	var in struct {
		Score        *float64 `json:"score"`
		VectorString string   `json:"vectorString"`
	}
	if json.Unmarshal(a.CVSS, &in) != nil {
		return nil
	}
	vec := strings.TrimSpace(in.VectorString)
	score := in.Score
	if vec == "" && (score == nil || *score == 0) {
		return nil
	}
	if score != nil && *score == 0 && vec == "" {
		score = nil
	}
	return &CVSS{Version: cvssVersion(vec), Vector: vec, Score: score}
}

func cvssVersion(vector string) string {
	if vector == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(vector, "CVSS:"); ok {
		if v, _, found := strings.Cut(rest, "/"); found {
			return v
		}
		return ""
	}
	if strings.Contains(vector, "AV:") && strings.Contains(vector, "Au:") {
		return "2.0"
	}
	return ""
}

func decodeTime(raw json.RawMessage) string {
	s := decodeString(raw)
	if s == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// PublishedAt and ModifiedAt are RFC 3339 UTC strings, "" when the
// source did not give a parseable date.
func (a RawAdvisory) PublishedAt() string { return decodeTime(a.Published) }
func (a RawAdvisory) ModifiedAt() string  { return decodeTime(a.Modified) }
