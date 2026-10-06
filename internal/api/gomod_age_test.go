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

var (
	gomodAgeCutoff = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	gomodAgeTimes  = map[string]time.Time{
		"v1.0.0": gomodAgeCutoff.Add(-48 * time.Hour),
		"v1.1.0": gomodAgeCutoff.Add(-24 * time.Hour),
		"v2.0.0": gomodAgeCutoff.Add(time.Hour),
	}
)

// gomodAgeEnv is a Go mirror whose upstream lists v1.0.0, v1.1.0 and v2.0.0
// and names latest as @latest's version.
func gomodAgeEnv(t *testing.T, latest string, latestHasTime bool, rule *ageTestRule) *goMirrorEnv {
	t.Helper()
	env := newGoMirrorEnv(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/@v/list"):
			_, _ = w.Write([]byte("v1.0.0\nv1.1.0\nv2.0.0\n"))
		case strings.HasSuffix(r.URL.Path, "/@latest"):
			body := `{"Version":"` + latest + `"`
			if latestHasTime {
				body += `,"Time":"` + gomodAgeTimes[latest].Format(time.RFC3339) + `"`
			}
			_, _ = w.Write([]byte(body + "}"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(up.Close)
	if _, err := env.store.Create(context.Background(), registries.Registry{
		TenantID: "t1", Ecosystem: registries.Go, Kind: registries.KindMirror,
		Slug: "age", DisplayName: "age", UpstreamURL: up.URL,
	}); err != nil {
		t.Fatal(err)
	}
	if rule != nil {
		env.deps.Gateway.Age = ageTestChecker{rule: *rule}
	}
	return env
}

func gomodAgeRule() *ageTestRule {
	return &ageTestRule{cutoff: gomodAgeCutoff, times: gomodAgeTimes}
}

func TestGoModAge_ListHidesTooNew(t *testing.T) {
	env := gomodAgeEnv(t, "v2.0.0", false, gomodAgeRule())
	rec := env.get("/go/age/example.com/m/@v/list")
	if rec.Code != http.StatusOK || rec.Body.String() != "v1.0.0\nv1.1.0\n" {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
	}
}

func TestGoModAge_ListAllHiddenIsEmpty200(t *testing.T) {
	rule := &ageTestRule{cutoff: gomodAgeCutoff.Add(-100 * time.Hour), times: gomodAgeTimes}
	env := gomodAgeEnv(t, "v2.0.0", false, rule)
	rec := env.get("/go/age/example.com/m/@v/list")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
	}
}

func TestGoModAge_LatestHiddenIs404(t *testing.T) {
	for _, withTime := range []bool{false, true} {
		env := gomodAgeEnv(t, "v2.0.0", withTime, gomodAgeRule())
		if rec := env.get("/go/age/example.com/m/@latest"); rec.Code != http.StatusNotFound {
			t.Fatalf("withTime=%v: status = %d body = %q, want 404", withTime, rec.Code, rec.Body.String())
		}
	}
}

func TestGoModAge_LatestOldEnoughPassesThrough(t *testing.T) {
	for _, withTime := range []bool{false, true} {
		env := gomodAgeEnv(t, "v1.1.0", withTime, gomodAgeRule())
		rec := env.get("/go/age/example.com/m/@latest")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"Version":"v1.1.0"`) {
			t.Fatalf("withTime=%v: status = %d body = %q", withTime, rec.Code, rec.Body.String())
		}
	}
}

func TestGoModAge_NoRuleIsUntouched(t *testing.T) {
	env := gomodAgeEnv(t, "v2.0.0", false, nil)
	if rec := env.get("/go/age/example.com/m/@v/list"); rec.Code != http.StatusOK || rec.Body.String() != "v1.0.0\nv1.1.0\nv2.0.0\n" {
		t.Fatalf("list: status = %d body = %q", rec.Code, rec.Body.String())
	}
	if rec := env.get("/go/age/example.com/m/@latest"); rec.Code != http.StatusOK {
		t.Fatalf("latest: status = %d", rec.Code)
	}
	env.deps.Gateway.Age = ageTestChecker{}
	if rec := env.get("/go/age/example.com/m/@v/list"); rec.Body.String() != "v1.0.0\nv1.1.0\nv2.0.0\n" {
		t.Fatalf("nil rule: body = %q", rec.Body.String())
	}
}
