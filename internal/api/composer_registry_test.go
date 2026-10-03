package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// A mirror that references an upstream credential which cannot be resolved
// fails closed: the request is a 502 and nothing reaches the upstream.
func TestComposerMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"metadata-url":"/p2/%package%.json"}`))
	}))
	defer upstream.Close()

	// The gateway of the test deps has no upstream credential store.
	router := NewRouter(composerTestDeps(upstream.URL, "11111111-1111-4111-8111-111111111111", nil))
	for _, path := range []string{"/composer/packagist/packages.json", "/composer/packagist/p2/psr/log.json"} {
		rec := doComposerRequest(router, http.MethodGet, path, nil)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("%s: status = %d, want 502; body = %s", path, rec.Code, rec.Body.String())
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("%d upstream requests despite an unresolvable credential", got)
	}
}

// The advisory API only reads, so a read-only member may use it on a mirror;
// a hosted registry advertises no advisory API, so a POST to it is a refused
// write.
func TestComposerAdvisories_ReadOnlyMemberMayPost(t *testing.T) {
	up := newFakePackagist(t)
	deps := composerTestDeps(up.srv.URL, "", fakeHostedComposerPublish{})
	deps.Tokens = &fakeOCITokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RoleReadOnly, RoleID: string(tenancy.RoleReadOnly)},
	}
	deps.PermissionResolver = NewPermissionResolver(rbactest.NewStore(), nil)
	router := NewRouter(deps)

	form := url.Values{"packages[]": {"psr/log"}}
	rec := doComposerRequest(router, http.MethodPost, "/composer/packagist/api/security-advisories/", form)
	if rec.Code != http.StatusOK {
		t.Fatalf("read-only POST to the mirror's advisory API: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doComposerRequest(router, http.MethodPost, "/composer/hosted/api/security-advisories/", form)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST to a hosted registry: status = %d, want 405", rec.Code)
	}
}

// Without a hosted implementation a hosted registry is a 404 and never a
// mirror, and the unprefixed routes do not exist.
func TestComposerRouting_HostedWithoutImplementationAndUnprefixed(t *testing.T) {
	up := newFakePackagist(t)
	router := composerAdvisoryTestRouter(up.srv.URL, nil)

	for _, path := range []string{
		"/composer/hosted/packages.json",
		"/composer/hosted/p2/psr/log.json",
		"/composer/unknown/packages.json",
		"/composer/packages.json",
		"/composer/p2/psr/log.json",
		"/composer/hosted",
	} {
		if rec := doComposerRequest(router, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", path, rec.Code)
		}
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if up.calls != 0 {
		t.Fatalf("%d advisory requests reached the upstream", up.calls)
	}
}
