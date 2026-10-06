package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
)

const (
	rubygemsAgeOld = "1.0.0 |checksum:aa,created_at:2026-01-01T00:00:00Z\n"
	rubygemsAgeNew = "2.0.0 |checksum:bb,created_at:2026-10-05T00:00:00Z\n"
	rubygemsAgeDoc = "---\n" + rubygemsAgeOld + rubygemsAgeNew
)

// rubygemsAgeEnv adds a mirror to a mirror env whose upstream serves doc as
// the info document of gem "age" and returns the request path for it.
func rubygemsAgeEnv(t *testing.T, doc string, rule ageTestRule, withRule bool) (*rubygemsMirrorEnv, string) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/info/age" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(doc))
	}))
	t.Cleanup(up.Close)
	env := newRubyGemsMirrorEnv(t)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.RubyGems, Kind: registries.KindMirror, Slug: "mirror-age", DisplayName: "age", UpstreamURL: up.URL}); err != nil {
		t.Fatal(err)
	}
	if withRule {
		env.deps.Gateway.Age = ageTestChecker{rule: rule}
	}
	return env, "/rubygems/mirror-age/info/age"
}

func rubygemsAgeRule() ageTestRule {
	return ageTestRule{cutoff: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}
}

func TestRubyGemsAge_InfoHidesTooNewVersions(t *testing.T) {
	env, path := rubygemsAgeEnv(t, rubygemsAgeDoc, rubygemsAgeRule(), true)
	rec := env.get(path)
	want := "---\n" + rubygemsAgeOld
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("status %d body %q, want %q", rec.Code, rec.Body.String(), want)
	}
	if rec.Header().Get("ETag") != quotedMD5(want) {
		t.Fatalf("ETag = %q, want the MD5 of the filtered body", rec.Header().Get("ETag"))
	}
	if rec.Header().Get("Repr-Digest") == "" {
		t.Fatal("Repr-Digest must describe the filtered body")
	}
}

func TestRubyGemsAge_NoRuleLeavesInfoUntouched(t *testing.T) {
	env, path := rubygemsAgeEnv(t, rubygemsAgeDoc, ageTestRule{}, false)
	rec := env.get(path)
	if rec.Code != http.StatusOK || rec.Body.String() != rubygemsAgeDoc {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") != quotedMD5(rubygemsAgeDoc) {
		t.Fatalf("ETag = %q", rec.Header().Get("ETag"))
	}
}

func TestRubyGemsAge_NothingHiddenIsByteIdentical(t *testing.T) {
	rule := rubygemsAgeRule()
	rule.cutoff = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	env, path := rubygemsAgeEnv(t, rubygemsAgeDoc, rule, true)
	if rec := env.get(path); rec.Body.String() != rubygemsAgeDoc {
		t.Fatalf("body %q", rec.Body.String())
	}
}

func TestRubyGemsAge_AllHiddenKeepsHeader(t *testing.T) {
	env, path := rubygemsAgeEnv(t, "---\n"+rubygemsAgeNew, rubygemsAgeRule(), true)
	if rec := env.get(path); rec.Code != http.StatusOK || rec.Body.String() != "---\n" {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
}

// A conditional or ranged request is answered against the filtered body, so
// the upstream's validators and offsets never reach the client.
func TestRubyGemsAge_ConditionalAndRangeUseTheFilteredBody(t *testing.T) {
	env, path := rubygemsAgeEnv(t, rubygemsAgeDoc, rubygemsAgeRule(), true)
	filtered := "---\n" + rubygemsAgeOld

	if rec := env.do(http.MethodGet, path, "If-None-Match", quotedMD5(filtered)); rec.Code != http.StatusNotModified {
		t.Fatalf("matching filtered ETag: status %d", rec.Code)
	}
	if rec := env.do(http.MethodGet, path, "If-None-Match", quotedMD5(rubygemsAgeDoc)); rec.Code != http.StatusOK || rec.Body.String() != filtered {
		t.Fatalf("unfiltered ETag: status %d body %q", rec.Code, rec.Body.String())
	}
	rec := env.do(http.MethodGet, path, "Range", "bytes=4-")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != rubygemsAgeOld {
		t.Fatalf("range: status %d body %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Range") != "bytes 4-"+strconv.Itoa(len(filtered)-1)+"/"+strconv.Itoa(len(filtered)) {
		t.Fatalf("Content-Range = %q", rec.Header().Get("Content-Range"))
	}
}
