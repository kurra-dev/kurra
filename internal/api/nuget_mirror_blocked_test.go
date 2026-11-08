package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

const nugetMultiID = "multi.pkg"

var nugetMultiVersions = []string{"1.0.0", "2.0.0", "3.0.0"}

// blockedVersionList blocks named versions of one package, as a governance
// block set per version does.
type blockedVersionList struct {
	name     string
	versions []string
}

func (b blockedVersionList) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if art.Name == b.name && slices.Contains(b.versions, art.Version) {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"blocked by an admin"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func nugetMultiLeaf(hive, version string) string {
	return `{"@id":"` + hive + nugetMultiID + `/` + version + `.json","catalogEntry":{"@id":"https://catalog.example/` + version + `.json",` +
		`"id":"Multi.Pkg","version":"` + version + `","listed":true,"published":"2020-01-01T00:00:00+00:00"},` +
		`"packageContent":"https://flat.example/` + version + `.nupkg","registration":"` + hive + nugetMultiID + `/index.json"}`
}

// multiRegistration answers the registration index, a page or a leaf of
// multi.pkg; rest is what follows the id in the path.
func (u *fakeNuGetUpstream) multiRegistration(w http.ResponseWriter, hive string, rest []string) {
	index := hive + nugetMultiID + "/index.json"
	leaves := make([]string, 0, len(nugetMultiVersions))
	for _, v := range nugetMultiVersions {
		leaves = append(leaves, nugetMultiLeaf(hive, v))
	}
	page := `{"@id":"` + hive + nugetMultiID + `/page/1.0.0/3.0.0.json","count":3,"lower":"1.0.0","upper":"3.0.0","parent":"` + index + `","items":[` + strings.Join(leaves, ",") + `]}`
	switch {
	case len(rest) == 1 && rest[0] == "index.json":
		_, _ = w.Write([]byte(`{"@id":"` + index + `","count":1,"items":[` + page + `]}`))
	case len(rest) == 3 && rest[0] == "page":
		_, _ = w.Write([]byte(page))
	case len(rest) == 1 && strings.HasSuffix(rest[0], ".json"):
		v := strings.TrimSuffix(rest[0], ".json")
		_, _ = w.Write([]byte(`{"@id":"` + hive + nugetMultiID + `/` + v + `.json","catalogEntry":"https://catalog.example/` + v + `.json","listed":true,` +
			`"packageContent":"https://flat.example/` + v + `.nupkg","registration":"` + index + `"}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func nugetMultiSearch(hive string) string {
	versions := make([]string, 0, len(nugetMultiVersions))
	for _, v := range nugetMultiVersions {
		versions = append(versions, `{"version":"`+v+`","@id":"`+hive+nugetMultiID+`/`+v+`.json"}`)
	}
	return `{"totalHits":2,"data":[{"@id":"` + hive + nugetMultiID + `/index.json","registration":"` + hive + nugetMultiID + `/index.json","id":"Multi.Pkg","version":"3.0.0","versions":[` +
		strings.Join(versions, ",") + `]},` + nugetSearchRow(hive, "Newtonsoft.Json", "13.0.3") + `]}`
}

func nugetBlockedEnv(t *testing.T, blocked ...string) *nugetMirrorEnv {
	t.Helper()
	env := newNuGetMirrorEnv(t)
	if len(blocked) > 0 {
		env.deps.Gateway.Blocklist = blockedVersionList{name: nugetMultiID, versions: blocked}
	}
	return env
}

func nugetStrings(v any) []string {
	var out []string
	for _, e := range v.([]any) {
		out = append(out, e.(string))
	}
	return out
}

func TestNuGetMirrorBlocked_FlatContainerLeavesTheVersionOut(t *testing.T) {
	env := nugetBlockedEnv(t, "3.0.0")
	rec := env.get(nugetA + "/v3-flatcontainer/multi.pkg/index.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := nugetStrings(decodeNuGetJSON(t, rec)["versions"]); !slices.Equal(got, []string{"1.0.0", "2.0.0"}) {
		t.Fatalf("versions = %v", got)
	}
	// The validator follows the body served.
	plain := nugetBlockedEnv(t)
	other := plain.get(nugetA + "/v3-flatcontainer/multi.pkg/index.json")
	if rec.Header().Get("ETag") == "" || rec.Header().Get("ETag") == other.Header().Get("ETag") {
		t.Fatalf("ETags %q and %q should differ when the body does", rec.Header().Get("ETag"), other.Header().Get("ETag"))
	}
}

func TestNuGetMirrorBlocked_NothingBlockedIsUnchanged(t *testing.T) {
	plain := nugetBlockedEnv(t)
	want := plain.get(nugetA + "/v3-flatcontainer/multi.pkg/index.json").Body.String()
	for name, blocked := range map[string]blockedVersionList{
		"other version": {name: nugetMultiID, versions: []string{"9.9.9"}},
		"other package": {name: "other.pkg", versions: []string{"1.0.0", "2.0.0", "3.0.0"}},
	} {
		env := nugetBlockedEnv(t)
		env.deps.Gateway.Blocklist = blocked
		for _, path := range []string{"/v3-flatcontainer/multi.pkg/index.json", "/v3/registration/multi.pkg/index.json", "/v3/search?q=multi"} {
			got := env.get(nugetA + path)
			ref := plain.get(nugetA + path)
			if got.Code != http.StatusOK || got.Body.String() != ref.Body.String() || got.Header().Get("ETag") != ref.Header().Get("ETag") {
				t.Fatalf("%s %s changed:\n%s\nwant\n%s", name, path, got.Body.String(), ref.Body.String())
			}
		}
		if got := env.get(nugetA + "/v3-flatcontainer/multi.pkg/index.json").Body.String(); got != want {
			t.Fatalf("%s: flat index changed: %s", name, got)
		}
	}
}

func TestNuGetMirrorBlocked_RegistrationMarksTheVersionUnlisted(t *testing.T) {
	env := nugetBlockedEnv(t, "2.0.0")
	for _, route := range []string{"registration", "registration-semver2"} {
		base := nugetA + "/v3/" + route + "/multi.pkg/"
		index := decodeNuGetJSON(t, env.get(base+"index.json"))
		page := index["items"].([]any)[0].(map[string]any)
		for _, doc := range []map[string]any{page, decodeNuGetJSON(t, env.get(base+"page/1.0.0/3.0.0.json"))} {
			for _, item := range doc["items"].([]any) {
				entry := item.(map[string]any)["catalogEntry"].(map[string]any)
				version := entry["version"].(string)
				if version != "2.0.0" {
					if entry["listed"] != true || entry["deprecation"] != nil {
						t.Fatalf("%s %s: entry = %v, want untouched", route, version, entry)
					}
					continue
				}
				dep, _ := entry["deprecation"].(map[string]any)
				if entry["listed"] != false || dep == nil || !strings.Contains(dep["message"].(string), "blocked") {
					t.Fatalf("%s %s: entry = %v, want unlisted with a deprecation", route, version, entry)
				}
			}
		}
		leaf := decodeNuGetJSON(t, env.get(base+"2.0.0.json"))
		if leaf["listed"] != false {
			t.Fatalf("%s: blocked leaf = %v", route, leaf)
		}
		if leaf := decodeNuGetJSON(t, env.get(base+"1.0.0.json")); leaf["listed"] != true {
			t.Fatalf("%s: allowed leaf = %v", route, leaf)
		}
	}
}

func TestNuGetMirrorBlocked_SearchDropsTheVersion(t *testing.T) {
	env := nugetBlockedEnv(t, "3.0.0")
	doc := decodeNuGetJSON(t, env.get(nugetA+"/v3/search?q=multi"))
	row := doc["data"].([]any)[0].(map[string]any)
	if row["version"] != "2.0.0" {
		t.Fatalf("top-level version = %v, want the newest left", row["version"])
	}
	if got := len(row["versions"].([]any)); got != 2 {
		t.Fatalf("versions = %v", row["versions"])
	}

	env = nugetBlockedEnv(t, "1.0.0", "2.0.0", "3.0.0")
	doc = decodeNuGetJSON(t, env.get(nugetA+"/v3/search?q=multi"))
	rows := doc["data"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["id"] != "Newtonsoft.Json" {
		t.Fatalf("rows = %v, want the package with no version left dropped", rows)
	}
	if hits := doc["totalHits"]; hits != float64(1) {
		t.Fatalf("totalHits = %v", hits)
	}
}

func TestNuGetMirrorBlocked_AutocompleteVersionsDropTheVersion(t *testing.T) {
	env := nugetBlockedEnv(t, "2.0.0")
	doc := decodeNuGetJSON(t, env.get(nugetA+"/v3/autocomplete?id=multi.pkg"))
	if got := nugetStrings(doc["data"]); !slices.Equal(got, []string{"1.0.0", "3.0.0"}) {
		t.Fatalf("data = %v", got)
	}
}
