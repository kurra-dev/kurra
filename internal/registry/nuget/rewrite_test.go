package nuget

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	testHive = "https://api.nuget.org/v3/registration5-gz-semver2/"
	testFlat = "https://api.nuget.org/v3-flatcontainer/"
	testReg  = "https://kurra.example/nuget/nuget-org"
)

const registrationIndex = `{"@id":"` + testHive + `foo/index.json","count":1,"items":[{
 "@id":"` + testHive + `foo/page/1.0.0/2.0.0.json","count":2,"lower":"1.0.0","upper":"2.0.0","parent":"` + testHive + `foo/index.json",
 "items":[{"@id":"` + testHive + `foo/1.0.0.json",
  "catalogEntry":{"@id":"https://api.nuget.org/v3/catalog0/data/foo.1.0.0.json","id":"Foo","version":"1.0.0+build5","listed":false,"published":"1900-01-01T00:00:00+00:00",
   "deprecation":{"reasons":["Legacy"]},"vulnerabilities":[{"advisoryUrl":"https://github.com/advisories/x","severity":"3"}],
   "dependencyGroups":[{"@id":"https://api.nuget.org/v3/catalog0/data/dg","dependencies":[{"@id":"https://api.nuget.org/v3/catalog0/data/d","id":"Bar","range":"[1.0.0, )","registration":"` + testHive + `bar/index.json"}]}]},
  "packageContent":"` + testFlat + `foo/1.0.0/foo.1.0.0.nupkg","registration":"` + testHive + `foo/index.json"}]}]}`

func decodeAny(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, body)
	}
	return doc
}

func TestRewriteRegistration_Index(t *testing.T) {
	for _, semver2 := range []bool{true, false} {
		own := testReg + RegistrationPath
		if semver2 {
			own = testReg + RegistrationSemVer2Path
		}
		out, err := RewriteRegistration([]byte(registrationIndex), testHive, testFlat, testReg, semver2)
		if err != nil {
			t.Fatal(err)
		}
		doc := decodeAny(t, out)
		if doc["@id"] != own+"foo/index.json" {
			t.Errorf("@id = %v", doc["@id"])
		}
		page := doc["items"].([]any)[0].(map[string]any)
		if page["@id"] != own+"foo/page/1.0.0/2.0.0.json" || page["parent"] != own+"foo/index.json" {
			t.Errorf("page = %v", page)
		}
		leaf := page["items"].([]any)[0].(map[string]any)
		if leaf["@id"] != own+"foo/1.0.0.json" || leaf["registration"] != own+"foo/index.json" {
			t.Errorf("leaf = %v", leaf)
		}
		if leaf["packageContent"] != testReg+"/v3-flatcontainer/foo/1.0.0/foo.1.0.0.nupkg" {
			t.Errorf("packageContent = %v", leaf["packageContent"])
		}
		entry := leaf["catalogEntry"].(map[string]any)
		if entry["@id"] != "https://api.nuget.org/v3/catalog0/data/foo.1.0.0.json" {
			t.Errorf("catalogEntry @id = %v", entry["@id"])
		}
		if entry["listed"] != false || entry["published"] != "1900-01-01T00:00:00+00:00" || entry["deprecation"] == nil || entry["vulnerabilities"] == nil {
			t.Errorf("catalogEntry lost data: %v", entry)
		}
		dep := entry["dependencyGroups"].([]any)[0].(map[string]any)["dependencies"].([]any)[0].(map[string]any)
		if dep["registration"] != own+"bar/index.json" || dep["@id"] != "https://api.nuget.org/v3/catalog0/data/d" {
			t.Errorf("dependency = %v", dep)
		}
	}
}

func TestRewriteRegistration_LeafWithAStringCatalogEntry(t *testing.T) {
	leaf := `{"@id":"` + testHive + `foo/1.0.0.json","catalogEntry":"https://api.nuget.org/v3/catalog0/data/foo.1.0.0.json","listed":true,"packageContent":"` + testFlat + `foo/1.0.0/foo.1.0.0.nupkg","published":"2020-01-01T00:00:00+00:00","registration":"` + testHive + `foo/index.json"}`
	out, err := RewriteRegistration([]byte(leaf), testHive, testFlat, testReg, true)
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeAny(t, out)
	if doc["catalogEntry"] != "https://api.nuget.org/v3/catalog0/data/foo.1.0.0.json" || doc["listed"] != true || doc["published"] != "2020-01-01T00:00:00+00:00" {
		t.Errorf("leaf = %v", doc)
	}
	if doc["packageContent"] != testReg+"/v3-flatcontainer/foo/1.0.0/foo.1.0.0.nupkg" {
		t.Errorf("packageContent = %v", doc["packageContent"])
	}
}

// A package content URL that is not under the flat container is built from the
// id and version of the catalog entry; with neither, it is removed.
func TestRewriteRegistration_PackageContentElsewhere(t *testing.T) {
	elsewhere := `{"@id":"` + testHive + `foo/1.0.0.json","catalogEntry":{"id":"Foo","version":"1.0.0+meta"},"packageContent":"https://cdn.example/pkg/foo.nupkg"}`
	out, err := RewriteRegistration([]byte(elsewhere), testHive, testFlat, testReg, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeAny(t, out)["packageContent"]; got != testReg+"/v3-flatcontainer/foo/1.0.0/foo.1.0.0.nupkg" {
		t.Errorf("packageContent = %v", got)
	}

	bare := `{"@id":"` + testHive + `foo/1.0.0.json","catalogEntry":"https://c.example/x","packageContent":"https://cdn.example/pkg/foo.nupkg","registration":"https://other.example/foo/index.json"}`
	out, err = RewriteRegistration([]byte(bare), testHive, testFlat, testReg, false)
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeAny(t, out)
	if _, ok := doc["packageContent"]; ok {
		t.Errorf("a URL that cannot be mapped was kept: %v", doc)
	}
	if _, ok := doc["registration"]; ok {
		t.Errorf("a registration URL outside the hive was kept: %v", doc)
	}
}

func TestRewriteRegistration_Errors(t *testing.T) {
	for name, body := range map[string]string{
		"not json":       `<html>`,
		"array":          `[]`,
		"trailing":       `{} {}`,
		"foreign id":     `{"@id":"https://elsewhere.example/foo/index.json","items":[]}`,
		"foreign parent": `{"@id":"` + testHive + `foo/page/1/2.json","parent":"https://elsewhere.example/foo/index.json"}`,
	} {
		if _, err := RewriteRegistration([]byte(body), testHive, testFlat, testReg, false); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The URLs are matched without regard to case, as hosts are.
func TestRewriteRegistration_MatchesHiveCaseInsensitively(t *testing.T) {
	out, err := RewriteRegistration([]byte(`{"@id":"HTTPS://API.NUGET.ORG/v3/registration5-gz-semver2/foo/index.json"}`), testHive, testFlat, testReg, true)
	if err != nil {
		t.Fatal(err)
	}
	if decodeAny(t, out)["@id"] != testReg+RegistrationSemVer2Path+"foo/index.json" {
		t.Errorf("out = %s", out)
	}
}

const searchResult = `{"totalHits":3,"data":[
 {"@id":"` + testHive + `foo/index.json","registration":"` + testHive + `foo/index.json","id":"Foo","version":"1.0.0","projectUrl":"https://foo.example",
  "versions":[{"version":"1.0.0","@id":"` + testHive + `foo/1.0.0.json"}]},
 {"@id":"https://other.example/bar/index.json","registration":"https://other.example/bar/index.json","id":"Bar","version":"2.0.0+x",
  "versions":[{"version":"2.0.0+x","@id":"https://other.example/bar/2.0.0.json"}]},
 {"id":"Denied","version":"1.0.0"}]}`

func TestRewriteSearch(t *testing.T) {
	res := Resources{Hives: []Hive{{Base: "https://api.nuget.org/v3/registration5-semver1/"}, {Base: testHive, SemVer2: true}}}
	deny := func(id string) bool { return id == "Denied" }
	out, err := RewriteSearch([]byte(searchResult), res, testReg, deny)
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeAny(t, out)
	if doc["totalHits"] != float64(2) {
		t.Errorf("totalHits = %v, want 3 less the dropped row", doc["totalHits"])
	}
	rows := doc["data"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows = %v", rows)
	}
	foo := rows[0].(map[string]any)
	if foo["@id"] != testReg+RegistrationSemVer2Path+"foo/index.json" || foo["registration"] != testReg+RegistrationSemVer2Path+"foo/index.json" {
		t.Errorf("foo = %v", foo)
	}
	if v := foo["versions"].([]any)[0].(map[string]any); v["@id"] != testReg+RegistrationSemVer2Path+"foo/1.0.0.json" {
		t.Errorf("foo version = %v", v)
	}
	if foo["projectUrl"] != "https://foo.example" {
		t.Errorf("projectUrl = %v", foo["projectUrl"])
	}
	// URLs no hive names are built from the id and version.
	bar := rows[1].(map[string]any)
	if bar["registration"] != testReg+RegistrationPath+"bar/index.json" || bar["@id"] != testReg+RegistrationPath+"bar/index.json" {
		t.Errorf("bar = %v", bar)
	}
	if v := bar["versions"].([]any)[0].(map[string]any); v["@id"] != testReg+RegistrationPath+"bar/2.0.0.json" {
		t.Errorf("bar version = %v", v)
	}
	if strings.Contains(string(out), "nuget.org") || strings.Contains(string(out), "other.example") {
		t.Errorf("result names an upstream host: %s", out)
	}
}

func TestRewriteSearch_Errors(t *testing.T) {
	for name, body := range map[string]string{
		"not json": `<html>`,
		"no data":  `{"totalHits":0}`,
		"bad row":  `{"data":["x"]}`,
	} {
		if _, err := RewriteSearch([]byte(body), Resources{}, testReg, nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestRewriteAutocomplete(t *testing.T) {
	out, err := RewriteAutocomplete([]byte(`{"totalHits":3,"data":["Foo","Denied","Bar"]}`), func(id string) bool { return id == "Denied" })
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeAny(t, out)
	if rows := doc["data"].([]any); len(rows) != 2 || doc["totalHits"] != float64(2) {
		t.Errorf("result = %s", out)
	}
	// Nothing to drop leaves the count alone.
	out, _ = RewriteAutocomplete([]byte(`{"totalHits":5000,"data":["Foo"]}`), nil)
	if decodeAny(t, out)["totalHits"] != float64(5000) {
		t.Errorf("totalHits changed: %s", out)
	}
	if _, err := RewriteAutocomplete([]byte(`{}`), nil); err == nil {
		t.Error("a result without data is an error")
	}
}

func TestValidators(t *testing.T) {
	for _, id := range []string{"Newtonsoft.Json", "a", "my_pkg-1"} {
		if !ValidID(id) {
			t.Errorf("ValidID(%q) = false", id)
		}
	}
	for _, id := range []string{"", ".", "..", "a/b", "a b", "é", strings.Repeat("a", 129), "a%2fb", "a?b"} {
		if ValidID(id) {
			t.Errorf("ValidID(%q) = true", id)
		}
	}
	for _, v := range []string{"1.0.0", "1.0.0-beta.1", "1.0.0+meta", "13.0.3"} {
		if !ValidVersion(v) {
			t.Errorf("ValidVersion(%q) = false", v)
		}
	}
	for _, v := range []string{"", ".", "..", "1/2", "1 0"} {
		if ValidVersion(v) {
			t.Errorf("ValidVersion(%q) = true", v)
		}
	}
	for rest, want := range map[string]bool{
		"index.json": true, "1.0.0.json": true, "page/1.0.0/2.0.0.json": true,
		"page/1.0.0/2.0.0": false, "x": false, "../x.json": false, "page/../x.json": false, "a/b.json": false, "page/a/b/c.json": false, "": false,
	} {
		if got := ValidRegistrationRest(rest); got != want {
			t.Errorf("ValidRegistrationRest(%q) = %v, want %v", rest, got, want)
		}
	}
}
