package advisory

import (
	"encoding/json"
	"reflect"
	"testing"
)

// npmBulkAdvisory is shaped like one object of registry.npmjs.org's
// advisories/bulk response (GHSA-wc9g-mqfw-jrwm, mixin-deep style).
const npmBulkAdvisory = `{
  "id": 1096482,
  "url": "https://github.com/advisories/GHSA-wc9g-mqfw-jrwm",
  "title": "Cross-site Scripting in Express",
  "severity": "moderate",
  "vulnerable_versions": ">=1.0.0 <1.11.1",
  "cwe": ["CWE-79", "CWE-79", "CWE-80"],
  "cvss": {"score": 6.1, "vectorString": "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N"}
}`

func TestRawAdvisory_NPMBulkShape(t *testing.T) {
	got := ParseRawAdvisories(json.RawMessage("[" + npmBulkAdvisory + "]"))
	if len(got) != 1 {
		t.Fatalf("parsed %d advisories", len(got))
	}
	a := got[0]
	if a.VulnerableRange() != ">=1.0.0 <1.11.1" || a.PatchedRange() != "" {
		t.Errorf("ranges = %q / %q", a.VulnerableRange(), a.PatchedRange())
	}
	if !reflect.DeepEqual(a.CWEs(), []string{"CWE-79", "CWE-80"}) {
		t.Errorf("cwes = %v", a.CWEs())
	}
	if !reflect.DeepEqual(a.AliasIDs(), []string{"GHSA-wc9g-mqfw-jrwm"}) {
		t.Errorf("aliases = %v", a.AliasIDs())
	}
	c := a.CVSSInfo()
	if c == nil || c.Version != "3.1" || c.Score == nil || *c.Score != 6.1 ||
		c.Vector != "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N" {
		t.Errorf("cvss = %+v", c)
	}
	if a.PublishedAt() != "" || a.ModifiedAt() != "" {
		t.Errorf("dates should be absent: %q %q", a.PublishedAt(), a.ModifiedAt())
	}
}

func TestRawAdvisory_OldCachedRowsStillParse(t *testing.T) {
	// A row cached with only the original four fields.
	got := ParseRawAdvisories(json.RawMessage(`[{"id":7,"url":"https://example.test/a","title":"t","severity":"high"}]`))
	if len(got) != 1 {
		t.Fatalf("parsed %d", len(got))
	}
	a := got[0]
	if a.VulnerableRange() != "" || a.CWEs() != nil || a.AliasIDs() != nil || a.CVSSInfo() != nil {
		t.Errorf("expected every extra field absent: %+v", a)
	}
}

func TestRawAdvisory_LenientOnOddTypes(t *testing.T) {
	// A wrong type in an extra field must not fail the array.
	got := ParseRawAdvisories(json.RawMessage(`[{"id":1,"severity":"low","vulnerable_versions":5,"cwe":"CWE-20","cvss":"bad","aliases":["CVE-2024-1","CVE-2024-1"],"published":"2024-03-05T10:00:00+02:00","modified":"nonsense"}]`))
	if len(got) != 1 {
		t.Fatalf("parsed %d", len(got))
	}
	a := got[0]
	if a.VulnerableRange() != "" || a.CVSSInfo() != nil {
		t.Errorf("odd types should read as absent: %q %v", a.VulnerableRange(), a.CVSSInfo())
	}
	if !reflect.DeepEqual(a.CWEs(), []string{"CWE-20"}) {
		t.Errorf("single-string cwe = %v", a.CWEs())
	}
	if !reflect.DeepEqual(a.AliasIDs(), []string{"CVE-2024-1"}) {
		t.Errorf("aliases = %v", a.AliasIDs())
	}
	if a.PublishedAt() != "2024-03-05T08:00:00Z" || a.ModifiedAt() != "" {
		t.Errorf("dates = %q %q", a.PublishedAt(), a.ModifiedAt())
	}
}

func TestRawAdvisory_CVSSVersions(t *testing.T) {
	for vec, want := range map[string]string{
		"CVSS:3.0/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H":                    "3.0",
		"CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N": "4.0",
		"AV:N/AC:L/Au:N/C:P/I:P/A:P":                                      "2.0",
		"garbage":                                                         "",
	} {
		raw, _ := json.Marshal(map[string]any{"id": 1, "cvss": map[string]any{"vectorString": vec, "score": 5.0}})
		got := ParseRawAdvisories(json.RawMessage("[" + string(raw) + "]"))[0].CVSSInfo()
		if got == nil || got.Version != want {
			t.Errorf("%q: %+v, want version %q", vec, got, want)
		}
	}
	// A zero score with no vector is "no CVSS", as npm sends for unscored advisories.
	raw := json.RawMessage(`[{"id":1,"cvss":{"score":0,"vectorString":null}}]`)
	if c := ParseRawAdvisories(raw)[0].CVSSInfo(); c != nil {
		t.Errorf("unscored cvss = %+v", c)
	}
}
