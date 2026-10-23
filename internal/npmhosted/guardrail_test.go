package npmhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// fakePrefixCache is a catalog.PrefixChecker over keys the test records.
type fakePrefixCache struct {
	mu   sync.Mutex
	keys []string
}

func (f *fakePrefixCache) HasPrefix(_ context.Context, _, prefix string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range f.keys {
		if strings.HasPrefix(k, prefix) {
			return true, nil
		}
	}
	return false, nil
}

// recordCachedTarball makes kurra's own cache records say the default mirror
// once fetched a tarball of name.
func (e *npmEnv) recordCachedTarball(t *testing.T, name string) {
	t.Helper()
	key := registries.MirrorPrefix(e.mirror) + "npm/" + name + "/" + name + "-1.0.0.tgz"
	if e.pgStore != nil {
		art := registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0", Path: name + "-1.0.0.tgz"}
		if err := catalogpg.New(e.database).RecordCache(t.Context(), e.tenantID, key, art, 1, "a", "b", "c"); err != nil {
			t.Fatal(err)
		}
		return
	}
	cache, ok := e.prober.Cache.(*fakePrefixCache)
	if !ok {
		cache = &fakePrefixCache{}
		e.prober.Cache = cache
	}
	cache.mu.Lock()
	cache.keys = append(cache.keys, key)
	cache.mu.Unlock()
}

func (u *fakeNpmUpstream) hitsFor(path string) int {
	n := 0
	for _, h := range u.requests() {
		if h.Path == path {
			n++
		}
	}
	return n
}

type publishResponse struct {
	OK       bool                   `json:"ok"`
	Warnings []reservations.Warning `json:"warnings"`
}

func decodePublish(t *testing.T, rec *httptest.ResponseRecorder) publishResponse {
	t.Helper()
	var res publishResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("publish response %q: %v", rec.Body.String(), err)
	}
	return res
}

// Publishing a name a mirror's upstream serves is refused with a 409 that
// names the mirror and the override needed; a name the upstream does not have
// goes through; a name already in the ever-hosted record is not probed again.
func TestGuardrail_PublishOfAPublicNameIsRefused(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		env.upstream.setPublic("requests", "@acme/widget")
		regID := env.hostedRegID()

		rec := publishTo(router, hostedSlug, "requests", "1.0.0", "kurra_test")
		if rec.Code != http.StatusConflict {
			t.Fatalf("public name: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		msg := errorBody(t, rec)
		for _, want := range []string{`"requests"`, mirrorSlug, string(rbac.PermissionRegistriesAdmin), "shadow_public_override"} {
			if !strings.Contains(msg, want) {
				t.Errorf("error %q does not mention %q", msg, want)
			}
		}
		if errorCode(t, rec) != api.CodeConflict {
			t.Errorf("code = %q, want conflict", errorCode(t, rec))
		}
		if hasPackage(t, env, regID, "requests") || everHostedHas(t, env, "requests") {
			t.Fatal("a refused publish left a package or a record")
		}
		hits := env.upstream.requests()
		if len(hits) != 1 || hits[0].Path != "/requests" || hits[0].Accept != "application/vnd.npm.install-v1+json" {
			t.Fatalf("probe requests = %+v, want one abbreviated GET /requests", hits)
		}

		// A scoped name is probed under its escaped form, and a scope
		// reservation does not exempt it.
		mustReserve(t, env, router, regID, "@acme")
		if rec := publishTo(router, hostedSlug, "@acme/widget", "1.0.0", "kurra_test"); rec.Code != http.StatusConflict {
			t.Fatalf("scoped public name: %d %s", rec.Code, rec.Body.String())
		}
		if env.upstream.hitsFor("/@acme%2fwidget") != 1 {
			t.Fatalf("scoped probe path: %+v", env.upstream.requests())
		}

		// A name the upstream does not have is published, then recorded and
		// never probed again, even once the upstream starts serving it.
		mustPublish(t, router, hostedSlug, "private-thing", "1.0.0")
		env.upstream.setPublic("private-thing")
		mustPublish(t, router, hostedSlug, "private-thing", "1.1.0")
		if n := env.upstream.hitsFor("/private-thing"); n != 1 {
			t.Fatalf("private-thing was probed %d times, want 1", n)
		}
	})
}

// When the upstream cannot be asked, kurra's own cache records for the mirror
// decide: a record refuses like a found name, no record fails open with an
// audited warning.
func TestGuardrail_UnreachableUpstreamFallsBackToCacheRecords(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		env.prober.Timeout = 150 * time.Millisecond

		// A packument the mirror fetched earlier.
		env.upstream.setPublic("lodash")
		if rec := doNpmRequest(router, http.MethodGet, "/npm/"+mirrorSlug+"/lodash", "kurra_test", nil); rec.Code != http.StatusOK {
			t.Fatalf("mirror packument: %d", rec.Code)
		}
		env.upstream.setStatus("lodash", http.StatusInternalServerError)
		rec := publishTo(router, hostedSlug, "lodash", "1.0.0", "kurra_test")
		if rec.Code != http.StatusConflict || !strings.Contains(errorBody(t, rec), "cache holds a record") {
			t.Fatalf("name with a cached packument: %d %s", rec.Code, rec.Body.String())
		}

		// A tarball the mirror cached earlier.
		env.recordCachedTarball(t, "chalk")
		env.upstream.setStatus("chalk", http.StatusServiceUnavailable)
		if rec := publishTo(router, hostedSlug, "chalk", "1.0.0", "kurra_test"); rec.Code != http.StatusConflict || !strings.Contains(errorBody(t, rec), "cache holds a record") {
			t.Fatalf("name with a cached tarball: %d %s", rec.Code, rec.Body.String())
		}
		if everHostedHas(t, env, "lodash") || everHostedHas(t, env, "chalk") {
			t.Fatal("a refused publish was recorded")
		}

		// No record, any failure: fail open with a warning. 500, 403, a
		// timeout and a throttled upstream are all "unreachable".
		for name, setup := range map[string]func(){
			"mystery-500":  func() { env.upstream.setStatus("mystery-500", http.StatusInternalServerError) },
			"mystery-403":  func() { env.upstream.setStatus("mystery-403", http.StatusForbidden) },
			"mystery-slow": func() { env.upstream.setDelay("mystery-slow", 5*time.Second) },
		} {
			setup()
			started := time.Now()
			rec := publishTo(router, hostedSlug, name, "1.0.0", "kurra_test")
			if rec.Code != http.StatusCreated {
				t.Fatalf("%s: status = %d, body = %s", name, rec.Code, rec.Body.String())
			}
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Fatalf("%s: the publish waited %v for the upstream", name, elapsed)
			}
			res := decodePublish(t, rec)
			if len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnProbeUnavailable || res.Warnings[0].Name != name ||
				len(res.Warnings[0].MirrorRegistryIDs) != 1 || res.Warnings[0].MirrorRegistryIDs[0] != env.mirrorRegID {
				t.Fatalf("%s: warnings = %+v", name, res.Warnings)
			}
			if !everHostedHas(t, env, name) {
				t.Fatalf("%s: a publish that failed open must still be recorded", name)
			}
			var found bool
			for _, ev := range env.auditEvents(audit.ActionGuardrailProbeUnavailable) {
				found = found || (strings.Contains(ev.Detail, `name="`+name+`"`) && strings.Contains(ev.Detail, env.mirrorRegID))
			}
			if !found {
				t.Fatalf("%s: no audit warning naming the name and the failed upstream: %+v", name, env.auditEvents(audit.ActionGuardrailProbeUnavailable))
			}
		}
	})
}

// A throttling upstream opens the backoff window: the next probe does not go
// out at all, and fails open.
func TestGuardrail_ThrottledUpstreamIsNotProbedAgain(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	env.upstream.setStatus("first", http.StatusTooManyRequests)

	if rec := publishTo(router, hostedSlug, "first", "1.0.0", "kurra_test"); rec.Code != http.StatusCreated {
		t.Fatalf("first: %d", rec.Code)
	}
	before := len(env.upstream.requests())
	rec := publishTo(router, hostedSlug, "second", "1.0.0", "kurra_test")
	if rec.Code != http.StatusCreated || len(decodePublish(t, rec).Warnings) != 1 {
		t.Fatalf("second: %d %s", rec.Code, rec.Body.String())
	}
	if after := len(env.upstream.requests()); after != before {
		t.Fatalf("the upstream was contacted %d more time(s) inside its backoff window", after-before)
	}
}

// An administrator's override lets a public name through; the override says
// who set it and when, is audited, is per tenant and name, and can be
// removed.
func TestGuardrail_OverrideLetsAPublicNameThrough(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		env.upstream.setPublic("requests", "numpy")
		override := func(token string) *httptest.ResponseRecorder {
			return env.apiCall(router, http.MethodPut, "/shadow-overrides", token, map[string]string{"ecosystem": "npm", "name": "Requests"})
		}

		if rec := publishTo(router, hostedSlug, "requests", "1.0.0", "kurra_test"); rec.Code != http.StatusConflict {
			t.Fatalf("before the override: %d", rec.Code)
		}
		// Only registries:admin may set it.
		for _, token := range []string{"kurra_test", tokenReadOnly, tokenUnpublish} {
			if rec := override(token); rec.Code != http.StatusForbidden {
				t.Fatalf("override with %s: %d, want 403", token, rec.Code)
			}
		}
		rec := override(tokenAdmin)
		var o reservations.Override
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &o) != nil || o.Name != "requests" || o.OverrideBy != "user-admin" || o.OverrideAt.IsZero() {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		events := env.auditEvents(audit.ActionShadowOverrideSet)
		if len(events) != 1 || events[0].Actor != "user-admin" || !strings.Contains(events[0].Detail, `name="requests"`) {
			t.Fatalf("override audit = %+v", events)
		}

		probes := env.upstream.hitsFor("/requests")
		mustPublish(t, router, hostedSlug, "requests", "1.0.0")
		if env.upstream.hitsFor("/requests") != probes {
			t.Fatal("a name with an override was probed")
		}
		// The override is per name.
		if rec := publishTo(router, hostedSlug, "numpy", "1.0.0", "kurra_test"); rec.Code != http.StatusConflict {
			t.Fatalf("another public name: %d", rec.Code)
		}

		// Listing and removing it; the override is audited.
		list := env.apiCall(router, http.MethodGet, "/shadow-overrides?ecosystem=npm", tokenAdmin, nil)
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"requests"`) {
			t.Fatalf("list: %d %s", list.Code, list.Body.String())
		}
		if rec := env.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=npm&name=requests", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("remove: %d", rec.Code)
		}
		if rec := env.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=npm&name=requests", tokenAdmin, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("second remove: %d", rec.Code)
		}
		if len(env.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
			t.Fatal("the removal was not audited")
		}
		// Removal is allowed in a license lapse.
		env.ent.licensed = false
		if rec := env.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=npm&name=numpy", tokenAdmin, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("remove in a lapse: %d, want 404 (nothing to remove), not 403", rec.Code)
		}
	})
}

// Reservations: scopes and globs only warn; an exact public name is refused
// unless the request carries the override, which is then recorded and covers
// later publishes.
func TestGuardrail_ReservationsWarnOrRefuse(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		regID := env.hostedRegID()
		env.upstream.setPublic("left-pad", "express")
		env.upstream.setStatus("flaky", http.StatusInternalServerError)

		type result struct {
			Pattern  string                 `json:"pattern"`
			Warnings []reservations.Warning `json:"warnings"`
		}
		reserve := func(pattern string, extra map[string]any) (int, result) {
			rec := env.reserveOn(router, regID, pattern, extra)
			var res result
			_ = json.Unmarshal(rec.Body.Bytes(), &res)
			return rec.Code, res
		}

		// Scope and glob: a warning, no refusal, even for a public prefix.
		for _, pattern := range []string{"@acme", "acme-*"} {
			code, res := reserve(pattern, nil)
			if code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnPublicPrefix || res.Warnings[0].Name != pattern {
				t.Fatalf("reserve %q: %d %+v", pattern, code, res)
			}
		}
		if n := len(env.auditEvents(audit.ActionGuardrailPublicPrefix)); n != 2 {
			t.Fatalf("prefix warnings audited = %d, want 2", n)
		}

		// An exact public name is refused.
		rec := env.reserveOn(router, regID, "left-pad", nil)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), mirrorSlug) || !strings.Contains(rec.Body.String(), string(rbac.PermissionRegistriesAdmin)) {
			t.Fatalf("exact public name: %d %s", rec.Code, rec.Body.String())
		}
		// An unknown name goes through without a warning; one the probe
		// could not check goes through with one.
		if code, res := reserve("brand-new", nil); code != http.StatusCreated || len(res.Warnings) != 0 {
			t.Fatalf("brand-new: %d %+v", code, res)
		}
		if code, res := reserve("flaky", nil); code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnProbeUnavailable {
			t.Fatalf("flaky: %d %+v", code, res)
		}

		// The override flag applies to one exact name.
		if code, _ := reserve("other-*", map[string]any{"shadow_public_override": true}); code != http.StatusUnprocessableEntity {
			t.Fatalf("override on a glob: %d, want 422", code)
		}
		if code, _ := reserve("left-pad", map[string]any{"shadow_public_override": true}); code != http.StatusCreated {
			t.Fatalf("override with a reservation: %d", code)
		}
		if ov, ok, _ := env.overrides.Get(t.Context(), env.tenant(), ecosystem.NPM, "left-pad"); !ok || ov.OverrideBy != "user-admin" {
			t.Fatalf("override not recorded: %+v %v", ov, ok)
		}
		if len(env.auditEvents(audit.ActionShadowOverrideSet)) != 1 {
			t.Fatal("the override was not audited")
		}

		// It covers later publishes of the name under strict mode.
		env.setStrict(t, regID, true)
		mustPublish(t, router, hostedSlug, "left-pad", "1.0.0")
		// A reserved public name without an override is still refused at
		// publish.
		env.setStrict(t, regID, false)
		if rec := publishTo(router, hostedSlug, "express", "1.0.0", "kurra_test"); rec.Code != http.StatusConflict {
			t.Fatalf("express: %d", rec.Code)
		}
	})
}
