package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// npmRoutesRouter is npmSecurityTestDeps with tokens for each role of
// tenant t1 and one for tenant t2.
func npmRoutesRouter(t *testing.T, settings map[string]any, baseURL string) http.Handler {
	t.Helper()
	deps := npmSecurityTestDeps(settings)
	tokens := newFakeTokenStore()
	for _, role := range []tenancy.Role{tenancy.RoleAdmin, tenancy.RoleMember, tenancy.RoleReadOnly} {
		tokens.tokens["tok-"+string(role)] = auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: role, RoleID: string(role), UserID: "u-" + string(role)}
	}
	tokens.tokens["tok-other"] = auth.Principal{TenantID: "t2", OrganizationID: "o2", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), UserID: "u-other"}
	deps.Tokens = tokens
	deps.PermissionResolver = NewPermissionResolver(rbactest.NewStore(), nil)
	deps.BaseURL = baseURL
	return NewRouter(deps)
}

func npmErrorBody(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not the npm {\"error\": string} shape: %q (%v)", rec.Body.String(), err)
	}
	return body.Error
}

func TestNpmRoutes_UnknownSlugIs404InNpmShape(t *testing.T) {
	router := npmRoutesRouter(t, nil, "")
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		rec := doNpmRequest(router, method, "/npm/nope/left-pad", "tok-admin", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", method, rec.Code)
		}
		if npmErrorBody(t, rec) == "" {
			t.Fatalf("%s: empty error message", method)
		}
	}
	rec := doNpmRequest(router, http.MethodPost, "/npm/nope/-/npm/v1/security/advisories/bulk", "tok-admin", []byte(`{}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("audit: status = %d, want 404", rec.Code)
	}
}

func TestNpmRoutes_UnprefixedPathIsGone(t *testing.T) {
	router := npmRoutesRouter(t, nil, "")
	// With no registry segment, "left-pad" is read as the slug, which names
	// no registry, so an old-style tarball URL reaches nothing.
	rec := doNpmRequest(router, http.MethodGet, "/npm/left-pad/-/left-pad-1.0.0.tgz", "tok-admin", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestNpmRoutes_SlugOfAnotherTenantIs404(t *testing.T) {
	router := npmRoutesRouter(t, nil, "")
	rec := doNpmRequest(router, http.MethodGet, "/npm/"+npmTestMirror+"/left-pad", "tok-other", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for a slug that exists only in tenant t1", rec.Code)
	}
}

func TestNpmRoutes_MissingTokenIs401BeforeSlugLookup(t *testing.T) {
	router := npmRoutesRouter(t, nil, "")
	req := httptest.NewRequest(http.MethodGet, "/npm/nope/left-pad", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// Writes need npm:publish on every registry; a mirror cannot be published to
// whoever asks.
func TestNpmRoutes_WritePermissionAndMirrorRefusal(t *testing.T) {
	router := npmRoutesRouter(t, nil, "")
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		rec := doNpmRequest(router, method, "/npm/"+npmTestMirror+"/left-pad", "tok-read_only", []byte(`{}`))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s as read_only: status = %d, want 403", method, rec.Code)
		}
		if npmErrorBody(t, rec) == "" {
			t.Fatalf("%s as read_only: empty error message", method)
		}
		rec = doNpmRequest(router, method, "/npm/"+npmTestMirror+"/left-pad", "tok-member", []byte(`{}`))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s to a mirror as member: status = %d, want 405", method, rec.Code)
		}
		if !strings.Contains(npmErrorBody(t, rec), "mirror") {
			t.Fatalf("%s to a mirror: error does not say why: %s", method, rec.Body.String())
		}
	}
}

// npm audit POSTs but only reads, so a read-only token may run it.
func TestNpmRoutes_AuditNeedsOnlyReadAccess(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()
	router := npmRoutesRouter(t, map[string]any{npmUpstreamSettingsKey: upstream.URL}, "")

	rec := doNpmRequest(router, http.MethodPost, "/npm/"+npmTestMirror+"/-/npm/v1/security/advisories/bulk", "tok-read_only", []byte(`{"lodash":["4.17.4"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("audit as read_only: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// A hosted registry with no hosted handler wired serves nothing, and never
// falls through to the mirror.
func TestNpmRoutes_HostedRegistryNeverFallsThroughToMirror(t *testing.T) {
	var upstreamHits int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		_, _ = w.Write([]byte(`{"name":"left-pad","versions":{}}`))
	}))
	defer upstream.Close()
	router := npmRoutesRouter(t, map[string]any{npmUpstreamSettingsKey: upstream.URL}, "")

	for _, path := range []string{
		"/npm/" + npmTestHosted + "/left-pad",
		"/npm/" + npmTestHosted + "/left-pad/-/left-pad-1.0.0.tgz",
		"/npm/" + npmTestHosted + "/-/package/left-pad/dist-tags",
	} {
		rec := doNpmRequest(router, http.MethodGet, path, "tok-admin", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if upstreamHits != 0 {
		t.Fatalf("hosted registry reached the upstream %d times", upstreamHits)
	}
}

// Generated tarball URLs use the configured public base URL, not the
// request's Host header.
func TestNpmRoutes_MirrorTarballURLUsesConfiguredBaseURL(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		doc := map[string]any{"name": "left-pad", "versions": map[string]any{"1.0.0": map[string]any{
			"dist": map[string]any{"tarball": "http://" + r.Host + "/left-pad/-/left-pad-1.0.0.tgz"},
		}}}
		_ = json.NewEncoder(w).Encode(doc)
	}))
	defer upstream.Close()
	router := npmRoutesRouter(t, map[string]any{npmUpstreamSettingsKey: upstream.URL}, "https://kurra.example.com/")

	req := httptest.NewRequest(http.MethodGet, "/npm/"+npmTestMirror+"/left-pad", nil)
	req.Host = "evil.example"
	req.Header.Set("Authorization", "Bearer tok-admin")
	req.Header.Set("X-Forwarded-Proto", "http")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	tarball := doc["versions"].(map[string]any)["1.0.0"].(map[string]any)["dist"].(map[string]any)["tarball"].(string)
	if want := "https://kurra.example.com/npm/" + npmTestMirror + "/left-pad/-/left-pad-1.0.0.tgz"; tarball != want {
		t.Fatalf("tarball = %q, want %q", tarball, want)
	}
}
