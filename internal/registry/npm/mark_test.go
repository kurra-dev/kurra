package npm

import (
	"encoding/json"
	"testing"
	"time"
)

func npmMarkDoc(t *testing.T, latest string, tags map[string]string, times map[string]string, versions ...string) []byte {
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

type npmMarkOut struct {
	Readme   string                     `json:"readme"`
	DistTags map[string]string          `json:"dist-tags"`
	Versions map[string]json.RawMessage `json:"versions"`
	Time     map[string]string          `json:"time"`
}

// markSet marks the listed versions with a fixed message.
func markSet(versions ...string) func(string, time.Time) string {
	set := map[string]bool{}
	for _, v := range versions {
		set[v] = true
	}
	return func(v string, _ time.Time) string {
		if set[v] {
			return "blocked by kurra policy"
		}
		return ""
	}
}

func npmMarkRun(t *testing.T, body []byte, mark func(string, time.Time) string) (npmMarkOut, bool) {
	t.Helper()
	out, changed, err := MarkPackument(body, nil, nil, mark)
	if err != nil {
		t.Fatal(err)
	}
	var got npmMarkOut
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	return got, changed
}

func deprecatedOf(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m["deprecated"]
}

// A marked version stays listed, deprecated with the message; the tags that
// pointed at it move or go, and nothing else in the packument changes.
func TestMarkPackument_MarksAndRepairsTags(t *testing.T) {
	times := map[string]string{"created": "c", "modified": "m", "1.0.0": "2020-01-01T00:00:00.000Z", "1.10.0": "2020-02-01T00:00:00.000Z", "1.9.0": "2020-01-15T00:00:00.000Z", "2.0.0": "2026-01-01T00:00:00.000Z", "3.0.0-beta.1": "2020-03-01T00:00:00.000Z"}
	body := npmMarkDoc(t, "2.0.0", map[string]string{"next": "3.0.0-beta.1", "fresh": "2.0.0"}, times, "1.0.0", "1.9.0", "1.10.0", "2.0.0", "3.0.0-beta.1")
	got, changed := npmMarkRun(t, body, markSet("2.0.0"))
	if !changed {
		t.Fatal("expected change")
	}
	if got.DistTags["latest"] != "1.10.0" {
		t.Fatalf("latest = %q, want the highest unmarked stable version", got.DistTags["latest"])
	}
	if _, ok := got.DistTags["fresh"]; ok {
		t.Fatal("a tag at a marked version must go")
	}
	if got.DistTags["next"] != "3.0.0-beta.1" {
		t.Fatal("an unrelated tag must stay")
	}
	if len(got.Versions) != 5 {
		t.Fatalf("every version stays listed, got %d", len(got.Versions))
	}
	if got := deprecatedOf(t, got.Versions["2.0.0"]); got != "blocked by kurra policy" {
		t.Fatalf("2.0.0 deprecated = %v", got)
	}
	if got := deprecatedOf(t, got.Versions["1.10.0"]); got != nil {
		t.Fatalf("an unmarked version must not be deprecated, got %v", got)
	}
	if got.Time["2.0.0"] == "" || got.Time["created"] != "c" || got.Time["modified"] != "m" {
		t.Fatalf("time = %v", got.Time)
	}
	if got.Readme != "keep" {
		t.Fatal("unknown fields must survive")
	}
}

func TestMarkPackument_PrereleaseNeverBecomesLatest(t *testing.T) {
	body := npmMarkDoc(t, "2.0.0", nil, nil, "2.0.0", "2.1.0-rc.1")
	got, _ := npmMarkRun(t, body, markSet("2.0.0"))
	if _, ok := got.DistTags["latest"]; ok {
		t.Fatalf("latest should be dropped, got %v", got.DistTags)
	}
}

func TestMarkPackument_AllMarked(t *testing.T) {
	body := npmMarkDoc(t, "1.0.0", map[string]string{"beta": "1.0.0"}, map[string]string{"1.0.0": "2020-01-01T00:00:00Z"}, "1.0.0", "1.1.0")
	got, changed := npmMarkRun(t, body, markSet("1.0.0", "1.1.0"))
	if !changed || len(got.Versions) != 2 || len(got.DistTags) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestMarkPackument_NothingMarkedIsUnchanged(t *testing.T) {
	body := npmMarkDoc(t, "1.0.0", nil, nil, "1.0.0")
	out, changed, err := MarkPackument(body, nil, nil, markSet())
	if err != nil || changed || string(out) != string(body) {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestMarkPackument_MissingTimeIsZeroAndResolvable(t *testing.T) {
	body := npmMarkDoc(t, "1.0.0", nil, map[string]string{"1.0.0": "2020-01-01T00:00:00Z"}, "1.0.0", "1.1.0")
	seen := map[string]time.Time{}
	record := func(v string, at time.Time) string { seen[v] = at; return "" }
	if _, _, err := MarkPackument(body, nil, nil, record); err != nil {
		t.Fatal(err)
	}
	if !seen["1.1.0"].IsZero() || seen["1.0.0"].IsZero() {
		t.Fatalf("seen = %v", seen)
	}

	resolved := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	var asked []string
	seen = map[string]time.Time{}
	_, _, err := MarkPackument(body, func(vs []string) map[string]time.Time {
		asked = vs
		return map[string]time.Time{"1.1.0": resolved}
	}, nil, record)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != "1.1.0" || !seen["1.1.0"].Equal(resolved) {
		t.Fatalf("asked=%v seen=%v", asked, seen)
	}
}

func TestMarkPackument_NoVersionsKeyAndBadJSON(t *testing.T) {
	body := []byte(`{"name":"p","version":"1.0.0"}`)
	out, changed, err := MarkPackument(body, nil, nil, markSet("1.0.0"))
	if err != nil || changed || string(out) != string(body) {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if _, _, err := MarkPackument([]byte("nope"), nil, nil, markSet()); err == nil {
		t.Fatal("expected parse error")
	}
}
