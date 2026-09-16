package osv

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParseVulnerability_GHSAShaped(t *testing.T) {
	raw := json.RawMessage(`{
		"id": "GHSA-xxxx-xxxx-xxxx",
		"schema_version": "1.6.0",
		"summary": "Prototype pollution in example-pkg",
		"aliases": ["CVE-2024-0001"],
		"modified": "2024-01-15T10:00:00Z",
		"published": "2024-01-10T00:00:00Z",
		"affected": [{
			"package": {"ecosystem": "npm", "name": "example-pkg", "purl": "pkg:npm/example-pkg"},
			"ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}, {"fixed": "1.2.3"}]}],
			"versions": ["1.0.0", "1.1.0"]
		}],
		"severity": [{"type": "CVSS_V3", "score": "AV:N/AC:L"}],
		"references": [{"type": "ADVISORY", "url": "https://example.com"}]
	}`)

	v, err := ParseVulnerability(raw)
	if err != nil {
		t.Fatalf("ParseVulnerability: %v", err)
	}

	if v.ID != "GHSA-xxxx-xxxx-xxxx" {
		t.Errorf("ID = %q", v.ID)
	}
	if !v.Modified.Equal(time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("Modified = %v", v.Modified)
	}
	if !v.Withdrawn.IsZero() {
		t.Errorf("Withdrawn should be zero for a live record, got %v", v.Withdrawn)
	}
	if len(v.Affected) != 1 || v.Affected[0].Package.Ecosystem != "npm" || v.Affected[0].Package.Name != "example-pkg" {
		t.Fatalf("Affected = %+v", v.Affected)
	}
	if len(v.Affected[0].Ranges) != 1 || v.Affected[0].Ranges[0].Events[1].Fixed != "1.2.3" {
		t.Errorf("Ranges = %+v", v.Affected[0].Ranges)
	}
	if len(v.Affected[0].Versions) != 2 {
		t.Errorf("Versions = %v", v.Affected[0].Versions)
	}
	if string(v.Raw) != string(raw) {
		t.Errorf("Raw not retained verbatim")
	}
}

func TestParseVulnerability_Withdrawn(t *testing.T) {
	raw := json.RawMessage(`{
		"id": "GHSA-yyyy-yyyy-yyyy",
		"modified": "2024-02-01T00:00:00Z",
		"withdrawn": "2024-03-01T00:00:00Z"
	}`)

	v, err := ParseVulnerability(raw)
	if err != nil {
		t.Fatalf("ParseVulnerability: %v", err)
	}
	if v.Withdrawn.IsZero() {
		t.Fatalf("Withdrawn should be set")
	}
	if !v.Withdrawn.Equal(time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("Withdrawn = %v", v.Withdrawn)
	}
}

// TestParseVulnerability_ForwardCompatible confirms an OSV record
// carrying a field this struct doesn't model yet (a future schema bump)
// still parses successfully — the whole point of keeping Raw alongside
// the typed fields. See ParseVulnerability's doc.
func TestParseVulnerability_ForwardCompatible(t *testing.T) {
	raw := json.RawMessage(`{
		"id": "GHSA-zzzz-zzzz-zzzz",
		"modified": "2024-01-01T00:00:00Z",
		"a_field_from_a_future_schema_version": {"nested": ["stuff"]}
	}`)

	v, err := ParseVulnerability(raw)
	if err != nil {
		t.Fatalf("ParseVulnerability should ignore unknown fields, got: %v", err)
	}
	if v.ID != "GHSA-zzzz-zzzz-zzzz" {
		t.Errorf("ID = %q", v.ID)
	}
	if string(v.Raw) != string(raw) {
		t.Errorf("Raw must retain the unknown field verbatim for future use")
	}
}

func TestParseVulnerability_InvalidJSON(t *testing.T) {
	if _, err := ParseVulnerability(json.RawMessage(`not json`)); err == nil {
		t.Fatal("expected an error for invalid JSON")
	}
}
