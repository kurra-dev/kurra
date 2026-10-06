package nuget

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

var nugetAgeCutoff = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

// nugetAgeHides hides what was published after the cutoff or has no time.
func nugetAgeHides(_ string, t time.Time) bool { return t.IsZero() || t.After(nugetAgeCutoff) }

func nugetAgeLeaf(version, published string) string {
	return `{"@id":"https://r/x/` + version + `.json","catalogEntry":{"id":"X","version":"` + version + `","published":"` + published + `","tags":["a"]},"packageContent":"https://f/x"}`
}

const (
	nugetAgeOld  = "2026-01-01T00:00:00Z"
	nugetAgeNew  = "2026-10-05T00:00:00Z"
	nugetAgeNone = "1900-01-01T00:00:00+00:00"
)

func nugetAgeDecode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	return m
}

func nugetAgeVersions(t *testing.T, leaves any) []string {
	t.Helper()
	var out []string
	for _, l := range leaves.([]any) {
		out = append(out, l.(map[string]any)["catalogEntry"].(map[string]any)["version"].(string))
	}
	return out
}

func TestFilterRegistrationByAge_PageDocument(t *testing.T) {
	body := `{"@id":"p","count":4,"lower":"1.0.0","upper":"4.0.0","parent":"i","extra":{"k":1},"items":[` +
		nugetAgeLeaf("1.0.0", nugetAgeOld) + `,` + nugetAgeLeaf("2.0.0", nugetAgeOld) + `,` +
		nugetAgeLeaf("3.0.0", nugetAgeNew) + `,` + nugetAgeLeaf("4.0.0", nugetAgeNone) + `]}`
	out, changed, err := FilterRegistrationByAge([]byte(body), nugetAgeHides)
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	doc := nugetAgeDecode(t, out)
	if got := nugetAgeVersions(t, doc["items"]); !reflect.DeepEqual(got, []string{"1.0.0", "2.0.0"}) {
		t.Fatalf("versions = %v", got)
	}
	if doc["count"] != float64(2) || doc["lower"] != "1.0.0" || doc["upper"] != "2.0.0" {
		t.Fatalf("count/lower/upper = %v/%v/%v", doc["count"], doc["lower"], doc["upper"])
	}
	if doc["parent"] != "i" || doc["extra"].(map[string]any)["k"] != float64(1) {
		t.Fatalf("other fields changed: %s", out)
	}
	leaf := doc["items"].([]any)[0].(map[string]any)
	if leaf["packageContent"] != "https://f/x" || leaf["catalogEntry"].(map[string]any)["tags"] == nil {
		t.Fatalf("leaf fields changed: %v", leaf)
	}
}

func TestFilterRegistrationByAge_AllHiddenPageDocumentIsEmpty(t *testing.T) {
	body := `{"count":1,"lower":"3.0.0","upper":"3.0.0","items":[` + nugetAgeLeaf("3.0.0", nugetAgeNew) + `]}`
	out, changed, err := FilterRegistrationByAge([]byte(body), nugetAgeHides)
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	doc := nugetAgeDecode(t, out)
	if items, ok := doc["items"].([]any); !ok || len(items) != 0 || doc["count"] != float64(0) {
		t.Fatalf("doc = %s", out)
	}
}

func TestFilterRegistrationByAge_IndexWithMixedPages(t *testing.T) {
	body := `{"@id":"i","count":3,"items":[` +
		`{"@id":"p1","count":2,"lower":"1.0.0","upper":"2.0.0","items":[` + nugetAgeLeaf("1.0.0", nugetAgeOld) + `,` + nugetAgeLeaf("2.0.0", nugetAgeOld) + `]},` +
		`{"@id":"p2","count":3,"lower":"3.0.0","upper":"5.0.0","items":[` + nugetAgeLeaf("3.0.0", nugetAgeOld) + `,` + nugetAgeLeaf("4.0.0", nugetAgeNew) + `,` + nugetAgeLeaf("5.0.0", nugetAgeNew) + `]},` +
		`{"@id":"p3","count":1,"lower":"6.0.0","upper":"6.0.0","items":[` + nugetAgeLeaf("6.0.0", nugetAgeNew) + `]}]}`
	out, changed, err := FilterRegistrationByAge([]byte(body), nugetAgeHides)
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	doc := nugetAgeDecode(t, out)
	pages := doc["items"].([]any)
	if doc["count"] != float64(2) || len(pages) != 2 {
		t.Fatalf("index count = %v, pages = %d: %s", doc["count"], len(pages), out)
	}
	p1, p2 := pages[0].(map[string]any), pages[1].(map[string]any)
	if p1["count"] != float64(2) || p1["lower"] != "1.0.0" || p1["upper"] != "2.0.0" {
		t.Fatalf("untouched page changed: %v", p1)
	}
	if p2["@id"] != "p2" || p2["count"] != float64(1) || p2["lower"] != "3.0.0" || p2["upper"] != "3.0.0" {
		t.Fatalf("filtered page = %v", p2)
	}
}

func TestFilterRegistrationByAge_BoundsMoveToTheKeptLeaves(t *testing.T) {
	body := `{"count":1,"items":[{"@id":"p","count":3,"lower":"1.0.0","upper":"3.0.0","items":[` +
		nugetAgeLeaf("1.0.0", nugetAgeNew) + `,` + nugetAgeLeaf("2.0.0-Beta", nugetAgeOld) + `,` + nugetAgeLeaf("3.0.0", nugetAgeNew) + `]}]}`
	out, _, err := FilterRegistrationByAge([]byte(body), nugetAgeHides)
	if err != nil {
		t.Fatal(err)
	}
	page := nugetAgeDecode(t, out)["items"].([]any)[0].(map[string]any)
	if page["lower"] != "2.0.0-beta" || page["upper"] != "2.0.0-beta" || page["count"] != float64(1) {
		t.Fatalf("page = %v", page)
	}
}

func TestFilterRegistrationByAge_AllPagesHidden(t *testing.T) {
	body := `{"count":1,"items":[{"@id":"p","count":1,"lower":"1.0.0","upper":"1.0.0","items":[` + nugetAgeLeaf("1.0.0", nugetAgeNew) + `]}]}`
	out, changed, err := FilterRegistrationByAge([]byte(body), nugetAgeHides)
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	doc := nugetAgeDecode(t, out)
	if items, ok := doc["items"].([]any); !ok || len(items) != 0 || doc["count"] != float64(0) {
		t.Fatalf("doc = %s", out)
	}
}

func TestFilterRegistrationByAge_NothingToHideIsUnchanged(t *testing.T) {
	for name, body := range map[string]string{
		"pages by reference": `{"count":1,"items":[{"@id":"p","count":2,"lower":"1.0.0","upper":"2.0.0"}]}`,
		"all kept":           `{"count":1,"items":[{"@id":"p","count":1,"lower":"1.0.0","upper":"1.0.0","items":[` + nugetAgeLeaf("1.0.0", nugetAgeOld) + `]}]}`,
		"no items":           `{"count":0}`,
		"empty items":        `{"count":0,"items":[]}`,
	} {
		out, changed, err := FilterRegistrationByAge([]byte(body), nugetAgeHides)
		if err != nil || changed || string(out) != body {
			t.Fatalf("%s: changed = %v, err = %v, out = %s", name, changed, err, out)
		}
	}
}

func TestFilterRegistrationByAge_InvalidJSON(t *testing.T) {
	if _, _, err := FilterRegistrationByAge([]byte(`[1]`), nugetAgeHides); err == nil {
		t.Fatal("a non-object document must be an error")
	}
	if _, _, err := FilterRegistrationByAge([]byte(`{"items":[{"catalogEntry":"x"}]}`), nugetAgeHides); err == nil {
		t.Fatal("an unreadable leaf must be an error")
	}
}

func TestFilterVersionsByAge(t *testing.T) {
	times := func(vs []string) map[string]time.Time {
		if len(vs) != 4 {
			t.Fatalf("times asked for %v", vs)
		}
		return map[string]time.Time{
			"1.0.0":      nugetAgeCutoff.Add(-time.Hour),
			"2.0.0-beta": nugetAgeCutoff.Add(-time.Hour),
			"3.0.0":      nugetAgeCutoff.Add(time.Hour),
		}
	}
	out, changed, err := FilterVersionsByAge([]byte(`{"versions":["1.0.0","2.0.0-beta","3.0.0","4.0.0"]}`), times, nugetAgeHides)
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	if string(out) != `{"versions":["1.0.0","2.0.0-beta"]}` {
		t.Fatalf("out = %s", out)
	}
}

func TestFilterVersionsByAge_AllHiddenAndUnchanged(t *testing.T) {
	out, changed, err := FilterVersionsByAge([]byte(`{"versions":["1.0.0"]}`), nil, nugetAgeHides)
	if err != nil || !changed || string(out) != `{"versions":[]}` {
		t.Fatalf("out = %s, changed = %v, err = %v", out, changed, err)
	}
	keep := func(string, time.Time) bool { return false }
	body := `{"versions":["1.0.0"]}`
	out, changed, err = FilterVersionsByAge([]byte(body), nil, keep)
	if err != nil || changed || string(out) != body {
		t.Fatalf("out = %s, changed = %v, err = %v", out, changed, err)
	}
	if _, _, err := FilterVersionsByAge([]byte(`{"versions":"x"}`), nil, keep); err == nil || !strings.Contains(err.Error(), "version list") {
		t.Fatalf("err = %v", err)
	}
}
