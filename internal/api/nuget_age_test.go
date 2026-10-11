package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

var nugetAgeCutoff = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

// nugetAgeEnv is the mirror env with a minimum-age rule that hides every
// version the fake upstream lists without a usable publish time, and knows the
// given times for the flat container list.
func nugetAgeEnv(t *testing.T, times map[string]time.Time) *nugetMirrorEnv {
	t.Helper()
	env := newNuGetMirrorEnv(t)
	env.deps.Gateway.Age = ageTestChecker{rule: ageTestRule{cutoff: nugetAgeCutoff, times: times}}
	return env
}

const nugetAgeReg = nugetA + "/v3/registration/newtonsoft.json/"

func TestNuGetAge_RegistrationIndexDropsHiddenPages(t *testing.T) {
	env := nugetAgeEnv(t, nil)
	rec := env.get(nugetAgeReg + "index.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	doc := decodeNuGetJSON(t, rec)
	if items, _ := doc["items"].([]any); len(items) != 0 || doc["count"] != float64(0) {
		t.Fatalf("index = %s", rec.Body.String())
	}
	if doc["@id"] == nil {
		t.Fatalf("other fields lost: %s", rec.Body.String())
	}
}

func TestNuGetAge_RegistrationPageEmptiedAndLeafUntouched(t *testing.T) {
	env := nugetAgeEnv(t, nil)
	rec := env.get(nugetAgeReg + "page/13.0.3/13.0.3.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	doc := decodeNuGetJSON(t, rec)
	if items, _ := doc["items"].([]any); len(items) != 0 || doc["count"] != float64(0) {
		t.Fatalf("page = %s", rec.Body.String())
	}
	// A leaf document is not a listing.
	if rec := env.get(nugetAgeReg + "13.0.3.json"); rec.Code != http.StatusOK {
		t.Fatalf("leaf status = %d", rec.Code)
	}
}

func TestNuGetAge_NoRuleLeavesDocumentsAlone(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	plain := env.get(nugetAgeReg + "index.json")
	versions := env.get(nugetA + "/v3-flatcontainer/newtonsoft.json/index.json")

	env.deps.Gateway.Age = ageTestChecker{}
	for _, tc := range []struct {
		path string
		want string
	}{
		{nugetAgeReg + "index.json", plain.Body.String()},
		{nugetA + "/v3-flatcontainer/newtonsoft.json/index.json", versions.Body.String()},
	} {
		if got := env.get(tc.path).Body.String(); got != tc.want {
			t.Fatalf("%s changed without a rule:\n%s\nwant\n%s", tc.path, got, tc.want)
		}
	}
	if doc := decodeNuGetJSON(t, plain); doc["count"] != float64(1) {
		t.Fatalf("index = %v", doc)
	}
}

func TestNuGetAge_FlatVersionListUsesResolvedTimes(t *testing.T) {
	path := nugetA + "/v3-flatcontainer/newtonsoft.json/index.json"
	for name, tc := range map[string]struct {
		times map[string]time.Time
		want  string
	}{
		"old version kept":     {map[string]time.Time{"13.0.3": nugetAgeCutoff.Add(-time.Hour)}, `{"versions":["13.0.3"]}`},
		"new version hidden":   {map[string]time.Time{"13.0.3": nugetAgeCutoff.Add(time.Hour)}, `{"versions":[]}`},
		"unknown time hidden":  {nil, `{"versions":[]}`},
		"case of id is folded": {map[string]time.Time{"13.0.3": nugetAgeCutoff.Add(time.Hour)}, `{"versions":[]}`},
	} {
		env := nugetAgeEnv(t, tc.times)
		p := path
		if name == "case of id is folded" {
			p = nugetA + "/v3-flatcontainer/Newtonsoft.Json/index.json"
		}
		rec := env.get(p)
		if rec.Code != http.StatusOK || rec.Body.String() != tc.want {
			t.Fatalf("%s: status = %d, body = %s, want %s", name, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

// A filtered document carries a validator of its own bytes, so a client's
// cached copy of the unfiltered list is not revalidated as current.
func TestNuGetAge_FilteredBodyHasItsOwnValidator(t *testing.T) {
	path := nugetA + "/v3-flatcontainer/newtonsoft.json/index.json"
	env := newNuGetMirrorEnv(t)
	plain := env.get(path)
	env.deps.Gateway.Age = ageTestChecker{rule: ageTestRule{cutoff: nugetAgeCutoff}}

	rec := env.get(path)
	if rec.Body.String() == plain.Body.String() {
		t.Fatal("the list was not filtered")
	}
	if rec.Header().Get("ETag") == "" || rec.Header().Get("ETag") == plain.Header().Get("ETag") {
		t.Fatalf("ETag = %q, unfiltered %q", rec.Header().Get("ETag"), plain.Header().Get("ETag"))
	}

	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.SetBasicAuth("token", "kurra_test")
	req.Header.Set("If-None-Match", plain.Header().Get("ETag"))
	stale := httptest.NewRecorder()
	env.router.ServeHTTP(stale, req)
	if stale.Code != http.StatusOK || stale.Body.String() != rec.Body.String() {
		t.Fatalf("a stale validator got %d %s", stale.Code, stale.Body.String())
	}

	req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	fresh := httptest.NewRecorder()
	env.router.ServeHTTP(fresh, req)
	if fresh.Code != http.StatusNotModified {
		t.Fatalf("the current validator got %d", fresh.Code)
	}
}
