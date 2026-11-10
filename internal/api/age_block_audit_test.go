package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestRepeatWindow(t *testing.T) {
	now := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	w := newRepeatWindow(10*time.Minute, 100)
	w.now = func() time.Time { return now }

	if !w.first("a") {
		t.Fatal("the first sighting must be reported")
	}
	if w.first("a") {
		t.Fatal("a repeat inside the window must not be")
	}
	if !w.first("b") {
		t.Fatal("another key is its own first sighting")
	}
	now = now.Add(9 * time.Minute)
	if w.first("a") {
		t.Fatal("still inside the window")
	}
	now = now.Add(2 * time.Minute) // 11 minutes after the first sighting
	if !w.first("a") {
		t.Fatal("after the window the same key is reported again")
	}
}

func TestRepeatWindow_StaysBounded(t *testing.T) {
	w := newRepeatWindow(time.Hour, 50)
	for i := range 500 {
		w.first(string(rune('a'+i%26)) + string(rune('a'+i/26)))
	}
	if len(w.seen) > 50 {
		t.Fatalf("remembers %d keys, the cap is 50", len(w.seen))
	}
}

func ageBlockRequest(t *testing.T, deps Deps, principal auth.Principal, art registry.Artifact, verdict cache.AgeVerdict) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/npm/left-pad/-/left-pad-1.3.0.tgz", nil)
	c.Set(principalContextKey, principal)
	if handleFetchError(c, deps, art, &cache.ErrAgeBlocked{Artifact: art, Verdict: verdict}) {
		t.Fatal("a refused artifact must stop the request")
	}
	return rec
}

func TestAgeBlock_IsAnsweredAndAudited(t *testing.T) {
	saved := ageBlocks
	ageBlocks = newRepeatWindow(ageBlockAuditWindow, ageBlockAuditMax)
	t.Cleanup(func() { ageBlocks = saved })

	logger, store := newRecordingAudit()
	deps := Deps{Audit: logger}
	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1", UserID: "u1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}
	released := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	verdict := cache.AgeVerdict{
		Blocked: true, Reason: "released 2 days ago; policy requires 7 days (available 2026-10-12)",
		ReleasedAt: released, AvailableAt: released.Add(7 * 24 * time.Hour),
	}

	rec := ageBlockRequest(t, deps, principal, art, verdict)
	wantBody := `{"error":"Access is denied: left-pad 1.3.0 is blocked by kurra's minimum release age policy: ` + verdict.Reason + `. Ask an administrator to review this decision."}`
	if rec.Code != http.StatusUnavailableForLegalReasons || rec.Body.String() != wantBody {
		t.Fatalf("response %d %q", rec.Code, rec.Body.String())
	}
	if len(store.events) != 1 {
		t.Fatalf("recorded %d events, want 1", len(store.events))
	}
	e := store.events[0]
	if e.Action != audit.ActionArtifactAgeBlocked || e.Actor != "u1" || e.TenantID != "t1" || e.OrganizationID != "o1" {
		t.Fatalf("event = %+v", e)
	}
	if e.Detail != "" || e.Metadata["reason"] != verdict.Reason || e.Artifact != art.CacheKey() {
		t.Fatalf("detail/reason/artifact = %q / %v / %q", e.Detail, e.Metadata["reason"], e.Artifact)
	}
	for k, want := range map[string]any{
		"ecosystem": "npm", "name": "left-pad", "version": "1.3.0",
		"released_at": "2026-10-05T00:00:00Z", "available_at": "2026-10-12T00:00:00Z",
	} {
		if e.Metadata[k] != want {
			t.Errorf("metadata[%s] = %v, want %v", k, e.Metadata[k], want)
		}
	}

	// A retrying build is not recorded again, but every retry is refused.
	for range 3 {
		if rec := ageBlockRequest(t, deps, principal, art, verdict); rec.Code != http.StatusUnavailableForLegalReasons {
			t.Fatalf("retry answered %d", rec.Code)
		}
	}
	if len(store.events) != 1 {
		t.Fatalf("retries wrote %d events, want still 1", len(store.events))
	}

	// Someone else, or another version, is its own event.
	ageBlockRequest(t, deps, auth.Principal{TenantID: "t1", OrganizationID: "o1", UserID: "u2"}, art, verdict)
	other := art
	other.Version, other.Path = "1.4.0", "left-pad-1.4.0.tgz"
	ageBlockRequest(t, deps, principal, other, verdict)
	if len(store.events) != 3 {
		t.Fatalf("recorded %d events, want 3", len(store.events))
	}
}

func TestAgeBlock_UnknownTimeOmitsTheDates(t *testing.T) {
	saved := ageBlocks
	ageBlocks = newRepeatWindow(ageBlockAuditWindow, ageBlockAuditMax)
	t.Cleanup(func() { ageBlocks = saved })

	logger, store := newRecordingAudit()
	ageBlockRequest(t, Deps{Audit: logger}, auth.Principal{TenantID: "t1", UserID: "u1"},
		registry.Artifact{Ecosystem: "cargo", Name: "serde", Version: "1.0.5"},
		cache.AgeVerdict{Blocked: true, Reason: "release time unknown; policy requires 7 days"})
	if len(store.events) != 1 {
		t.Fatalf("recorded %d events", len(store.events))
	}
	md := store.events[0].Metadata
	if _, has := md["released_at"]; has {
		t.Fatal("an unknown release time must not be written as a date")
	}
	if _, has := md["available_at"]; has {
		t.Fatal("an unknown availability must not be written as a date")
	}
}

func TestAgeBlock_WithoutAnAuditLoggerStillRefuses(t *testing.T) {
	rec := ageBlockRequest(t, Deps{}, auth.Principal{TenantID: "t1", UserID: "u1"},
		registry.Artifact{Ecosystem: "npm", Name: "x"}, cache.AgeVerdict{Blocked: true, Reason: "too new"})
	if rec.Code != http.StatusUnavailableForLegalReasons {
		t.Fatalf("answered %d", rec.Code)
	}
}
