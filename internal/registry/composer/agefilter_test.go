package composer

import (
	"encoding/json"
	"testing"
	"time"
)

var composerAgeCutoff = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

// composerAgeHides hides versions released after the cutoff or with no time.
func composerAgeHides(_ string, t time.Time) bool {
	return t.IsZero() || t.After(composerAgeCutoff)
}

func composerAgeVersions(t *testing.T, out []byte, pkg string) []map[string]any {
	t.Helper()
	var doc struct {
		Minified string                      `json:"minified"`
		Packages map[string][]map[string]any `json:"packages"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Minified != "" {
		t.Fatal("output must not carry the minified marker")
	}
	return doc.Packages[pkg]
}

func composerAgeNames(vs []map[string]any) []string {
	var out []string
	for _, v := range vs {
		out = append(out, v["version"].(string))
	}
	return out
}

func TestFilterP2(t *testing.T) {
	plain := `{"packages":{"a/b":[
		{"name":"a/b","version":"1.0.0","time":"2026-09-01T00:00:00+00:00"},
		{"name":"a/b","version":"1.1.0","time":"2026-09-02T00:00:00+00:00","published-time":"2026-10-05T00:00:00+00:00"},
		{"name":"a/b","version":"1.2.0","time":"2026-10-06T00:00:00+00:00"},
		{"name":"a/b","version":"0.9.0"}]},"extra":1}`
	minified := `{"minified":"composer/2.0","packages":{"a/b":[
		{"name":"a/b","version":"2.0.0","time":"2026-10-06T00:00:00+00:00","require":{"php":">=8"},"abandoned":true},
		{"version":"1.1.0","time":"2026-09-01T00:00:00+00:00","abandoned":"__unset"},
		{"version":"1.0.0","time":"2026-08-01T00:00:00+00:00","require":"__unset"}]}}`

	tests := []struct {
		name        string
		body        string
		want        []string
		changed     bool
		checkFields func(t *testing.T, vs []map[string]any)
	}{
		{name: "plain: max rule and zero time", body: plain, want: []string{"1.0.0"}, changed: true},
		{name: "minified: deltas expanded", body: minified, want: []string{"1.1.0", "1.0.0"}, changed: true,
			checkFields: func(t *testing.T, vs []map[string]any) {
				if vs[0]["name"] != "a/b" {
					t.Fatalf("name not carried into the first kept entry: %v", vs[0])
				}
				if _, ok := vs[0]["abandoned"]; ok {
					t.Fatal("__unset field must stay unset")
				}
				if _, ok := vs[0]["require"]; !ok {
					t.Fatal("inherited field lost")
				}
				if _, ok := vs[1]["require"]; ok {
					t.Fatal("__unset require must be gone")
				}
			}},
		{name: "all hidden", body: `{"packages":{"a/b":[{"version":"1","time":"2026-10-06T00:00:00+00:00"}]}}`, want: nil, changed: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, changed, err := FilterP2([]byte(tc.body), composerAgeHides)
			if err != nil {
				t.Fatal(err)
			}
			if changed != tc.changed {
				t.Fatalf("changed = %v", changed)
			}
			vs := composerAgeVersions(t, out, "a/b")
			got := composerAgeNames(vs)
			if len(got) != len(tc.want) {
				t.Fatalf("versions = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("versions = %v, want %v", got, tc.want)
				}
			}
			if tc.checkFields != nil {
				tc.checkFields(t, vs)
			}
		})
	}
}

func TestFilterP2_KeepsOtherFields(t *testing.T) {
	body := `{"packages":{"a/b":[{"version":"1","time":"2026-10-06T00:00:00+00:00"}],"c/d":[{"version":"1","time":"2026-01-01T00:00:00+00:00"}]},"extra":{"k":1}}`
	out, changed, err := FilterP2([]byte(body), composerAgeHides)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if string(doc["extra"]) != `{"k":1}` {
		t.Fatalf("extra = %s", doc["extra"])
	}
	if got := composerAgeNames(composerAgeVersions(t, out, "c/d")); len(got) != 1 {
		t.Fatalf("other package changed: %v", got)
	}
}

func TestFilterP2_NothingHiddenIsIdentical(t *testing.T) {
	body := []byte(`{"minified":"composer/2.0","packages":{"a/b":[{"version":"2","time":"2026-01-01T00:00:00+00:00"},{"version":"1"}]}}`)
	out, changed, err := FilterP2(body, func(string, time.Time) bool { return false })
	if err != nil || changed || string(out) != string(body) {
		t.Fatalf("changed=%v err=%v out=%s", changed, err, out)
	}
}

func TestFilterP2_Errors(t *testing.T) {
	for _, body := range []string{`nope`, `{"packages":{"a/b":5}}`, `{}`} {
		if _, _, err := FilterP2([]byte(body), composerAgeHides); err == nil {
			t.Fatalf("%s: expected an error", body)
		}
	}
}
