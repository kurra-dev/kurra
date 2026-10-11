package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

const composerPublicBase = "https://kurra.example.com"

type fakeHostedComposerPublish struct {
	hosted map[string]bool
	err    error
}

func (fakeHostedComposerPublish) ServePath(*gin.Context, registries.Registry, string) bool {
	return false
}

func (fakeHostedComposerPublish) ServeUnsupported(c *gin.Context, _ registries.Registry) {
	c.String(http.StatusMethodNotAllowed, "unsupported")
}

func (f fakeHostedComposerPublish) HostedNames(_ context.Context, _ string, names []string) (map[string]bool, error) {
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

// fakePackagist serves packages.json advertising its own advisory API and
// records every name that API receives.
type fakePackagist struct {
	srv   *httptest.Server
	mu    sync.Mutex
	names []string
	calls int
}

func newFakePackagist(t *testing.T) *fakePackagist {
	t.Helper()
	f := &fakePackagist{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/packages.json":
			_, _ = w.Write([]byte(`{"metadata-url":"/p2/%package%.json","security-advisories":{"metadata":true,"api-url":"` + f.srv.URL + `/api/security-advisories/"}}`))
		case "/api/security-advisories/":
			_ = r.ParseForm()
			f.mu.Lock()
			f.calls++
			for k, vs := range r.Form {
				if strings.HasPrefix(k, "packages") {
					f.names = append(f.names, vs...)
				}
			}
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{"advisories":{"psr/log":[{"advisoryId":"PKSA-1","packageName":"psr/log"}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// composerAdvisoryTestRouter is tenant t1 with a Composer mirror registry
// "packagist" in front of upstreamBase and a hosted registry "hosted".
func composerAdvisoryTestRouter(upstreamBase string, publish ComposerHosted) http.Handler {
	return NewRouter(composerTestDeps(upstreamBase, "", publish))
}

// composerTestDeps is the Deps behind composerAdvisoryTestRouter. A non-empty
// credentialID makes the mirror reference that shared upstream credential.
func composerTestDeps(upstreamBase, credentialID string, publish ComposerHosted) Deps {
	store := newFakeRegistryStore()
	for _, r := range []registries.Registry{
		{TenantID: "t1", Ecosystem: registries.Composer, Kind: registries.KindMirror, Slug: "packagist", DisplayName: "packagist", UpstreamURL: upstreamBase, UpstreamCredentialID: credentialID},
		{TenantID: "t1", Ecosystem: registries.Composer, Kind: registries.KindHosted, Slug: "hosted", DisplayName: "hosted"},
	} {
		if _, err := store.Create(context.Background(), r); err != nil {
			panic(err)
		}
	}
	reg := registry.NewManager()
	return Deps{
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
		RegistryResolver:     registries.NewResolver(store, registries.WithResolverTTL(time.Hour)),
		BaseURL:              composerPublicBase,
		ComposerHosted:       publish,
	}
}

func doComposerRequest(router http.Handler, method, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.SetBasicAuth("token", "kurra_test")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// TestComposerPackagesRoot_AdvisoryURLPointsAtKurra pins that
// Composer POSTs every required name to the repository's
// security-advisories api-url, so it must not name packagist.org.
func TestComposerPackagesRoot_AdvisoryURLPointsAtKurra(t *testing.T) {
	up := newFakePackagist(t)
	router := composerAdvisoryTestRouter(up.srv.URL, nil)

	rec := doComposerRequest(router, http.MethodGet, "/composer/packagist/packages.json", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, up.srv.URL) {
		t.Fatalf("packages.json still names the upstream: %s", body)
	}
	if !strings.Contains(body, `"api-url":"`+composerPublicBase+`/composer/packagist/api/security-advisories/"`) {
		t.Fatalf("api-url not rewritten to kurra: %s", body)
	}
	if !strings.Contains(body, `"metadata":true`) {
		t.Fatalf("metadata flag dropped: %s", body)
	}
}

func TestComposerAdvisories_HostedNamesNeverLeaveKurra(t *testing.T) {
	form := url.Values{"packages[0]": {"acme/secret"}, "packages[1]": {"psr/log"}}

	t.Run("hosted name stripped", func(t *testing.T) {
		up := newFakePackagist(t)
		router := composerAdvisoryTestRouter(up.srv.URL, fakeHostedComposerPublish{hosted: map[string]bool{"acme/secret": true}})

		rec := doComposerRequest(router, http.MethodPost, "/composer/packagist/api/security-advisories/", form)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if strings.Join(up.names, ",") != "psr/log" {
			t.Fatalf("upstream received %v, want only psr/log", up.names)
		}
		if !strings.Contains(rec.Body.String(), "PKSA-1") {
			t.Fatalf("upstream advisories not relayed: %s", rec.Body.String())
		}
	})

	t.Run("only hosted names answered locally", func(t *testing.T) {
		up := newFakePackagist(t)
		router := composerAdvisoryTestRouter(up.srv.URL, fakeHostedComposerPublish{hosted: map[string]bool{"acme/secret": true}})

		rec := doComposerRequest(router, http.MethodPost, "/composer/packagist/api/security-advisories/",
			url.Values{"packages[]": {"acme/secret"}})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if up.calls != 0 {
			t.Fatalf("upstream advisory API called %d times, want 0", up.calls)
		}
		if strings.TrimSpace(rec.Body.String()) != `{"advisories":{}}` {
			t.Fatalf("body = %s, want empty advisories", rec.Body.String())
		}
	})

	t.Run("lookup error fails closed", func(t *testing.T) {
		up := newFakePackagist(t)
		router := composerAdvisoryTestRouter(up.srv.URL, fakeHostedComposerPublish{err: errors.New("db down")})

		rec := doComposerRequest(router, http.MethodPost, "/composer/packagist/api/security-advisories/", form)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		if up.calls != 0 {
			t.Fatalf("upstream advisory API called despite lookup failure")
		}
	})

	t.Run("no publish extension forwards all names", func(t *testing.T) {
		up := newFakePackagist(t)
		router := composerAdvisoryTestRouter(up.srv.URL, nil)

		rec := doComposerRequest(router, http.MethodPost, "/composer/packagist/api/security-advisories/", form)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if len(up.names) != 2 {
			t.Fatalf("upstream received %v, want both names", up.names)
		}
	})
}
