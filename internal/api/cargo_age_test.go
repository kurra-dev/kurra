package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
)

var cargoAgeCutoff = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

const (
	cargoAgeOld   = `{"name":"foo","vers":"1.0.0","cksum":"aa","pubtime":"2026-09-01T00:00:00Z"}`
	cargoAgeNew   = `{"name":"foo","vers":"2.0.0","cksum":"bb","pubtime":"2026-10-05T00:00:00Z"}`
	cargoAgeNoPub = `{"name":"foo","vers":"3.0.0","cksum":"cc"}`
)

// cargoAgeServe mounts a mirror of a one-crate upstream serving index and
// returns a getter for /cargo/age/3/f/foo with Gateway.Age set to checker.
func cargoAgeServe(t *testing.T, index string, checker ageTestChecker) func(header ...string) *httptest.ResponseRecorder {
	t.Helper()
	env := newCargoMirrorEnv(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/3/f/foo" {
			_, _ = w.Write([]byte(index))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(up.Close)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: "age", DisplayName: "age", UpstreamURL: up.URL}); err != nil {
		t.Fatal(err)
	}
	env.deps.Gateway.Age = checker
	return func(header ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/cargo/age/3/f/foo", nil)
		req.Header.Set("Authorization", "kurra_test")
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		rec := httptest.NewRecorder()
		NewRouter(env.deps).ServeHTTP(rec, req)
		return rec
	}
}

func TestCargoAge_HidesTooNewVersions(t *testing.T) {
	index := cargoAgeOld + "\n" + cargoAgeNew + "\n" + cargoAgeNoPub + "\n"
	get := cargoAgeServe(t, index, ageTestChecker{rule: ageTestRule{cutoff: cargoAgeCutoff}})
	rec := get()
	if rec.Code != http.StatusOK || rec.Body.String() != cargoAgeOld+"\n" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("Cache-Control = %q", cc)
	}
}

func TestCargoAge_ETagIsOfTheFilteredBody(t *testing.T) {
	index := cargoAgeOld + "\n" + cargoAgeNew + "\n"
	filtered := cargoAgeServe(t, index, ageTestChecker{rule: ageTestRule{cutoff: cargoAgeCutoff}})
	plain := cargoAgeServe(t, index, ageTestChecker{})

	f, p := filtered(), plain()
	if f.Header().Get("ETag") == "" || f.Header().Get("ETag") == p.Header().Get("ETag") {
		t.Fatalf("filtered ETag %q must differ from the unfiltered %q", f.Header().Get("ETag"), p.Header().Get("ETag"))
	}
	// A validator for the unfiltered body must not earn a 304.
	if rec := filtered("If-None-Match", p.Header().Get("ETag")); rec.Code != http.StatusOK {
		t.Fatalf("stale validator got %d", rec.Code)
	}
	if rec := filtered("If-None-Match", f.Header().Get("ETag")); rec.Code != http.StatusNotModified {
		t.Fatalf("matching validator got %d", rec.Code)
	}
}

func TestCargoAge_NoRuleIsUntouched(t *testing.T) {
	index := cargoAgeOld + "\n" + cargoAgeNew + "\n" + cargoAgeNoPub + "\n"
	get := cargoAgeServe(t, index, ageTestChecker{})
	if rec := get(); rec.Code != http.StatusOK || rec.Body.String() != index {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestCargoAge_NothingHiddenIsByteIdentical(t *testing.T) {
	index := cargoAgeOld + "\nnot json\n"
	get := cargoAgeServe(t, index, ageTestChecker{rule: ageTestRule{cutoff: cargoAgeCutoff}})
	if rec := get(); rec.Code != http.StatusOK || rec.Body.String() != index {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestCargoAge_GarbledLineKept(t *testing.T) {
	index := cargoAgeOld + "\n{garbled\n" + cargoAgeNew + "\n"
	get := cargoAgeServe(t, index, ageTestChecker{rule: ageTestRule{cutoff: cargoAgeCutoff}})
	if rec := get(); rec.Body.String() != cargoAgeOld+"\n{garbled\n" {
		t.Fatalf("got %q", rec.Body.String())
	}
}

func TestCargoAge_AllHiddenIs404(t *testing.T) {
	get := cargoAgeServe(t, cargoAgeNew+"\n"+cargoAgeNoPub+"\n", ageTestChecker{rule: ageTestRule{cutoff: cargoAgeCutoff}})
	rec := get()
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not found") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}
