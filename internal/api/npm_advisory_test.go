package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// recordingAdvisoryStore is an in-memory advisory.Store that also counts
// Get/Set calls, so tests can assert whether the cache was touched at
// all — used by TestNpmSecurity_PrivateUpstreamBypassesCacheEntirely to
// confirm zero reads/writes.
type recordingAdvisoryStore struct {
	mu       sync.Mutex
	rows     map[string]advisory.Entry
	getCalls int
	setCalls int
}

func newRecordingAdvisoryStore() *recordingAdvisoryStore {
	return &recordingAdvisoryStore{rows: make(map[string]advisory.Entry)}
}

func (s *recordingAdvisoryStore) key(ecosystem, name, version string) string {
	return ecosystem + "|" + name + "|" + version
}

func (s *recordingAdvisoryStore) Get(_ context.Context, ecosystem, name, version string) (advisory.Entry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getCalls++
	e, ok := s.rows[s.key(ecosystem, name, version)]
	return e, ok, nil
}

func (s *recordingAdvisoryStore) Set(_ context.Context, ecosystem, name, version string, advisories json.RawMessage, checkedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setCalls++
	s.rows[s.key(ecosystem, name, version)] = advisory.Entry{Advisories: advisories, CheckedAt: checkedAt}
	return nil
}

func (s *recordingAdvisoryStore) Delete(_ context.Context, ecosystem, name string, versions []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range versions {
		delete(s.rows, s.key(ecosystem, name, v))
	}
	return nil
}

func (s *recordingAdvisoryStore) counts() (get, set int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getCalls, s.setCalls
}

// ListForTenant isn't exercised by these tests — see
// advisory/postgres/postgres_test.go for real coverage.
func (s *recordingAdvisoryStore) ListForTenant(context.Context, string, advisory.TenantAdvisoryFilter) (advisory.TenantAdvisoryPage, error) {
	return advisory.TenantAdvisoryPage{}, nil
}

// countingFetchBatch wraps a BatchFetchFunc, counting how many times it's
// invoked — the upstream-call-counting fake tests use to assert cache
// hits skip the upstream entirely.
type countingFetchBatch struct {
	mu    sync.Mutex
	calls int
	fn    advisory.BatchFetchFunc
}

func newCountingFetchBatch(fn advisory.BatchFetchFunc) *countingFetchBatch {
	return &countingFetchBatch{fn: fn}
}

func (c *countingFetchBatch) Fetch(ctx context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return c.fn(ctx, pairs)
}

func (c *countingFetchBatch) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// npmAdvisoryTestDeps builds a Deps with deps.Advisory wired against
// store and fetch — no real HTTP upstream involved, since
// proxyNpmSecurityCached never touches deps.Registry/deps.Gateway's
// adapter at all (see proxyNpmSecurity's doc). upstreamURL, when set, is
// the mirror's upstream — used here to exercise the private-upstream-bypass
// case.
func npmAdvisoryTestDeps(store advisory.Store, fetch advisory.BatchFetchFunc, upstreamURL string) Deps {
	reg := registry.NewManager()
	reg.Register(npm.New())
	deps := Deps{
		Registry:           reg,
		Gateway:            cache.New(reg, storagetest.Shared{Store: memstore.New()}),
		PermissionResolver: testPermissionResolver(),
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  asMember(auth.Principal{TenantID: "t1"}),
		},
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		Advisory:             advisory.NewResolver(store, time.Hour, fetch),
	}
	return withNpmMirrorUpstream(deps, upstreamURL)
}

// TestNpmSecurity_CachedPath_SecondIdenticalRequestMakesNoUpstreamCall
// checks (a) from this task's required test list: a second identical-
// package audit within the TTL makes zero additional upstream calls.
func TestNpmSecurity_CachedPath_SecondIdenticalRequestMakesNoUpstreamCall(t *testing.T) {
	store := newRecordingAdvisoryStore()
	fetch := newCountingFetchBatch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		out := make(map[advisory.NameVersion]json.RawMessage)
		for _, p := range pairs {
			if p.Name == "lodash" {
				out[p] = json.RawMessage(`[{"id":1106900,"severity":"moderate"}]`)
			}
		}
		return out, nil
	})

	deps := npmAdvisoryTestDeps(store, fetch.Fetch, "")
	router := NewRouter(deps)

	body := []byte(`{"lodash":["4.17.4"]}`)

	rec1 := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "kurra_test", body)
	if rec1.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec1.Code, rec1.Body.String())
	}
	if want := `{"lodash":[{"id":1106900,"severity":"moderate"}]}`; rec1.Body.String() != want {
		t.Fatalf("body = %q, want %q", rec1.Body.String(), want)
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected 1 upstream fetch call after the first request, got %d", fetch.callCount())
	}

	rec2 := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "kurra_test", body)
	if rec2.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	if rec2.Body.String() != rec1.Body.String() {
		t.Fatalf("2nd body = %q, want same as 1st %q", rec2.Body.String(), rec1.Body.String())
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected still 1 upstream fetch call after an identical 2nd request within the TTL, got %d", fetch.callCount())
	}
}

// TestNpmSecurity_CachedPath_AuditsQuick mirrors the bulk test above for
// audits/quick, through the same cache-aware path.
func TestNpmSecurity_CachedPath_AuditsQuick(t *testing.T) {
	store := newRecordingAdvisoryStore()
	fetch := newCountingFetchBatch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		return map[advisory.NameVersion]json.RawMessage{}, nil // clean tree
	})

	deps := npmAdvisoryTestDeps(store, fetch.Fetch, "")
	router := NewRouter(deps)

	body := []byte(`{"name":"test","version":"1.0.0","requires":{"left-pad":"1.3.0"},"dependencies":{"left-pad":{"version":"1.3.0"}}}`)

	rec := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/audits/quick", "kurra_test", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Metadata struct {
			TotalDependencies int `json:"totalDependencies"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v, body: %s", err, rec.Body.String())
	}
	if resp.Metadata.TotalDependencies != 1 {
		t.Fatalf("totalDependencies = %d, want 1", resp.Metadata.TotalDependencies)
	}

	rec2 := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/audits/quick", "kurra_test", body)
	if rec2.Code != http.StatusOK {
		t.Fatalf("2nd status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected 1 total upstream fetch call, got %d", fetch.callCount())
	}
}

// TestNpmSecurity_PrivateUpstreamBypassesCacheEntirely checks (b) from
// this task's required test list: a mirror of a private upstream
// still bypasses the shared advisory cache entirely — no
// Store reads/writes, live-proxied straight to the private upstream —
// even though deps.Advisory is configured.
func TestNpmSecurity_PrivateUpstreamBypassesCacheEntirely(t *testing.T) {
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/-/npm/v1/security/advisories/bulk" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"lodash":[{"id":42,"severity":"low"}]}`))
	}))
	defer private.Close()

	store := newRecordingAdvisoryStore()
	fetch := newCountingFetchBatch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		t.Fatalf("unexpected shared-cache fetch call for a private-upstream tenant: %v", pairs)
		return nil, nil
	})

	deps := npmAdvisoryTestDeps(store, fetch.Fetch, private.URL)
	router := NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "kurra_test", []byte(`{"lodash":["4.17.4"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if want := `{"lodash":[{"id":42,"severity":"low"}]}`; rec.Body.String() != want {
		t.Fatalf("body = %q, want the private upstream's own response relayed verbatim, got %q", want, rec.Body.String())
	}

	if fetch.callCount() != 0 {
		t.Fatalf("expected 0 shared-cache fetch calls, got %d", fetch.callCount())
	}
	getCalls, setCalls := store.counts()
	if getCalls != 0 || setCalls != 0 {
		t.Fatalf("expected 0 Store reads/writes for a private-upstream tenant, got get=%d set=%d", getCalls, setCalls)
	}
}

// TestNpmSecurity_NilAdvisoryDepsFallsBackToLiveProxy checks that
// deps.Advisory == nil (the OSS-degraded/unconfigured default) keeps the
// uncached live-proxy behavior, even for a tenant on the shared default
// upstream — same posture as Deps.Catalog/OCIImages being nil.
func TestNpmSecurity_NilAdvisoryDepsFallsBackToLiveProxy(t *testing.T) {
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"lodash":[{"id":7,"severity":"high"}]}`))
	}))
	defer private.Close()

	// deps.Advisory left nil entirely — this is npmSecurityTestDeps from
	// npm_security_test.go, not npmAdvisoryTestDeps, deliberately.
	deps := npmSecurityTestDeps(private.URL)
	router := NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "kurra_test", []byte(`{"lodash":["4.17.4"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if want := `{"lodash":[{"id":7,"severity":"high"}]}`; rec.Body.String() != want {
		t.Fatalf("body = %q, want %q", rec.Body.String(), want)
	}
}

// gzipBody gzip-compresses body — real npm 11.x clients send
// Content-Encoding: gzip on these POSTs (confirmed against a live
// client), which doNpmRequest doesn't model.
func gzipBody(t *testing.T, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(body); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

// doNpmGzipRequest is doNpmRequest plus Content-Encoding: gzip on a
// pre-gzipped body — proxyNpmSecurity is the only route that needs to
// understand this encoding.
func doNpmGzipRequest(router http.Handler, method, path, token string, gzipped []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(gzipped))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// TestNpmSecurity_CachedPath_GzipEncodedBody is a regression test for a
// real npm 11.x client sending a gzip-encoded bulk/quick body: the
// shared-cache path must decode it before json.Unmarshal, not 502 on
// "invalid character '\x1f'" (gzip's magic byte).
func TestNpmSecurity_CachedPath_GzipEncodedBody(t *testing.T) {
	store := newRecordingAdvisoryStore()
	fetch := newCountingFetchBatch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		out := make(map[advisory.NameVersion]json.RawMessage)
		for _, p := range pairs {
			if p.Name == "lodash" {
				out[p] = json.RawMessage(`[{"id":1106900,"severity":"moderate"}]`)
			}
		}
		return out, nil
	})

	deps := npmAdvisoryTestDeps(store, fetch.Fetch, "")
	router := NewRouter(deps)

	gzipped := gzipBody(t, []byte(`{"lodash":["4.17.4"]}`))
	rec := doNpmGzipRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "kurra_test", gzipped)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if want := `{"lodash":[{"id":1106900,"severity":"moderate"}]}`; rec.Body.String() != want {
		t.Fatalf("body = %q, want %q", rec.Body.String(), want)
	}
}

// TestNpmSecurity_LiveProxy_GzipEncodedBodyDecodedBeforeRelay checks the
// uncached live-proxy path too: it forwards body to a private upstream
// via a plain (unencoded) outgoing request — see
// registry/npm.Adapter.FetchSecurityJSON — so a gzip-encoded client body
// must be decoded before relaying, or the private upstream would receive
// raw gzip bytes with no Content-Encoding header to explain them.
func TestNpmSecurity_LiveProxy_GzipEncodedBodyDecodedBeforeRelay(t *testing.T) {
	var gotBody []byte
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("reading relayed body: %v", err)
		}
		gotBody = b
		w.Write([]byte(`{"lodash":[{"id":7,"severity":"high"}]}`))
	}))
	defer private.Close()

	deps := npmSecurityTestDeps(private.URL)
	router := NewRouter(deps)

	gzipped := gzipBody(t, []byte(`{"lodash":["4.17.4"]}`))
	rec := doNpmGzipRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "kurra_test", gzipped)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if want := `{"lodash":["4.17.4"]}`; string(gotBody) != want {
		t.Fatalf("upstream received body = %q, want plain decoded %q", gotBody, want)
	}
}
