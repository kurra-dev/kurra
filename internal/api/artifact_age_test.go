package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// ageExplainTestChecker is an AgeChecker that can also explain, returning ex.
type ageExplainTestChecker struct {
	ex  cache.AgeExplanation
	err error
}

func (ageExplainTestChecker) CheckAge(context.Context, auth.Principal, registry.Artifact, cache.ReleaseTimer) (cache.AgeVerdict, error) {
	return cache.AgeVerdict{}, nil
}

func (c ageExplainTestChecker) ExplainAge(context.Context, auth.Principal, registry.Artifact, cache.ReleaseTimer) (cache.AgeExplanation, error) {
	return c.ex, c.err
}

type detailAgeEnv struct {
	deps       Deps
	store      *fakeRegistryStore
	packuments atomic.Int32
	reg        registries.Registry
	rec        catalog.Record
}

// newDetailAgeEnv has one npm mirror whose upstream publishes lodash 4.17.21
// on 2021-02-20, and the cached record for its tarball.
func newDetailAgeEnv(t *testing.T) *detailAgeEnv {
	t.Helper()
	env := &detailAgeEnv{store: newFakeRegistryStore()}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lodash" {
			http.NotFound(w, r)
			return
		}
		env.packuments.Add(1)
		fmt.Fprint(w, `{"name":"lodash","time":{"created":"2012-04-23T16:37:11.912Z","4.17.21":"2021-02-20T15:42:16.891Z"}}`)
	}))
	t.Cleanup(up.Close)

	reg, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: "npm-age", DisplayName: "npm", UpstreamURL: up.URL})
	if err != nil {
		t.Fatal(err)
	}
	env.reg = reg
	env.rec = catalog.Record{Ecosystem: "npm", Name: "lodash", Version: "4.17.21", Path: "lodash-4.17.21.tgz", UpstreamID: reg.ID}

	mgr := registry.NewManager()
	env.deps = Deps{Registry: mgr, Registries: env.store, Gateway: cache.New(mgr, storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(0, 0))}
	return env
}

func (e *detailAgeEnv) run(withPolicy bool) (*releaseAgeStatus, time.Time) {
	return releaseAgeForDetail(context.Background(), e.deps, auth.Principal{TenantID: "t1", OrganizationID: "o1"}, "t1", e.rec, withPolicy)
}

var detailAgeReleased = time.Date(2021, 2, 20, 15, 42, 16, 891000000, time.UTC)

func TestReleaseAgeForDetail_PublishedDateNeedsNoLicence(t *testing.T) {
	env := newDetailAgeEnv(t)
	status, at := env.run(false)
	if status != nil {
		t.Fatalf("a caller without governance:read must not get the policy row: %+v", status)
	}
	if !at.Equal(detailAgeReleased) {
		t.Fatalf("released_at = %v, want %v", at, detailAgeReleased)
	}
}

func TestReleaseAgeForDetail_OSSBuildReportsTheRowAsLocked(t *testing.T) {
	env := newDetailAgeEnv(t)
	status, at := env.run(true)
	if status == nil || status.State != "locked" {
		t.Fatalf("status = %+v, want locked", status)
	}
	if !at.Equal(detailAgeReleased) {
		t.Fatalf("a locked org still sees the date: %v", at)
	}
}

func TestReleaseAgeForDetail_PolicyStatusAndTimeFromTheChecker(t *testing.T) {
	env := newDetailAgeEnv(t)
	available := time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)
	env.deps.Gateway.Age = ageExplainTestChecker{ex: cache.AgeExplanation{
		State: cache.AgeBlocked, Blocked: true, Reason: "released 2 days ago; policy requires 7 days",
		PolicyAge: 7 * 24 * time.Hour, ReleasedAt: detailAgeReleased, AvailableAt: available,
	}}
	status, at := env.run(true)
	if status == nil || status.State != "blocked" || !status.Blocked || status.PolicyDays == nil || *status.PolicyDays != 7 {
		t.Fatalf("status = %+v", status)
	}
	if status.AvailableAt == nil || !status.AvailableAt.Equal(available) {
		t.Fatalf("available_at = %v", status.AvailableAt)
	}
	if !at.Equal(detailAgeReleased) {
		t.Fatalf("released_at = %v", at)
	}
	if n := env.packuments.Load(); n != 0 {
		t.Fatalf("the checker already knew the time; upstream was read %d times", n)
	}
}

func TestReleaseAgeForDetail_AllowedHasNoAvailableDate(t *testing.T) {
	env := newDetailAgeEnv(t)
	env.deps.Gateway.Age = ageExplainTestChecker{ex: cache.AgeExplanation{
		State: cache.AgeAllowed, Reason: "released 1900 days ago; policy requires 7 days", PolicyAge: 7 * 24 * time.Hour,
		ReleasedAt: detailAgeReleased, AvailableAt: detailAgeReleased.Add(7 * 24 * time.Hour),
	}}
	status, _ := env.run(true)
	if status.State != "allowed" || status.AvailableAt != nil {
		t.Fatalf("status = %+v; an allowed version has no date it becomes available", status)
	}
}

func TestReleaseAgeForDetail_NoPolicyStillShowsTheDate(t *testing.T) {
	env := newDetailAgeEnv(t)
	env.deps.Gateway.Age = ageExplainTestChecker{ex: cache.AgeExplanation{State: cache.AgeNoPolicy}}
	status, at := env.run(true)
	if status.State != "no_policy" || status.PolicyDays != nil {
		t.Fatalf("status = %+v", status)
	}
	if !at.Equal(detailAgeReleased) {
		t.Fatalf("the date is read when the checker did not: %v", at)
	}
}

func TestReleaseAgeForDetail_ACheckerErrorIsAnErrorRowNotAFailedPage(t *testing.T) {
	env := newDetailAgeEnv(t)
	env.deps.Gateway.Age = ageExplainTestChecker{err: fmt.Errorf("settings down")}
	status, at := env.run(true)
	if status == nil || status.State != "error" {
		t.Fatalf("status = %+v", status)
	}
	if !at.Equal(detailAgeReleased) {
		t.Fatalf("the date does not depend on the policy check: %v", at)
	}
}

func TestReleaseAgeForDetail_NotAMirrorOrNotCovered(t *testing.T) {
	env := newDetailAgeEnv(t)

	hosted, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: "npm-hosted", DisplayName: "hosted"})
	if err != nil {
		t.Fatal(err)
	}
	env.rec.UpstreamID = hosted.ID
	if status, at := env.run(true); status != nil || !at.IsZero() {
		t.Fatalf("a hosted package has nothing to say: %+v %v", status, at)
	}

	env.rec.UpstreamID = "removed-registry"
	if status, at := env.run(true); status != nil || !at.IsZero() {
		t.Fatalf("a since-removed mirror has nothing to say: %+v %v", status, at)
	}

	// A row that names no mirror is not the ecosystem's public registry's:
	// asking it would send the package name to a third party.
	env.rec.UpstreamID, env.rec.RegistryID = "", ""
	if _, _, mirror := releaseTarget(context.Background(), env.deps, "t1", env.rec); mirror {
		t.Fatal("a row naming no mirror resolved to one")
	}
	if status, at := env.run(true); status != nil || !at.IsZero() {
		t.Fatalf("a row naming no mirror has nothing to say: %+v %v", status, at)
	}
	if n := env.packuments.Load(); n != 0 {
		t.Fatalf("a row naming no mirror still reached an upstream (%d requests)", n)
	}

	docker, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Docker, Kind: registries.KindMirror, Slug: "docker-age", DisplayName: "docker", UpstreamURL: "https://registry-1.docker.io"})
	if err != nil {
		t.Fatal(err)
	}
	env.rec = catalog.Record{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/sha256:abc", UpstreamID: docker.ID}
	status, at := env.run(true)
	if status == nil || status.State != "not_applicable" || !at.IsZero() {
		t.Fatalf("an ecosystem with no publish time is not applicable: %+v %v", status, at)
	}
	if status, _ := env.run(false); status != nil {
		t.Fatalf("without governance:read there is no row: %+v", status)
	}
}

func TestReleaseAgeForDetail_AnUpstreamThatCannotAnswerLeavesNoDate(t *testing.T) {
	env := newDetailAgeEnv(t)
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	t.Cleanup(down.Close)
	reg, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: "npm-down", DisplayName: "down", UpstreamURL: down.URL})
	if err != nil {
		t.Fatal(err)
	}
	env.rec.UpstreamID = reg.ID
	status, at := env.run(false)
	if status != nil || !at.IsZero() {
		t.Fatalf("a failing upstream must leave the page without a date: %+v %v", status, at)
	}
}

func TestExplanationStatus_Shape(t *testing.T) {
	s := explanationStatus(cache.AgeExplanation{State: cache.AgeUnknown, Blocked: true, Reason: "r", PolicyAge: 36 * time.Hour, AvailableAt: time.Now()})
	if s.State != "unknown" || !s.Blocked || s.PolicyDays == nil || *s.PolicyDays != 1.5 {
		t.Fatalf("got %+v", s)
	}
	if s.AvailableAt != nil {
		t.Fatal("only a blocked version has an available date")
	}
}
