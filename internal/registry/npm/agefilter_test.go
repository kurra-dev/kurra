package npm

import (
	"encoding/json"
	"testing"
	"time"
)

func npmAgeDoc(t *testing.T, latest string, tags map[string]string, times map[string]string, versions ...string) []byte {
	t.Helper()
	vs := map[string]any{}
	for _, v := range versions {
		vs[v] = map[string]any{"name": "p", "version": v, "dist": map[string]any{"tarball": "x"}}
	}
	if tags == nil {
		tags = map[string]string{}
	}
	if latest != "" {
		tags["latest"] = latest
	}
	b, err := json.Marshal(map[string]any{"name": "p", "readme": "keep", "dist-tags": tags, "versions": vs, "time": times})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type npmAgeOut struct {
	Readme   string                     `json:"readme"`
	DistTags map[string]string          `json:"dist-tags"`
	Versions map[string]json.RawMessage `json:"versions"`
	Time     map[string]string          `json:"time"`
}

func npmAgeRun(t *testing.T, body []byte, hidden map[string]bool) (npmAgeOut, bool) {
	t.Helper()
	out, changed, err := FilterPackument(body, nil, func(v string, _ time.Time) bool { return hidden[v] })
	if err != nil {
		t.Fatal(err)
	}
	var got npmAgeOut
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	return got, changed
}

func TestFilterPackument_HiddenLatestMovesToHighestStable(t *testing.T) {
	times := map[string]string{"created": "c", "modified": "m", "1.0.0": "2020-01-01T00:00:00.000Z", "1.10.0": "2020-02-01T00:00:00.000Z", "1.9.0": "2020-01-15T00:00:00.000Z", "2.0.0": "2026-01-01T00:00:00.000Z", "3.0.0-beta.1": "2020-03-01T00:00:00.000Z"}
	body := npmAgeDoc(t, "2.0.0", map[string]string{"next": "3.0.0-beta.1", "fresh": "2.0.0"}, times, "1.0.0", "1.9.0", "1.10.0", "2.0.0", "3.0.0-beta.1")
	got, changed := npmAgeRun(t, body, map[string]bool{"2.0.0": true})
	if !changed {
		t.Fatal("expected change")
	}
	if got.DistTags["latest"] != "1.10.0" {
		t.Fatalf("latest = %q", got.DistTags["latest"])
	}
	if _, ok := got.DistTags["fresh"]; ok {
		t.Fatal("tag at hidden version must go")
	}
	if got.DistTags["next"] != "3.0.0-beta.1" {
		t.Fatal("unrelated tag must stay")
	}
	if _, ok := got.Versions["2.0.0"]; ok || len(got.Versions) != 4 {
		t.Fatalf("versions = %v", got.Versions)
	}
	if _, ok := got.Time["2.0.0"]; ok || got.Time["created"] != "c" || got.Time["modified"] != "m" {
		t.Fatalf("time = %v", got.Time)
	}
	if got.Readme != "keep" {
		t.Fatal("unknown fields must survive")
	}
}

func TestFilterPackument_PrereleaseNeverBecomesLatest(t *testing.T) {
	body := npmAgeDoc(t, "2.0.0", nil, nil, "2.0.0", "2.1.0-rc.1")
	got, _ := npmAgeRun(t, body, map[string]bool{"2.0.0": true})
	if _, ok := got.DistTags["latest"]; ok {
		t.Fatalf("latest should be dropped, got %v", got.DistTags)
	}
}

func TestFilterPackument_AllHidden(t *testing.T) {
	body := npmAgeDoc(t, "1.0.0", map[string]string{"beta": "1.0.0"}, map[string]string{"1.0.0": "2020-01-01T00:00:00Z"}, "1.0.0", "1.1.0")
	got, changed := npmAgeRun(t, body, map[string]bool{"1.0.0": true, "1.1.0": true})
	if !changed || len(got.Versions) != 0 || len(got.DistTags) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestFilterPackument_NoneHiddenIsUnchanged(t *testing.T) {
	body := npmAgeDoc(t, "1.0.0", nil, nil, "1.0.0")
	out, changed, err := FilterPackument(body, nil, func(string, time.Time) bool { return false })
	if err != nil || changed || string(out) != string(body) {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFilterPackument_MissingTimeIsZeroAndResolvable(t *testing.T) {
	body := npmAgeDoc(t, "1.0.0", nil, map[string]string{"1.0.0": "2020-01-01T00:00:00Z"}, "1.0.0", "1.1.0")
	seen := map[string]time.Time{}
	_, _, err := FilterPackument(body, nil, func(v string, at time.Time) bool { seen[v] = at; return false })
	if err != nil {
		t.Fatal(err)
	}
	if !seen["1.1.0"].IsZero() || seen["1.0.0"].IsZero() {
		t.Fatalf("seen = %v", seen)
	}

	resolved := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	var asked []string
	seen = map[string]time.Time{}
	_, _, err = FilterPackument(body, func(vs []string) map[string]time.Time {
		asked = vs
		return map[string]time.Time{"1.1.0": resolved}
	}, func(v string, at time.Time) bool { seen[v] = at; return false })
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != "1.1.0" || !seen["1.1.0"].Equal(resolved) {
		t.Fatalf("asked=%v seen=%v", asked, seen)
	}
}

func TestFilterPackument_NoVersionsKeyAndBadJSON(t *testing.T) {
	body := []byte(`{"name":"p","version":"1.0.0"}`)
	out, changed, err := FilterPackument(body, nil, func(string, time.Time) bool { return true })
	if err != nil || changed || string(out) != string(body) {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if _, _, err := FilterPackument([]byte("nope"), nil, nil); err == nil {
		t.Fatal("expected parse error")
	}
}
