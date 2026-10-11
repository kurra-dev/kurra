package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
)

var composerAgeCutoff = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

const composerAgeDoc = `{"minified":"composer/2.0","packages":{"age/pkg":[` +
	`{"name":"age/pkg","version":"v2.0.0","time":"2026-10-05T00:00:00+00:00","dist":{"type":"zip","url":"https://up.example/2.zip","reference":"ref2"}},` +
	`{"version":"v1.1.0","time":"2026-09-01T00:00:00+00:00","dist":{"type":"zip","url":"https://up.example/11.zip","reference":"ref11"}},` +
	`{"version":"v1.0.0","time":"2026-08-01T00:00:00+00:00","dist":{"type":"zip","url":"https://up.example/10.zip","reference":"ref10"}}]}}`

// composerAgeEnv is the mirror env plus a mirror of an upstream that serves
// composerAgeDoc for age/pkg, with Gateway.Age set to rule (nil: no policy).
func composerAgeEnv(t *testing.T, rule ageTestRule, withRule bool) *composerMirrorEnv {
	t.Helper()
	env := newComposerMirrorEnv(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p2/age/pkg.json":
			_, _ = w.Write([]byte(composerAgeDoc))
		case "/p2/age/pkg~dev.json":
			_, _ = w.Write([]byte(`{"packages":{"age/pkg":[{"name":"age/pkg","version":"dev-main","time":"2026-10-06T00:00:00+00:00","dist":{"type":"zip","url":"https://up.example/dev.zip","reference":"refdev"}}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(up.Close)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Composer, Kind: registries.KindMirror, Slug: "mirror-age", DisplayName: "age", UpstreamURL: up.URL}); err != nil {
		t.Fatal(err)
	}
	if withRule {
		env.deps.Gateway.Age = ageTestChecker{rule: rule}
	}
	return env
}

func composerAgeVersions(t *testing.T, body []byte) (versions []string, minified bool) {
	t.Helper()
	var doc struct {
		Minified string `json:"minified"`
		Packages map[string][]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, body)
	}
	for _, v := range doc.Packages["age/pkg"] {
		versions = append(versions, v.Version)
	}
	return versions, doc.Minified != ""
}

func TestComposerAge_HidesTooNewVersions(t *testing.T) {
	// Times are read from the document by the filter; ageTestRule hides
	// anything newer than the cutoff.
	env := composerAgeEnv(t, ageTestRule{cutoff: composerAgeCutoff}, true)
	rec := env.get("/composer/mirror-age/p2/age/pkg.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	got, minified := composerAgeVersions(t, rec.Body.Bytes())
	if strings.Join(got, ",") != "v1.1.0,v1.0.0" || minified {
		t.Fatalf("versions = %v minified = %v", got, minified)
	}
	for _, u := range composerDistURLs(t, rec.Body.Bytes(), "age/pkg") {
		if !strings.HasPrefix(u, composerPublicBase+"/composer/mirror-age/dists/age/pkg/") {
			t.Fatalf("dist url not rewritten: %s", u)
		}
	}

	// The ETag follows the filtered bytes, so a revalidation is a 304.
	etag := rec.Header().Get("ETag")
	req := httptest.NewRequest(http.MethodGet, "/composer/mirror-age/p2/age/pkg.json", nil)
	req.SetBasicAuth("token", "kurra_test")
	req.Header.Set("If-None-Match", etag)
	again := httptest.NewRecorder()
	NewRouter(env.deps).ServeHTTP(again, req)
	if etag == "" || again.Code != http.StatusNotModified {
		t.Fatalf("etag = %q, revalidation status = %d", etag, again.Code)
	}
}

func TestComposerAge_DevDocumentIsFilteredToo(t *testing.T) {
	env := composerAgeEnv(t, ageTestRule{cutoff: composerAgeCutoff}, true)
	rec := env.get("/composer/mirror-age/p2/age/pkg~dev.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got, _ := composerAgeVersions(t, rec.Body.Bytes()); len(got) != 0 {
		t.Fatalf("dev versions = %v", got)
	}
}

func TestComposerAge_NoRuleLeavesTheListingAlone(t *testing.T) {
	for _, withChecker := range []bool{false, true} {
		env := composerAgeEnv(t, ageTestRule{}, withChecker)
		if withChecker {
			env.deps.Gateway.Age = ageTestChecker{}
		}
		rec := env.get("/composer/mirror-age/p2/age/pkg.json")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		got, minified := composerAgeVersions(t, rec.Body.Bytes())
		if len(got) != 3 || !minified {
			t.Fatalf("checker=%v: versions = %v minified = %v", withChecker, got, minified)
		}
	}
}

func TestComposerAge_NothingHiddenKeepsTheDocument(t *testing.T) {
	env := composerAgeEnv(t, ageTestRule{cutoff: composerAgeCutoff.AddDate(1, 0, 0)}, true)
	rec := env.get("/composer/mirror-age/p2/age/pkg.json")
	got, minified := composerAgeVersions(t, rec.Body.Bytes())
	if len(got) != 3 || !minified {
		t.Fatalf("versions = %v minified = %v", got, minified)
	}
}
