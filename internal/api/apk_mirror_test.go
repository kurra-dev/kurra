package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	apkIndexPath = "v3.20/main/x86_64/APKINDEX.tar.gz"
	apkBashPath  = "v3.20/main/x86_64/bash-5.2.26-r0.apk"
	apkEvilPath  = "v3.20/main/x86_64/evil-1.0-r2.apk"
)

// fakeApkUpstream is an Alpine repository with an ETagged index and packages.
type fakeApkUpstream struct {
	srv *httptest.Server

	mu    sync.Mutex
	auths []string
	paths []string
	hits  atomic.Int32
	// pkg, when set, is served at apkBashPath instead of placeholder bytes.
	pkg atomic.Value
}

func newFakeApkUpstream(t *testing.T) *fakeApkUpstream {
	t.Helper()
	u := &fakeApkUpstream{}
	t.Cleanup(registry.ForgetIndexMemos)
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.mu.Lock()
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		u.paths = append(u.paths, r.URL.Path)
		u.mu.Unlock()
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case apkIndexPath:
			w.Header().Set("ETag", `"idx1"`)
			if r.Header.Get("If-None-Match") == `"idx1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_, _ = w.Write([]byte("index-bytes"))
		case apkBashPath, apkEvilPath, "v3.20/main/aarch64/bash-5.2.26-r0.apk", "v3.19/main/x86_64/bash-5.2.26-r0.apk":
			if pkg, ok := u.pkg.Load().([]byte); ok && r.URL.Path == "/"+apkBashPath {
				_, _ = w.Write(pkg)
				return
			}
			_, _ = w.Write([]byte("pkg:" + r.URL.Path))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *fakeApkUpstream) sawAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.auths...)
}

type apkMirrorEnv struct {
	deps    Deps
	storage *memstore.Store
	up      *fakeApkUpstream
	reg     registries.Registry
	store   *fakeRegistryStore
}

func newApkMirrorEnv(t *testing.T, settings map[string]any) *apkMirrorEnv {
	t.Helper()
	store := newFakeRegistryStore()
	creds := &fakeUpstreamCreds{}
	creds.put("t1", "cred-a", "bearer", "secret-a")
	env := &apkMirrorEnv{storage: memstore.New(), up: newFakeApkUpstream(t), store: store}
	reg, err := store.Create(context.Background(), registries.Registry{
		TenantID: "t1", Ecosystem: ecosystem.Apk, Kind: registries.KindMirror, Slug: "alpine", DisplayName: "alpine",
		UpstreamURL: env.up.srv.URL + "/", UpstreamCredentialID: "cred-a", Settings: settings,
	})
	if err != nil {
		t.Fatal(err)
	}
	env.reg = reg
	gw := cache.New(storagetest.Shared{Store: env.storage})
	gw.UpstreamCredentials = creds
	env.deps = Deps{
		Gateway: gw,
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RegistryResolver:     registries.NewResolver(store, registries.WithResolverTTL(time.Hour)),
	}
	return env
}

func (e *apkMirrorEnv) do(method, path string, withAuth bool, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if withAuth {
		req.SetBasicAuth("kurra", "kurra_test")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

func (e *apkMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path, true)
}

func TestApkMirror_IndexIsRelayedAndRevalidates(t *testing.T) {
	env := newApkMirrorEnv(t, nil)
	rec := env.get("/apk/alpine/" + apkIndexPath)
	if rec.Code != http.StatusOK || rec.Body.String() != "index-bytes" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	if rec := env.do(http.MethodGet, "/apk/alpine/"+apkIndexPath, true, "If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d, want 304", rec.Code)
	}
	if rec := env.do(http.MethodHead, "/apk/alpine/"+apkIndexPath, true); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD status = %d, body = %q", rec.Code, rec.Body.String())
	}
	for _, got := range env.up.sawAuth() {
		if got != "Bearer secret-a" {
			t.Fatalf("upstream saw Authorization %q", got)
		}
	}
}

func TestApkMirror_PackageIsCachedAfterTheFirstFetch(t *testing.T) {
	env := newApkMirrorEnv(t, nil)
	for i := 0; i < 2; i++ {
		rec := env.get("/apk/alpine/" + apkBashPath)
		if rec.Code != http.StatusOK || rec.Body.String() != "pkg:/"+apkBashPath {
			t.Fatalf("round %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
	}
	if n := env.up.hits.Load(); n != 1 {
		t.Fatalf("upstream hits = %d, want 1", n)
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.reg.ID), "", 0)
	if err != nil || len(page.Objects) != 1 {
		t.Fatalf("objects = %v, err = %v", page.Objects, err)
	}
}

func TestApkMirror_HeadOnAPackageIs405(t *testing.T) {
	env := newApkMirrorEnv(t, nil)
	rec := env.do(http.MethodHead, "/apk/alpine/"+apkBashPath, true)
	if rec.Code != http.StatusMethodNotAllowed || env.up.hits.Load() != 0 {
		t.Fatalf("status = %d, hits = %d", rec.Code, env.up.hits.Load())
	}
}

func TestApkMirror_DeniedNameIs403(t *testing.T) {
	env := newApkMirrorEnv(t, nil)
	den := &fakeMirrorDenier{}
	den.setDenied("evil")
	env.deps.MirrorDenier = den
	rec := env.get("/apk/alpine/" + apkEvilPath)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if env.up.hits.Load() != 0 {
		t.Fatal("a denied package reached the upstream")
	}
	if rec := env.get("/apk/alpine/" + apkBashPath); rec.Code != http.StatusOK {
		t.Fatalf("allowed package: status = %d", rec.Code)
	}
	var found bool
	for _, c := range den.calls {
		if c.name == "evil" && c.tenantID == "t1" && c.ecosystem == string(ecosystem.Apk) {
			found = true
		}
	}
	if !found {
		t.Fatalf("calls = %+v", den.calls)
	}
}

func TestApkMirror_SettingsAllowlists(t *testing.T) {
	env := newApkMirrorEnv(t, map[string]any{
		"branches":      []any{"v3.20"},
		"repositories":  []any{"main"},
		"architectures": []any{"x86_64"},
	})
	for _, p := range []string{
		"v3.20/main/aarch64/bash-5.2.26-r0.apk",
		"v3.19/main/x86_64/bash-5.2.26-r0.apk",
		"v3.20/community/x86_64/bash-5.2.26-r0.apk",
		"edge/main/x86_64/APKINDEX.tar.gz",
	} {
		if rec := env.get("/apk/alpine/" + p); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", p, rec.Code)
		}
	}
	if n := env.up.hits.Load(); n != 0 {
		t.Fatalf("upstream hits = %d, want 0", n)
	}
	if rec := env.get("/apk/alpine/" + apkBashPath); rec.Code != http.StatusOK {
		t.Fatalf("allowed: status = %d", rec.Code)
	}
}

func TestApkMirror_BadPathsAreNotFoundWithoutAnUpstreamRequest(t *testing.T) {
	env := newApkMirrorEnv(t, nil)
	for _, p := range []string{
		"v3.20/main/x86_64/..%2f..%2fetc%2fpasswd",
		"v3.20/main/x86_64/README",
		"v3.20/main/APKINDEX.tar.gz",
		"v3.20/main/x86_64/extra/APKINDEX.tar.gz",
		"bogus/main/x86_64/APKINDEX.tar.gz",
		"v3.20/main/x86_64/busybox.apk",
		"v3.20/ma%20in/x86_64/APKINDEX.tar.gz",
	} {
		if rec := env.get("/apk/alpine/" + p); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", p, rec.Code)
		}
	}
	for _, p := range []string{"v3.20/../x86_64/APKINDEX.tar.gz", "../APKINDEX.tar.gz"} {
		if rec := env.get("/apk/alpine/" + p); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", p, rec.Code)
		}
	}
	if n := env.up.hits.Load(); n != 0 {
		t.Fatalf("upstream hits = %d, want 0", n)
	}
}

func TestApkMirror_RequiresCredentials(t *testing.T) {
	env := newApkMirrorEnv(t, nil)
	rec := env.do(http.MethodGet, "/apk/alpine/"+apkIndexPath, false)
	if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("status = %d, challenge = %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
	req := httptest.NewRequest(http.MethodGet, "/apk/alpine/"+apkIndexPath, nil)
	req.SetBasicAuth("kurra", "wrong")
	rec = httptest.NewRecorder()
	NewRouter(env.deps).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: status = %d", rec.Code)
	}
	if env.up.hits.Load() != 0 {
		t.Fatal("unauthenticated request reached the upstream")
	}
}

func TestApkMirror_UnknownSlugAndHostedWithoutImplementation(t *testing.T) {
	env := newApkMirrorEnv(t, nil)
	if rec := env.get("/apk/nope/" + apkIndexPath); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown slug: status = %d", rec.Code)
	}
}
