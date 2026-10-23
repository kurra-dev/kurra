package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// fakeMirrorDenier denies a fixed set of names and records every lookup.
type fakeMirrorDenier struct {
	mu     sync.Mutex
	denied map[string]bool
	err    error
	calls  []denyCall
}

type denyCall struct {
	tenantID, ecosystem, name string
	addressing                registries.Addressing
}

func (f *fakeMirrorDenier) MirrorDenied(_ context.Context, tenantID string, eco ecosystem.Ecosystem, name string, addressing registries.Addressing) (reservations.Denial, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, denyCall{tenantID, string(eco), name, addressing})
	if f.err != nil {
		return reservations.Denial{}, f.err
	}
	if f.denied[name] {
		return reservations.Denial{Denied: true, Reason: reservations.DenyReserved, Status: reservations.DeniedStatus(eco)}, nil
	}
	return reservations.Denial{}, nil
}

func (f *fakeMirrorDenier) setDenied(names ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.denied = map[string]bool{}
	for _, n := range names {
		f.denied[n] = true
	}
}

var _ MirrorDenier = (*fakeMirrorDenier)(nil)

// A denied name is a 403 in npm's error shape on the packument, version and
// tarball routes, without any request to the upstream.
func TestNpmMirrorDeny_RefusesEveryReadRoute(t *testing.T) {
	env := newNpmMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied("lodash", "@acme/widget")
	env.deps.MirrorDenier = den

	for _, path := range []string{
		"/npm/mirror-a/lodash",
		"/npm/mirror-a/lodash/1.0.0",
		"/npm/mirror-a/lodash/-/lodash-1.0.0.tgz",
		"/npm/mirror-a/@acme/widget",
		"/npm/mirror-a/@acme/widget/1.0.0",
		"/npm/mirror-a/@acme/widget/-/widget-1.0.0.tgz",
	} {
		rec := env.get(path)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403 (body: %s)", path, rec.Code, rec.Body.String())
		}
		msg := npmErrorBody(t, rec)
		if !strings.Contains(msg, "reserved by a hosted registry") {
			t.Fatalf("GET %s: error %q does not say the name is reserved", path, msg)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("a denied name reached the upstream %d times", env.a.hits.Load())
	}

	// The lookup is tenant-scoped and made for the npm ecosystem.
	for _, c := range den.calls {
		if c.tenantID != "t1" || c.ecosystem != string(registries.NPM) || c.addressing != registries.AddressingPath {
			t.Fatalf("unexpected deny lookup %+v", c)
		}
	}
}

// Denying a name also blocks what the mirror cached before the denial, and
// the packument is not served stale either.
func TestNpmMirrorDeny_BlocksCachedContent(t *testing.T) {
	env := newNpmMirrorEnv(t)
	den := &fakeMirrorDenier{}
	env.deps.MirrorDenier = den

	for _, path := range []string{"/npm/mirror-a/lodash", "/npm/mirror-a/lodash/-/lodash-1.0.0.tgz"} {
		if rec := env.get(path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s before the denial: status = %d", path, rec.Code)
		}
	}
	// The tarball is cached now; take the upstream away so only the cache
	// could answer.
	env.a.srv.Close()

	den.setDenied("lodash")
	for _, path := range []string{"/npm/mirror-a/lodash", "/npm/mirror-a/lodash/-/lodash-1.0.0.tgz"} {
		if rec := env.get(path); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s after the denial: status = %d, want 403 (cached copy must not be served)", path, rec.Code)
		}
	}

	// Lifting the denial serves the cached tarball again.
	den.setDenied()
	if rec := env.get("/npm/mirror-a/lodash/-/lodash-1.0.0.tgz"); rec.Code != http.StatusOK || rec.Body.String() != "bytes-from-a" {
		t.Fatalf("after the denial is lifted: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// A failed deny lookup refuses the request instead of serving a name that
// might be hosted here.
func TestNpmMirrorDeny_LookupFailureFailsClosed(t *testing.T) {
	env := newNpmMirrorEnv(t)
	env.deps.MirrorDenier = &fakeMirrorDenier{err: errors.New("db down")}

	for _, path := range []string{"/npm/mirror-a/lodash", "/npm/mirror-a/lodash/1.0.0", "/npm/mirror-a/lodash/-/lodash-1.0.0.tgz"} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("the upstream was contacted despite the failed lookup")
	}
}

// Names a mirror does not deny are served as before.
func TestNpmMirrorDeny_OtherNamesStillServed(t *testing.T) {
	env := newNpmMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied("@acme/widget")
	env.deps.MirrorDenier = den

	if rec := env.get("/npm/mirror-a/lodash"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// bulkAudit posts a bulk advisory request to the registry's slug.
func bulkAudit(env *npmMirrorEnv, slug, body string) (code int, resp string) {
	rec := doNpmRequest(NewRouter(env.deps), http.MethodPost, "/npm/"+slug+"/-/npm/v1/security/advisories/bulk", "kurra_test", []byte(body))
	return rec.Code, rec.Body.String()
}

// recordingUpstreamBodies makes env's mirror-a upstream record request
// bodies; the fake upstream is replaced by one that does.
func newAuditEnv(t *testing.T) (*npmMirrorEnv, *upstreamBodies) {
	t.Helper()
	env := newNpmMirrorEnv(t)
	var up upstreamBodies
	srv := up.server(t, `{"lodash":[{"id":1,"severity":"low"}]}`)
	env.regA.UpstreamURL = srv.URL
	if _, err := env.store.Update(context.Background(), "t1", env.regA.ID, registries.Update{UpstreamURL: &srv.URL}); err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(env.regA)
	return env, &up
}

// Denied and hosted names are removed from an audit before any upstream
// call, and answered with no advisories.
func TestNpmMirrorAudit_DeniedNamesNeverReachTheUpstream(t *testing.T) {
	env, up := newAuditEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied("@reserved/lib", "reserved-name")
	env.deps.MirrorDenier = den
	env.deps.NpmHosted = fakeHostedNpmPublish{hosted: map[string]bool{"@acme/secret": true}}

	t.Run("bulk", func(t *testing.T) {
		code, resp := bulkAudit(env, "mirror-a", `{"lodash":["4.17.4"],"@reserved/lib":["1.0.0"],"reserved-name":["2.0.0"],"@acme/secret":["1.0.0"]}`)
		if code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", code, resp)
		}
		got := up.all()
		for _, leaked := range []string{"reserved", "acme"} {
			if strings.Contains(got, leaked) {
				t.Fatalf("%q reached the upstream: %s", leaked, got)
			}
		}
		if !strings.Contains(got, "lodash") {
			t.Fatalf("public name missing from the upstream body: %s", got)
		}
		if strings.Contains(resp, "reserved") || strings.Contains(resp, "acme") {
			t.Fatalf("response mentions a stripped name: %s", resp)
		}
	})

	t.Run("bulk with only denied names is answered locally", func(t *testing.T) {
		before := up.all()
		code, resp := bulkAudit(env, "mirror-a", `{"@reserved/lib":["1.0.0"],"@acme/secret":["1.0.0"]}`)
		if code != http.StatusOK || resp != `{}` {
			t.Fatalf("status = %d, body = %q, want 200 {}", code, resp)
		}
		if up.all() != before {
			t.Fatal("the upstream was called for an audit of only reserved names")
		}
	})

	t.Run("quick", func(t *testing.T) {
		before := up.all()
		body := `{"name":"reserved-name","version":"1.0.0","requires":{"lodash":"^4","@reserved/lib":"^1"},` +
			`"dependencies":{"lodash":{"version":"4.17.4"},` +
			`"@reserved/lib":{"version":"1.0.0","requires":{"minimist":"1.2.0"},"dependencies":{"minimist":{"version":"1.2.0"}}}}}`
		rec := doNpmRequest(NewRouter(env.deps), http.MethodPost, "/npm/mirror-a/-/npm/v1/security/audits/quick", "kurra_test", []byte(body))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		sent := strings.TrimPrefix(up.all(), before)
		if strings.Contains(sent, "reserved") {
			t.Fatalf("a reserved name reached the upstream: %s", sent)
		}
		if !strings.Contains(sent, `"minimist":{"version":"1.2.0"}`) || !strings.Contains(sent, "lodash") {
			t.Fatalf("public dependencies missing from the upstream body: %s", sent)
		}
	})

	t.Run("lookup failure fails closed", func(t *testing.T) {
		before := up.all()
		den.err = errors.New("db down")
		defer func() { den.err = nil }()
		code, _ := bulkAudit(env, "mirror-a", `{"lodash":["4.17.4"]}`)
		if code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", code)
		}
		if up.all() != before {
			t.Fatal("the upstream was called despite the failed lookup")
		}
	})
}

// The shared advisory cache is never asked about a denied name.
func TestNpmMirrorAudit_DeniedNamesNeverReachTheAdvisoryCache(t *testing.T) {
	var fetched []advisory.NameVersion
	var mu sync.Mutex
	fetch := func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		fetched = append(fetched, pairs...)
		return map[advisory.NameVersion]json.RawMessage{}, nil
	}
	deps := npmAdvisoryTestDeps(newRecordingAdvisoryStore(), fetch, "")
	den := &fakeMirrorDenier{}
	den.setDenied("@reserved/lib")
	deps.MirrorDenier = den
	router := NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPost, "/npm/"+npmTestMirror+"/-/npm/v1/security/advisories/bulk", "kurra_test",
		[]byte(`{"lodash":["4.17.4"],"@reserved/lib":["1.0.0"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	quick := `{"name":"app","version":"1.0.0","requires":{"@reserved/lib":"^1"},"dependencies":{"left-pad":{"version":"1.3.0"},"@reserved/lib":{"version":"1.0.0"}}}`
	rec = doNpmRequest(router, http.MethodPost, "/npm/"+npmTestMirror+"/-/npm/v1/security/audits/quick", "kurra_test", []byte(quick))
	if rec.Code != http.StatusOK {
		t.Fatalf("quick: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	mu.Lock()
	defer mu.Unlock()
	for _, p := range fetched {
		if strings.Contains(p.Name, "reserved") {
			t.Fatalf("denied name sent to the advisory fetch: %v", fetched)
		}
	}
	if len(fetched) != 2 {
		t.Fatalf("fetched = %v, want lodash and left-pad only", fetched)
	}
}

// A hosted registry has no advisory source: an audit through it is answered
// locally, so no name of the tree leaves kurra.
func TestNpmHostedAudit_IsAnsweredLocally(t *testing.T) {
	env, up := newAuditEnv(t)
	hosted, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: "team", DisplayName: "team"})
	if err != nil {
		t.Fatal(err)
	}
	_ = hosted

	code, resp := bulkAudit(env, "team", `{"lodash":["4.17.4"],"@acme/secret":["1.0.0"]}`)
	if code != http.StatusOK || resp != `{}` {
		t.Fatalf("bulk: status = %d, body = %q, want 200 {}", code, resp)
	}
	rec := doNpmRequest(NewRouter(env.deps), http.MethodPost, "/npm/team/-/npm/v1/security/audits/quick", "kurra_test",
		[]byte(`{"name":"@acme/app","version":"1.0.0","dependencies":{"@acme/secret":{"version":"1.0.0"}}}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("quick: status = %d", rec.Code)
	}
	var quick struct {
		Advisories map[string]any `json:"advisories"`
		Metadata   struct {
			Vulnerabilities map[string]int `json:"vulnerabilities"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &quick); err != nil || len(quick.Advisories) != 0 || len(quick.Metadata.Vulnerabilities) == 0 {
		t.Fatalf("quick body = %s (%v), want an empty audit", rec.Body.String(), err)
	}
	if got := up.all(); got != "" {
		t.Fatalf("an upstream received an audit through a hosted registry: %s", got)
	}
	if env.a.hits.Load() != 0 || env.b.hits.Load() != 0 {
		t.Fatal("a mirror upstream was contacted")
	}
}
