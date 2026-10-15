package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
)

func eventsOf(store *recordingAuditStore, action string) []audit.Event {
	var out []audit.Event
	for _, e := range store.events {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

// A token turned away from a registry is recorded, once a minute per token and registry.
func TestRegistryDenial_IsAuditedAndSampled(t *testing.T) {
	logger, store := newRecordingAudit()
	e := newResolutionEnv(t)
	a := e.create(t, "t1", registries.NPM, "a")
	b := e.create(t, "t1", registries.NPM, "b")
	tokens := newFakeTokenStore()
	p := limitedTo([]rbac.Permission{rbac.PermissionNPMPull}, a.ID)
	p.TokenID = "tok-" + t.Name()
	tokens.tokens["tok-a"] = p
	engine := gin.New()
	engine.Use(WithAuditLogger(logger))
	g := engine.Group("/npm/:slug", withNpmAuth(tokens, testPermissionResolver()), ResolveRegistry(e.resolver, registries.NPM, "slug"))
	g.GET("/*path", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	if rec := e.request(engine, http.MethodGet, "/npm/a/x", "tok-a"); rec.Code != http.StatusOK {
		t.Fatalf("the chosen registry: status = %d", rec.Code)
	}
	if got := len(eventsOf(store, audit.ActionTokenRegistryDenied)); got != 0 {
		t.Fatalf("an allowed request recorded %d denial events", got)
	}

	for i := 0; i < 5; i++ {
		if rec := e.request(engine, http.MethodGet, "/npm/b/x", "tok-a"); rec.Code != http.StatusForbidden {
			t.Fatalf("registry %s: status = %d, want 403", b.ID, rec.Code)
		}
	}
	events := eventsOf(store, audit.ActionTokenRegistryDenied)
	if len(events) != 1 {
		t.Fatalf("5 refused requests recorded %d events, want 1", len(events))
	}
	got := events[0]
	if got.TenantID != "t1" || got.Actor != "u1" {
		t.Errorf("event = %+v, want tenant t1 and actor u1", got)
	}
	if got.Metadata["registry_id"] != b.ID || got.Metadata["token_id"] != p.TokenID {
		t.Errorf("metadata = %v, want the registry and the token", got.Metadata)
	}
	if !strings.Contains(got.Detail, b.ID) {
		t.Errorf("detail = %q, want it to name the registry", got.Detail)
	}
}

func TestDenialSampler(t *testing.T) {
	s := &denialSampler{seen: map[string]time.Time{}}
	now := time.Now()
	if !s.allow("k", now) {
		t.Fatal("the first refusal must be recorded")
	}
	if s.allow("k", now.Add(denialWindow-time.Second)) {
		t.Fatal("a repeat inside the window must not be recorded")
	}
	if !s.allow("other", now) {
		t.Fatal("a different key is independent")
	}
	if !s.allow("k", now.Add(denialWindow)) {
		t.Fatal("after the window the refusal is recorded again")
	}
}

// With no audit logger on the request nothing is recorded and the key stays free for one that has it.
func TestRegistryDenial_WithoutALoggerDoesNotConsumeTheWindow(t *testing.T) {
	logger, store := newRecordingAudit()
	e := newResolutionEnv(t)
	a := e.create(t, "t1", registries.NPM, "a")
	e.create(t, "t1", registries.NPM, "b")
	tokens := newFakeTokenStore()
	p := limitedTo([]rbac.Permission{rbac.PermissionNPMPull}, a.ID)
	p.TokenID = "tok-" + t.Name()
	tokens.tokens["tok-a"] = p
	build := func(withLogger bool) http.Handler {
		engine := gin.New()
		if withLogger {
			engine.Use(WithAuditLogger(logger))
		}
		g := engine.Group("/npm/:slug", withNpmAuth(tokens, testPermissionResolver()), ResolveRegistry(e.resolver, registries.NPM, "slug"))
		g.GET("/*path", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
		return engine
	}
	e.request(build(false), http.MethodGet, "/npm/b/x", "tok-a")
	e.request(build(true), http.MethodGet, "/npm/b/x", "tok-a")
	if got := len(eventsOf(store, audit.ActionTokenRegistryDenied)); got != 1 {
		t.Fatalf("recorded %d events, want 1", got)
	}
}

func TestTokenCreateRefusal_IsAudited(t *testing.T) {
	post := func(t *testing.T, caller auth.Principal, body map[string]any) (*recordingAuditStore, *httptest.ResponseRecorder) {
		t.Helper()
		logger, store := newRecordingAudit()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		body["name"] = "n"
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(principalContextKey, caller)
		c.Set(auditLoggerContextKey, logger)
		createMyTokenHandler(Deps{Tokens: &fakeMyTokenStore{}, Audit: logger, Registries: tokenRegistryStore{owned: map[string]string{regA: "t1"}}})(c)
		return store, rec
	}

	t.Run("a permission the caller does not hold", func(t *testing.T) {
		store, rec := post(t, memberCaller(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull, rbac.PermissionOCIPublish)})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		events := eventsOf(store, audit.ActionTokenCreateRefused)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "reason=permissions_not_held") || !strings.Contains(events[0].Detail, string(rbac.PermissionOCIPublish)) {
			t.Fatalf("events = %+v, want one naming the reason and %s", events, rbac.PermissionOCIPublish)
		}
		if strings.Contains(events[0].Detail, string(rbac.PermissionNPMPull)) {
			t.Errorf("detail %q names a permission that was held", events[0].Detail)
		}
	})

	t.Run("a bearer token without the tokens write permission", func(t *testing.T) {
		caller := memberCaller()
		caller.TokenID = "tok-parent"
		caller.Permissions = keys(rbac.PermissionNPMPull, rbac.PermissionTokensSelf)
		store, rec := post(t, caller, map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull)})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		events := eventsOf(store, audit.ActionTokenCreateRefused)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "reason=tokens_write_required") {
			t.Fatalf("events = %+v, want one with reason tokens_write_required", events)
		}
		if events[0].Metadata["token_id"] != "tok-parent" {
			t.Errorf("metadata = %v, want the calling token", events[0].Metadata)
		}
	})

	t.Run("a registry outside the caller's own", func(t *testing.T) {
		caller := memberCaller()
		caller.TokenID = "tok-parent"
		caller.RegistryScope = auth.RegistryScopeSelected
		caller.RegistryIDs = idSet(regB)
		caller.Permissions = keys(rbac.PermissionNPMPull, rbac.PermissionTokensSelf, rbac.PermissionTokensWrite)
		store, rec := post(t, caller, map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_ids": []string{regA}})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		events := eventsOf(store, audit.ActionTokenCreateRefused)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "reason=registry_not_held") {
			t.Fatalf("events = %+v, want one with reason registry_not_held", events)
		}
	})

	t.Run("a created token records no refusal", func(t *testing.T) {
		store, rec := post(t, memberCaller(), map[string]any{"permissions": rbactest.Keys(rbac.PermissionNPMPull)})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201", rec.Code)
		}
		if got := len(eventsOf(store, audit.ActionTokenCreateRefused)); got != 0 {
			t.Fatalf("a successful create recorded %d refusal events", got)
		}
	})
}
