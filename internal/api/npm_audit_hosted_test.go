package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/registries"
)

// fakeHostedNpmPublish is an NpmHosted whose only behavior is
// HostedNames: names in hosted are the tenant's own packages.
type fakeHostedNpmPublish struct {
	NpmAdmin // unused: the admin side is exercised in registry_npm_test.go
	hosted   map[string]bool
	err      error
}

func (fakeHostedNpmPublish) ServeTarball(*gin.Context, registries.Registry, string, string) {}
func (fakeHostedNpmPublish) ServeMetadata(*gin.Context, registries.Registry, string)        {}
func (fakeHostedNpmPublish) ServeDistTagsList(*gin.Context, registries.Registry, string)    {}
func (fakeHostedNpmPublish) ServePing(*gin.Context)                                         {}
func (fakeHostedNpmPublish) ServeVisibility(*gin.Context, registries.Registry, string)      {}
func (fakeHostedNpmPublish) HandlePublish(*gin.Context)                                     {}
func (fakeHostedNpmPublish) HandleDelete(*gin.Context)                                      {}
func (fakeHostedNpmPublish) HandlePost(*gin.Context)                                        {}
func (fakeHostedNpmPublish) HandleUserLookup(*gin.Context)                                  {}

func (f fakeHostedNpmPublish) HostedNames(_ context.Context, _ string, names []string) (map[string]bool, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make(map[string]bool)
	for _, n := range names {
		if f.hosted[n] {
			out[n] = true
		}
	}
	return out, nil
}

// upstreamBodies records every body a fake upstream receives.
type upstreamBodies struct {
	mu     sync.Mutex
	bodies []string
}

func (u *upstreamBodies) server(t *testing.T, resp string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.bodies = append(u.bodies, string(b))
		u.mu.Unlock()
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (u *upstreamBodies) all() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return strings.Join(u.bodies, "\n")
}

// TestNpmSecurity_HostedNamesNeverLeaveKurra pins that npm audit
// sends every name in the tree to the audit registry, so a tenant's own
// hosted package names must be stripped before any upstream call.
func TestNpmSecurity_HostedNamesNeverLeaveKurra(t *testing.T) {
	hosted := fakeHostedNpmPublish{hosted: map[string]bool{"@acme/secret": true, "acme-internal": true}}

	t.Run("live bulk", func(t *testing.T) {
		var up upstreamBodies
		srv := up.server(t, `{"lodash":[{"id":1,"severity":"low"}]}`)
		deps := npmSecurityTestDeps(srv.URL)
		deps.NpmHosted = hosted

		rec := doNpmRequest(NewRouter(deps), http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "kurra_test",
			[]byte(`{"lodash":["4.17.4"],"@acme/secret":["1.0.0"],"acme-internal":["2.0.0"]}`))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		got := up.all()
		if strings.Contains(got, "acme") {
			t.Fatalf("hosted names reached the upstream: %s", got)
		}
		if !strings.Contains(got, "lodash") {
			t.Fatalf("public name missing from upstream body: %s", got)
		}
	})

	t.Run("live quick", func(t *testing.T) {
		var up upstreamBodies
		srv := up.server(t, `{"actions":[],"advisories":{},"muted":[],"metadata":{}}`)
		deps := npmSecurityTestDeps(srv.URL)
		deps.NpmHosted = hosted

		body := `{"name":"app","version":"1.0.0","requires":{"lodash":"^4","@acme/secret":"^1"},` +
			`"dependencies":{"lodash":{"version":"4.17.4"},` +
			`"@acme/secret":{"version":"1.0.0","requires":{"minimist":"1.2.0"},"dependencies":{"minimist":{"version":"1.2.0"}}}}}`
		rec := doNpmRequest(NewRouter(deps), http.MethodPost, "/npm/npmjs/-/npm/v1/security/audits/quick", "kurra_test", []byte(body))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		got := up.all()
		if strings.Contains(got, "acme") {
			t.Fatalf("hosted names reached the upstream: %s", got)
		}
		// A hosted package's public dependencies are still audited.
		if !strings.Contains(got, `"minimist":{"version":"1.2.0"}`) || !strings.Contains(got, "lodash") {
			t.Fatalf("public dependencies missing from upstream body: %s", got)
		}
	})

	t.Run("cached bulk", func(t *testing.T) {
		store := newRecordingAdvisoryStore()
		var fetched []advisory.NameVersion
		fetch := func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
			fetched = append(fetched, pairs...)
			return map[advisory.NameVersion]json.RawMessage{}, nil
		}
		deps := npmAdvisoryTestDeps(store, fetch, "")
		deps.NpmHosted = hosted

		rec := doNpmRequest(NewRouter(deps), http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "kurra_test",
			[]byte(`{"lodash":["4.17.4"],"@acme/secret":["1.0.0"]}`))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		for _, p := range fetched {
			if strings.Contains(p.Name, "acme") {
				t.Fatalf("hosted name sent to the advisory fetch: %v", fetched)
			}
		}
		if len(fetched) != 1 {
			t.Fatalf("fetched = %v, want only lodash", fetched)
		}
	})

	t.Run("lookup error fails closed", func(t *testing.T) {
		var up upstreamBodies
		srv := up.server(t, `{}`)
		deps := npmSecurityTestDeps(srv.URL)
		deps.NpmHosted = fakeHostedNpmPublish{err: errors.New("db down")}

		rec := doNpmRequest(NewRouter(deps), http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "kurra_test",
			[]byte(`{"@acme/secret":["1.0.0"]}`))
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		if got := up.all(); got != "" {
			t.Fatalf("upstream called despite lookup failure: %s", got)
		}
	})
}
