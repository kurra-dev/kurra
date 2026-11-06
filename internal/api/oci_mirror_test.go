package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocimirror"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// hostFakeOCIAdapter reports an upstream host, as the real adapter does, so
// the gateway meters it by host and credential.
type hostFakeOCIAdapter struct {
	*fakeOCIAdapter
	host string
}

func (a *hostFakeOCIAdapter) UpstreamHost() string { return a.host }

// memQuotaStore is a cache.UpstreamQuota with seeded snapshots.
type memQuotaStore struct {
	mu      sync.Mutex
	entries map[string]cache.UpstreamQuotaSnapshot
}

func (m *memQuotaStore) set(key string, snap cache.UpstreamQuotaSnapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = map[string]cache.UpstreamQuotaSnapshot{}
	}
	m.entries[key] = snap
}

func (m *memQuotaStore) Check(_ context.Context, key string) (cache.UpstreamQuotaSnapshot, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	snap, ok := m.entries[key]
	return snap, ok, nil
}

func (m *memQuotaStore) Observe(context.Context, string, http.Header) {}

// fixedCredentials resolves every credential id to one basic credential.
type fixedCredentials struct{}

func (fixedCredentials) Resolve(_ context.Context, tenantID, id string) (upstreamcred.Resolved, error) {
	return upstreamcred.Resolved{Credential: upstreamcred.Credential{ID: id, TenantID: tenantID, Scheme: "basic", Username: "u"}, Secret: "s"}, nil
}

func ociGetReq(path string) *http.Request { return ociGet(path, "kurra_test") }

// Docker Hub files a one-segment name under library/; the upstream, the cache
// and the reservation check all see that one name, so "alpine" and
// "library/alpine" are one repository. Other upstreams keep names as given.
func TestOCIMirror_HubLibraryPrefix(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	digest := ociDigestOf("blob-bytes")
	hub := ociMirrorRegistry()
	hub.UpstreamCredentialID = ""

	for _, name := range []string{"alpine", "library/alpine"} {
		if rec := serveOCIHost(deps, hub, ociGetReq("/v2/"+name+"/blobs/"+digest)); rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", name, rec.Code)
		}
		if adapter.lastArt.Name != "library/alpine" {
			t.Fatalf("%s: upstream artifact name = %q, want library/alpine", name, adapter.lastArt.Name)
		}
	}
	if adapter.calls != 1 {
		t.Fatalf("%d upstream fetches for one repository under two spellings, want 1", adapter.calls)
	}

	rec := serveOCIHost(deps, hub, ociGetReq("/v2/alpine/manifests/latest"))
	if rec.Code != http.StatusOK || adapter.lastArt.Name != "library/alpine" || adapter.lastArt.Path != "manifests/latest" {
		t.Fatalf("tag manifest: %d, artifact %+v", rec.Code, adapter.lastArt)
	}

	ghcr := ociMirrorRegistry()
	ghcr.UpstreamURL, ghcr.UpstreamCredentialID = "https://ghcr.io", ""
	if rec := serveOCIHost(deps, ghcr, ociGetReq("/v2/alpine/manifests/latest")); rec.Code != http.StatusOK || adapter.lastArt.Name != "alpine" {
		t.Fatalf("another upstream: %d, artifact name %q, want it unchanged", rec.Code, adapter.lastArt.Name)
	}
}

// denyDeps wires a real reservations.Denier over in-memory stores holding one
// hosted Docker registry of tenant t1, the given reserved patterns and the
// given ever-hosted names. It returns the store and the hosted registry's id
// for adding reservations later.
func denyDeps(t *testing.T, ever []string, reserved ...string) (Deps, *reservationstest.Reservations, string) {
	t.Helper()
	deps, _, _ := newOCITestDeps(t)
	store := newFakeRegistryStore()
	hosted, err := store.Create(t.Context(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindHosted, Slug: "hosted", Hostname: "hosted.registry.test"})
	if err != nil {
		t.Fatal(err)
	}
	rs := &reservationstest.Reservations{Regs: store}
	for _, pattern := range reserved {
		if _, err := rs.Add(t.Context(), "t1", hosted.ID, pattern, "u"); err != nil {
			t.Fatal(err)
		}
	}
	eh := &reservationstest.EverHosted{}
	for _, name := range ever {
		if _, _, err := eh.RecordPublish(t.Context(), "t1", ecosystem.Docker, name, hosted.ID); err != nil {
			t.Fatal(err)
		}
	}
	deps.MirrorDenier = reservations.NewDenier(rs, eh, reservations.WithDenyTTL(0))
	return deps, rs, hosted.ID
}

// A reservation of the organisation refuses its repositories on every route
// before the cache or the upstream is touched, a copy cached earlier included.
// The refusal does not say who reserved the name.
func TestOCIMirror_ReservedRepositoriesAreDeniedOnEveryRoute(t *testing.T) {
	deps, rs, hostedID := denyDeps(t, nil)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	digest := ociDigestOf("blob-bytes")
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""

	blob := "/v2/acme/app/blobs/" + digest
	if rec := serveOCIHost(deps, reg, ociGetReq(blob)); rec.Code != http.StatusOK {
		t.Fatalf("before the reservation: %d", rec.Code)
	}
	if _, err := rs.Add(t.Context(), "t1", hostedID, "acme", "u"); err != nil {
		t.Fatal(err)
	}

	calls := adapter.calls
	for _, path := range []string{
		blob, "/v2/acme/app/manifests/latest", "/v2/acme/app/manifests/" + digest,
		"/v2/acme/app/tags/list", "/v2/acme/app/referrers/" + digest,
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			req := ociGetReq(path)
			req.Method = method
			rec := serveOCIHost(deps, reg, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s = %d, want 403", method, path, rec.Code)
			}
			if method == http.MethodGet {
				body := rec.Body.String()
				if !strings.Contains(body, `"DENIED"`) || !strings.Contains(body, "reserved by a hosted registry") || strings.Contains(body, "hosted.registry.test") {
					t.Fatalf("%s: body %s", path, body)
				}
			}
		}
	}
	if adapter.calls != calls {
		t.Fatal("a reserved repository reached the upstream")
	}
	// A name the reservation does not cover is served.
	if rec := serveOCIHost(deps, reg, ociGetReq("/v2/acmecorp/app/blobs/"+digest)); rec.Code != http.StatusOK {
		t.Fatalf("a neighbouring name = %d, want 200", rec.Code)
	}
}

// Homebrew bottles are refused on every OCI mirror, whatever its upstream:
// only a homebrew registry gates them as formulae.
func TestOCIMirror_RefusesHomebrewRepositories(t *testing.T) {
	deps, _, _ := denyDeps(t, nil)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	digest := ociDigestOf("blob-bytes")
	for _, eco := range []ecosystem.Ecosystem{ecosystem.Docker, ecosystem.Helm} {
		reg := ociMirrorRegistry()
		reg.Ecosystem, reg.UpstreamCredentialID, reg.UpstreamURL = eco, "", "https://ghcr.io"
		for _, repo := range []string{"homebrew/core/jq", "homebrew/core/openssl/3", "homebrew/portable-ruby/portable-ruby"} {
			for _, path := range []string{"/v2/" + repo + "/blobs/" + digest, "/v2/" + repo + "/manifests/1.8.2", "/v2/" + repo + "/tags/list"} {
				rec := serveOCIHost(deps, reg, ociGetReq(path))
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "homebrew registry") {
					t.Errorf("%s %s = %d %s, want 403", eco, path, rec.Code, rec.Body.String())
				}
			}
		}
	}
	if adapter.calls != 0 {
		t.Fatalf("a Homebrew repository reached the upstream %d times", adapter.calls)
	}
	// Docker Hub's homebrew/brew image is not a bottle.
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""
	if rec := serveOCIHost(deps, reg, ociGetReq("/v2/homebrew/brew/blobs/"+digest)); rec.Code != http.StatusOK {
		t.Fatalf("homebrew/brew = %d, want 200", rec.Code)
	}
}

// Docker registries are reached by their own host, so a repository that was
// once pushed to a hosted registry of the tenant is not refused on a mirror:
// the name would only shadow the public image of the same name. Only an
// explicit reservation refuses.
func TestOCIMirror_EverHostedNameIsNotDenied(t *testing.T) {
	deps, _, _ := denyDeps(t, []string{"corp/app"})
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""

	if rec := serveOCIHost(deps, reg, ociGetReq("/v2/corp/app/blobs/"+ociDigestOf("blob-bytes"))); rec.Code != http.StatusOK {
		t.Fatalf("an ever-hosted name = %d, want 200", rec.Code)
	}
	if rec := serveOCIHost(deps, reg, ociGetReq("/v2/corp/app/manifests/latest")); rec.Code != http.StatusOK {
		t.Fatalf("an ever-hosted name by tag = %d, want 200", rec.Code)
	}
}

type erroringDenier struct{}

func (erroringDenier) MirrorDenied(context.Context, string, ecosystem.Ecosystem, string, registries.Addressing) (reservations.Denial, error) {
	return reservations.Denial{}, errors.New("database unavailable")
}

// A failed reservation lookup refuses (502) instead of serving a name that
// may be reserved, and never reaches the upstream.
func TestOCIMirror_DenyLookupFailureRefuses(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	deps.MirrorDenier = erroringDenier{}
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "x"}
	stubOCIAdapterFactory(t, adapter)
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""

	rec := serveOCIHost(deps, reg, ociGetReq("/v2/library/alpine/manifests/latest"))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "UNAVAILABLE") || adapter.calls != 0 {
		t.Fatalf("status = %d, body = %s, upstream calls = %d", rec.Code, rec.Body, adapter.calls)
	}
}

// serveOCIHostAborting is serveOCIHost for a response the server may cut off
// mid-body: aborted reports that the handler aborted the connection.
func serveOCIHostAborting(deps Deps, reg registries.Registry, req *http.Request) (rec *httptest.ResponseRecorder, aborted bool) {
	rec = httptest.NewRecorder()
	defer func() {
		if r := recover(); r != nil {
			if r != http.ErrAbortHandler {
				panic(r)
			}
			aborted = true
		}
	}()
	NewOCIHostHandler(deps).ServeHTTP(rec, req.WithContext(registries.NewContext(req.Context(), reg)))
	return rec, false
}

// refusalOf is the status a response was refused with, or 0 when the
// connection was cut instead.
func refusalOf(rec *httptest.ResponseRecorder, aborted bool) int {
	if aborted {
		return 0
	}
	return rec.Code
}

// A layer that matches its digest is served whatever the mirror's
// blob_fetch_mode says, the retired direct included. The mismatched case is
// TestOCIMirror_StoredDirectModeIsServedByTheFill.
func TestOCIMirror_EveryBlobFetchModeServesAMatchingLayer(t *testing.T) {
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""
	good := ociDigestOf("layer-bytes")

	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: "layer-bytes"})
	for _, settings := range []map[string]any{nil, {"blob_fetch_mode": "direct"}, {"blob_fetch_mode": "cache_first"}} {
		deps, _, _ := newOCITestDeps(t)
		reg.Settings = settings
		rec, aborted := serveOCIHostAborting(deps, reg, ociGetReq("/v2/library/alpine/blobs/"+good))
		if aborted || rec.Code != http.StatusOK || rec.Body.String() != "layer-bytes" {
			t.Fatalf("settings %v, matching digest = %d %q (aborted %v), want 200", settings, rec.Code, rec.Body, aborted)
		}
	}
}

func hubGatewayDeps(t *testing.T, quota *memQuotaStore, adapter *fakeOCIAdapter) Deps {
	t.Helper()
	deps, _, _ := newOCITestDeps(t)
	deps.Gateway.Quota = quota
	deps.Gateway.UpstreamCredentials = fixedCredentials{}
	stubOCIAdapterFactory(t, &hostFakeOCIAdapter{fakeOCIAdapter: adapter, host: "registry-1.docker.io"})
	return deps
}

// The seeded anonymous Docker Hub mirror keeps working until the budget that
// all anonymous pulls share is spent; then every pull route answers 429 with
// Retry-After and says to add a credential to the mirror, without calling the
// upstream.
func TestOCIMirror_ExhaustedAnonymousBudgetIs429NamingTheCredentialFix(t *testing.T) {
	quota := &memQuotaStore{}
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	deps := hubGatewayDeps(t, quota, adapter)
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""
	digest := ociDigestOf("blob-bytes")

	if rec := serveOCIHost(deps, reg, ociGetReq("/v2/library/alpine/blobs/"+digest)); rec.Code != http.StatusOK {
		t.Fatalf("anonymous pull with budget left = %d", rec.Code)
	}

	quota.set("dockerhub-quota:anonymous:docker.io", cache.UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(90 * time.Second)})
	calls := adapter.calls
	for _, path := range []string{
		"/v2/library/alpine/manifests/" + ociDigestOf("m"), "/v2/library/alpine/manifests/latest",
		"/v2/library/alpine/tags/list", "/v2/library/alpine/referrers/" + digest,
	} {
		rec := serveOCIHost(deps, reg, ociGetReq(path))
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("%s = %d, want 429 (%s)", path, rec.Code, rec.Body)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "TOOMANYREQUESTS") || !strings.Contains(body, "add a Docker Hub credential to this mirror") {
			t.Fatalf("%s: body %s", path, body)
		}
		if secs := rec.Header().Get("Retry-After"); secs == "" || secs == "0" {
			t.Fatalf("%s: Retry-After = %q", path, secs)
		}
	}
	if adapter.calls != calls {
		t.Fatal("an exhausted budget still reached the upstream")
	}

	// Another tenant's anonymous mirror shares that one budget.
	other := ociMirrorRegistry()
	other.ID, other.TenantID, other.UpstreamCredentialID = "22222222-2222-4222-8222-222222222222", "t2", ""
	deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: auth.Principal{TenantID: "t2", Role: "publisher", RoleID: "publisher"}}
	if rec := serveOCIHost(deps, other, ociGetReq("/v2/library/alpine/manifests/"+ociDigestOf("m"))); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("another tenant's anonymous mirror = %d, want the shared budget to be spent", rec.Code)
	}
}

// A mirror with a credential is metered under that credential: the spent
// anonymous budget does not touch it, and when its own budget is spent the
// 429 does not tell it to add a credential.
func TestOCIMirror_CredentialedMirrorHasItsOwnBudget(t *testing.T) {
	quota := &memQuotaStore{}
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	deps := hubGatewayDeps(t, quota, adapter)
	reg := ociMirrorRegistry() // credential cred-1
	digest := ociDigestOf("blob-bytes")

	quota.set("dockerhub-quota:anonymous:docker.io", cache.UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})
	if rec := serveOCIHost(deps, reg, ociGetReq("/v2/library/alpine/blobs/"+digest)); rec.Code != http.StatusOK {
		t.Fatalf("credentialed pull = %d, want it unaffected by the anonymous budget", rec.Code)
	}

	quota.set("dockerhub-quota:credential:cred-1", cache.UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Minute)})
	rec := serveOCIHost(deps, reg, ociGetReq("/v2/library/alpine/manifests/"+ociDigestOf("m")))
	if rec.Code != http.StatusTooManyRequests || strings.Contains(rec.Body.String(), "add a Docker Hub credential") {
		t.Fatalf("credentialed mirror out of budget = %d %s", rec.Code, rec.Body)
	}
}

// An upstream 429 and the backoff window it opens are answered as 429 with
// Retry-After, and while the window is open the upstream is not called.
func TestOCIMirror_UpstreamThrottleOpensABackoffWindow(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", metaErr: &registry.ErrUpstreamStatus{StatusCode: http.StatusTooManyRequests, RetryAfter: 30 * time.Second}}
	stubOCIAdapterFactory(t, adapter)
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""

	for i := range 3 {
		rec := serveOCIHost(deps, reg, ociGetReq("/v2/library/alpine/tags/list"))
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "TOOMANYREQUESTS") {
			t.Fatalf("request %d = %d %s, Retry-After %q", i, rec.Code, rec.Body, rec.Header().Get("Retry-After"))
		}
	}
	if adapter.calls != 1 {
		t.Fatalf("%d upstream calls for three requests, want 1: the window the first answer opened keeps the rest away", adapter.calls)
	}
}

// Tags and tag-addressed manifests are served from the last good copy, with a
// Warning and an Age, when the upstream is down or throttling; nothing was
// cached before the first success, so a cold miss is the error.
func TestOCIMirror_LiveRoutesServeStaleWhenTheUpstreamFails(t *testing.T) {
	manifest := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json"}`
	for name, tc := range map[string]struct{ path, body string }{
		"tag manifest": {"/v2/library/alpine/manifests/latest", manifest},
		"tags list":    {"/v2/library/alpine/tags/list", `{"name":"library/alpine","tags":["latest"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			deps, _, _ := newOCITestDeps(t)
			adapter := &fakeOCIAdapter{ecosystem: "docker", body: tc.body}
			stubOCIAdapterFactory(t, adapter)
			reg := ociMirrorRegistry()
			reg.UpstreamCredentialID = ""

			if rec := serveOCIHost(deps, reg, ociGetReq(tc.path)); rec.Code != http.StatusOK || rec.Header().Get("Warning") != "" {
				t.Fatalf("fresh = %d, Warning %q", rec.Code, rec.Header().Get("Warning"))
			}
			adapter.metaErr = &registry.ErrUpstreamStatus{StatusCode: http.StatusServiceUnavailable}
			rec := serveOCIHost(deps, reg, ociGetReq(tc.path))
			if rec.Code != http.StatusOK || rec.Body.String() != tc.body || rec.Header().Get("Warning") == "" || rec.Header().Get("Age") == "" {
				t.Fatalf("stale = %d %q Warning %q Age %q", rec.Code, rec.Body, rec.Header().Get("Warning"), rec.Header().Get("Age"))
			}
		})
	}

	deps, _, _ := newOCITestDeps(t)
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", metaErr: &registry.ErrUpstreamStatus{StatusCode: http.StatusBadGateway}})
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""
	if rec := serveOCIHost(deps, reg, ociGetReq("/v2/library/alpine/manifests/latest")); rec.Code != http.StatusBadGateway {
		t.Fatalf("cold miss during an outage = %d, want 502", rec.Code)
	}
}

// A tag manifest is hashed: bytes that do not match the digest the upstream
// claims are refused, and nothing is recorded for them.
func TestOCIMirror_TagManifestWithAWrongClaimedDigestIsRefused(t *testing.T) {
	const manifest = `{"schemaVersion":2}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Docker-Content-Digest", ociDigestOf("some other manifest"))
		_, _ = w.Write([]byte(manifest))
	}))
	defer srv.Close()

	rec := serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "DIGEST_INVALID") {
		t.Fatalf("status = %d, body = %s, want 502 DIGEST_INVALID", rec.Code, rec.Body)
	}
	if rec.Body.String() == manifest {
		t.Fatal("the unverified bytes reached the client")
	}
}

// An upstream 404 is a 404 in the distribution-spec shape, not a 502.
func TestOCIMirror_UpstreamNotFoundIs404(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	for path, code := range map[string]string{
		"/v2/library/nope/manifests/" + ociDigestOf("m"): "MANIFEST_UNKNOWN",
		"/v2/library/nope/blobs/" + ociDigestOf("b"):     "BLOB_UNKNOWN",
	} {
		rec := serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), code) {
			t.Errorf("%s = %d %s, want a 404 with %s", path, rec.Code, rec.Body, code)
		}
	}
	// A tag the upstream does not have: its own 404 body is relayed, which
	// is plain text here, so the client sees a 404.
	if rec := serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, "/v2/library/nope/manifests/latest", nil)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown tag = %d, want 404", rec.Code)
	}
}

// Writes on a mirror stay refused, and the referrers route takes no writes.
func TestOCIMirror_ReferrersTakeNoWrites(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: "x"})
	req := httptest.NewRequest(http.MethodPut, "/v2/library/alpine/referrers/"+ociDigestOf("m"), strings.NewReader("x"))
	req.Header.Set("Authorization", "Bearer kurra_test")
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""
	if rec := serveOCIHost(deps, reg, req); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT referrers = %d, want 405", rec.Code)
	}
}

func TestOCIParseReferrers(t *testing.T) {
	for path, want := range map[string][3]string{
		"library/alpine/referrers/sha256:abc": {"library/alpine", "sha256:abc", "true"},
		"alpine/referrers/sha256:abc":         {"alpine", "sha256:abc", "true"},
		"library/alpine/referrers/":           {"", "", ""},
		"referrers/sha256:abc":                {"", "", ""},
		"library/alpine/referrers/a/b":        {"", "", ""},
		"library/alpine/tags/list":            {"", "", ""},
	} {
		repo, digest, ok := ociParseReferrers(path)
		if repo != want[0] || digest != want[1] || ok != (want[2] == "true") {
			t.Errorf("ociParseReferrers(%q) = %q, %q, %v", path, repo, digest, ok)
		}
	}
}

func TestOCIRewriteLink(t *testing.T) {
	for in, want := range map[string]string{
		`<https://registry-1.docker.io/v2/library/alpine/tags/list?last=b&n=1&token=x>; rel="next"`: `</v2/library/alpine/tags/list?last=b&n=1>; rel="next"`,
		`</v2/library/alpine/tags/list?n=2&last=z>; rel="next"`:                                     `</v2/library/alpine/tags/list?last=z&n=2>; rel="next"`,
		`</v2/library/alpine/referrers/sha256:abc?artifactType=a%2Fb>; rel="next"`:                  `</v2/library/alpine/referrers/sha256:abc?artifactType=a%2Fb>; rel="next"`,
		`<https://evil.example/steal>; rel="next"`:                                                  "",
		`not a link`: "",
		"":           "",
	} {
		if got := ociRewriteLink(in); got != want {
			t.Errorf("ociRewriteLink(%q) = %q, want %q", in, got, want)
		}
	}
}

// A Helm upstream served by the same handler is not a Docker registry:
// neither the library prefix nor the deny list applies to it.
func TestOCIMirror_HelmUpstreamsAreNotDockerRegistries(t *testing.T) {
	m := ociMirror{Mirror: ocimirror.Mirror{Ecosystem: "helm", Host: "registry-1.docker.io"}}
	if got := ociHubRepo(m, "chart"); got != "chart" {
		t.Errorf("helm upstream repo = %q, want it unchanged", got)
	}
	if m.isDockerRegistry() || m.anonymousHub() {
		t.Error("a helm upstream is not a Docker registry")
	}
}
