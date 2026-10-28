package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

type hostedMeter struct {
	bytes      int64
	redirected bool
}

// hostedRig serves one stored file through ServeHostedFile on a route of its
// own, the way a hosted ecosystem's handler does.
type hostedRig struct {
	t      *testing.T
	gw     *cache.Gateway
	store  *storagetest.PresignStore
	engine *gin.Engine
	file   HostedFile
	body   []byte
	// hooks are the ecosystem's; failures and meters record what they got.
	ownBlocklist bool
	failures     []error
	meters       []hostedMeter
}

const hostedRigKey = "reg-1/objects/blob"

func newHostedRig(t *testing.T) *hostedRig {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := &hostedRig{t: t, store: storagetest.NewPresignStore(), body: []byte("0123456789abcdef")}
	r.gw = cache.New(storagetest.Shared{Store: r.store})
	r.gw.Delivery = cache.DeliveryConfig{RedirectMinBytes: 1, PresignTTL: time.Minute}
	if _, err := r.store.Put(context.Background(), hostedRigKey, bytes.NewReader(r.body)); err != nil {
		t.Fatalf("seed object: %v", err)
	}
	r.file = HostedFile{
		Registry: registries.Registry{ID: "reg-1", TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindHosted},
		Artifact: registry.Artifact{Ecosystem: "npm-published", Name: "left-pad", StorageKey: hostedRigKey},
		Name:     "left-pad", Version: "1.0.0", Size: int64(len(r.body)),
		ETag: `"abc"`, ModTime: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		ContentType: "application/octet-stream", Class: registries.RouteArtifact,
	}
	r.engine = gin.New()
	r.engine.Any("/f", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
		ServeHostedFile(c, r.gw, r.file, HostedHooks{
			Failed: func(err error) {
				r.failures = append(r.failures, err)
				c.String(http.StatusTeapot, "failed")
			},
			Meter:              func(n int64, redirected bool) { r.meters = append(r.meters, hostedMeter{n, redirected}) },
			OwnBlocklistPolicy: r.ownBlocklist,
		})
	})
	return r
}

func (r *hostedRig) tenantSettings(settings map[string]any) {
	r.gw.Settings = fakeSettingsResolver{settings: settings}
}

func (r *hostedRig) do(method string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/f", nil)
	for k, vs := range header {
		req.Header[k] = vs
	}
	rec := httptest.NewRecorder()
	r.engine.ServeHTTP(rec, req)
	return rec
}

func (r *hostedRig) wantRedirect(rec *httptest.ResponseRecorder) {
	r.t.Helper()
	if rec.Code != http.StatusTemporaryRedirect {
		r.t.Fatalf("status = %d, want 307 (body %q)", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Location"), storagetest.URLFor(hostedRigKey); got != want {
		r.t.Fatalf("Location = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		r.t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if rec.Body.Len() != 0 {
		r.t.Fatalf("a redirect carried a %d byte body", rec.Body.Len())
	}
	if len(r.meters) != 1 || r.meters[0] != (hostedMeter{int64(len(r.body)), true}) {
		r.t.Fatalf("meters = %+v, want one redirect of %d bytes", r.meters, len(r.body))
	}
}

func (r *hostedRig) wantStream(rec *httptest.ResponseRecorder) {
	r.t.Helper()
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), r.body) {
		r.t.Fatalf("status = %d, body %q, want 200 with %q", rec.Code, rec.Body.String(), r.body)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(r.body)) {
		r.t.Fatalf("Content-Length = %q, want %d", got, len(r.body))
	}
	if len(r.store.Presigns()) != 0 {
		r.t.Fatalf("a streamed answer presigned %v", r.store.Presigns())
	}
	if len(r.meters) != 1 || r.meters[0] != (hostedMeter{int64(len(r.body)), false}) {
		r.t.Fatalf("meters = %+v, want one stream of %d bytes", r.meters, len(r.body))
	}
}

var redirectSettings = map[string]any{registries.SettingDeliveryMode: registries.DeliveryRedirect}

func TestServeHostedFile_DeliveryMode(t *testing.T) {
	t.Run("tenant redirect", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		r.wantRedirect(r.do(http.MethodGet, nil))
	})
	t.Run("registry redirect with no tenant setting", func(t *testing.T) {
		r := newHostedRig(t)
		r.file.Registry.Settings = redirectSettings
		r.wantRedirect(r.do(http.MethodGet, nil))
	})
	t.Run("registry proxy beats tenant redirect", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		r.file.Registry.Settings = map[string]any{registries.SettingDeliveryMode: registries.DeliveryProxy}
		r.wantStream(r.do(http.MethodGet, nil))
	})
	t.Run("default is proxy", func(t *testing.T) {
		r := newHostedRig(t)
		r.wantStream(r.do(http.MethodGet, nil))
	})
	t.Run("a file below the minimum streams", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		r.gw.Delivery.RedirectMinBytes = int64(len(r.body)) + 1
		r.wantStream(r.do(http.MethodGet, nil))
	})
	t.Run("a file of exactly the minimum redirects", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		r.gw.Delivery.RedirectMinBytes = int64(len(r.body))
		r.wantRedirect(r.do(http.MethodGet, nil))
	})
	t.Run("a metadata route streams", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		r.file.Class = registries.RouteMetadata
		r.wantStream(r.do(http.MethodGet, nil))
	})
	t.Run("an ecosystem that cannot redirect streams", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		r.file.Registry.Ecosystem = ecosystem.Apk
		r.wantStream(r.do(http.MethodGet, nil))
	})
	t.Run("a store that cannot presign streams", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		r.gw.Buckets = storagetest.Shared{Store: r.store.Store}
		rec := r.do(http.MethodGet, nil)
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), r.body) || rec.Header().Get("Location") != "" {
			t.Fatalf("status = %d, Location %q, body %q, want a streamed 200", rec.Code, rec.Header().Get("Location"), rec.Body.String())
		}
	})
	for _, ua := range []string{
		"npm/10.8.2 node/v20.18.0 linux x64 workspaces/false",
		"pnpm/9.15.0 npm/? node/v24.0.0 linux x64",
		"yarn/4.5.3 npm/? node/v24.0.0 linux x64",
	} {
		t.Run("redirects "+strings.Fields(ua)[0], func(t *testing.T) {
			r := newHostedRig(t)
			r.tenantSettings(redirectSettings)
			r.wantRedirect(r.do(http.MethodGet, http.Header{"User-Agent": {ua}}))
		})
	}
	t.Run("Yarn 1 is streamed to and metered as streamed", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		r.wantStream(r.do(http.MethodGet, http.Header{"User-Agent": {"yarn/1.22.22 npm/? node/v20.18.0 linux x64"}}))
	})
	t.Run("HEAD never redirects", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		rec := r.do(http.MethodHead, nil)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Location") != "" {
			t.Fatalf("HEAD = %d, Location %q, %d byte body", rec.Code, rec.Header().Get("Location"), rec.Body.Len())
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(r.body)) {
			t.Fatalf("HEAD Content-Length = %q, want %d (from the row, not the object)", got, len(r.body))
		}
		if len(r.store.Presigns()) != 0 || len(r.meters) != 0 {
			t.Fatalf("a HEAD presigned %v and metered %+v", r.store.Presigns(), r.meters)
		}
	})
}

func TestServeHostedFile_RangeAndConditional(t *testing.T) {
	t.Run("range in proxy mode", func(t *testing.T) {
		r := newHostedRig(t)
		rec := r.do(http.MethodGet, http.Header{"Range": {"bytes=4-9"}})
		if rec.Code != http.StatusPartialContent || rec.Body.String() != "456789" {
			t.Fatalf("status = %d, body %q, want 206 with 456789", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Range"); got != "bytes 4-9/16" {
			t.Fatalf("Content-Range = %q", got)
		}
		if len(r.meters) != 1 || r.meters[0] != (hostedMeter{6, false}) {
			t.Fatalf("meters = %+v, want the 6 bytes streamed", r.meters)
		}
	})
	t.Run("a suffix range is read from the end", func(t *testing.T) {
		r := newHostedRig(t)
		rec := r.do(http.MethodGet, http.Header{"Range": {"bytes=-3"}})
		if rec.Code != http.StatusPartialContent || rec.Body.String() != "def" {
			t.Fatalf("status = %d, body %q, want 206 with def", rec.Code, rec.Body.String())
		}
	})
	t.Run("an unsatisfiable range is 416", func(t *testing.T) {
		r := newHostedRig(t)
		if rec := r.do(http.MethodGet, http.Header{"Range": {"bytes=99-"}}); rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("status = %d, want 416", rec.Code)
		}
	})
	t.Run("a zero-length suffix range is 416", func(t *testing.T) {
		r := newHostedRig(t)
		rec := r.do(http.MethodGet, http.Header{"Range": {"bytes=-0"}})
		if rec.Code != http.StatusRequestedRangeNotSatisfiable || rec.Header().Get("Content-Range") != "bytes */16" {
			t.Fatalf("status = %d, Content-Range %q, want 416 with bytes */16", rec.Code, rec.Header().Get("Content-Range"))
		}
	})
	t.Run("a zero-length suffix range with a matching If-Range date is 416", func(t *testing.T) {
		r := newHostedRig(t)
		rec := r.do(http.MethodGet, http.Header{
			"Range":    {"bytes=-0"},
			"If-Range": {time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Format(http.TimeFormat)},
		})
		if rec.Code != http.StatusRequestedRangeNotSatisfiable || rec.Header().Get("Content-Range") != "bytes */16" {
			t.Fatalf("status = %d, Content-Range %q, want 416 with bytes */16", rec.Code, rec.Header().Get("Content-Range"))
		}
	})
	t.Run("a zero-length suffix range with a stale If-Range date is answered whole", func(t *testing.T) {
		r := newHostedRig(t)
		rec := r.do(http.MethodGet, http.Header{
			"Range":    {"bytes=-0"},
			"If-Range": {time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat)},
		})
		if rec.Code != http.StatusOK || rec.Body.Len() != 16 {
			t.Fatalf("status = %d, %d byte body, want a whole 200", rec.Code, rec.Body.Len())
		}
	})
	t.Run("a matching ETag is 304 and meters nothing", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		rec := r.do(http.MethodGet, http.Header{"If-None-Match": {`"abc"`}})
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Fatalf("status = %d, %d byte body, want an empty 304", rec.Code, rec.Body.Len())
		}
		if len(r.store.Presigns()) != 0 || len(r.meters) != 0 {
			t.Fatalf("a 304 presigned %v and metered %+v", r.store.Presigns(), r.meters)
		}
	})
	t.Run("validators and Accept-Ranges are sent", func(t *testing.T) {
		r := newHostedRig(t)
		rec := r.do(http.MethodGet, nil)
		if rec.Header().Get("ETag") != `"abc"` || rec.Header().Get("Last-Modified") == "" || rec.Header().Get("Accept-Ranges") != "bytes" ||
			rec.Header().Get("Content-Type") != "application/octet-stream" {
			t.Fatalf("headers = %v", rec.Header())
		}
	})
}

func TestServeHostedFile_Governance(t *testing.T) {
	block := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}}
	for _, mode := range []string{registries.DeliveryProxy, registries.DeliveryRedirect} {
		t.Run("manual block is 451 in "+mode+" mode", func(t *testing.T) {
			r := newHostedRig(t)
			r.tenantSettings(map[string]any{registries.SettingDeliveryMode: mode})
			r.gw.Blocklist = block
			rec := r.do(http.MethodGet, nil)
			if rec.Code != http.StatusUnavailableForLegalReasons {
				t.Fatalf("status = %d, want 451", rec.Code)
			}
			if len(r.store.Presigns()) != 0 || len(r.meters) != 0 {
				t.Fatalf("a refusal presigned %v and metered %+v", r.store.Presigns(), r.meters)
			}
		})
	}
	t.Run("the block is keyed on the registry's ecosystem, name and version", func(t *testing.T) {
		r := newHostedRig(t)
		var got registry.Artifact
		r.gw.Blocklist = blocklistFunc(func(art registry.Artifact) policy.Verdict { got = art; return policy.Verdict{} })
		r.do(http.MethodGet, nil)
		if got.Ecosystem != string(ecosystem.NPM) || got.Name != "left-pad" || got.Version != "1.0.0" {
			t.Fatalf("blocklist asked about %+v, want npm left-pad 1.0.0", got)
		}
		if !got.Hosted {
			t.Fatalf("blocklist asked about %+v, want the artifact marked hosted", got)
		}
	})
	t.Run("a HEAD is refused too", func(t *testing.T) {
		r := newHostedRig(t)
		r.gw.Blocklist = block
		if rec := r.do(http.MethodHead, nil); rec.Code != http.StatusUnavailableForLegalReasons {
			t.Fatalf("HEAD status = %d, want 451", rec.Code)
		}
	})
	t.Run("an ecosystem with its own policy is not refused", func(t *testing.T) {
		r := newHostedRig(t)
		r.ownBlocklist = true
		r.gw.Blocklist = block
		r.wantStream(r.do(http.MethodGet, nil))
	})
	t.Run("a disabled ecosystem is 403 even with its own policy", func(t *testing.T) {
		r := newHostedRig(t)
		r.ownBlocklist = true
		r.tenantSettings(map[string]any{"disabled_ecosystems": []any{string(ecosystem.NPM)}})
		rec := r.do(http.MethodGet, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if len(r.meters) != 0 {
			t.Fatalf("a refusal metered %+v", r.meters)
		}
	})
	t.Run("another ecosystem's disabled setting does not apply", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(map[string]any{"disabled_ecosystems": []any{string(ecosystem.PyPI)}})
		r.wantStream(r.do(http.MethodGet, nil))
	})
}

type blocklistFunc func(registry.Artifact) policy.Verdict

func (f blocklistFunc) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	return f(art), nil
}

func TestServeHostedFile_StorageFailures(t *testing.T) {
	t.Run("a missing object reaches the ecosystem's renderer, before any header of a 200", func(t *testing.T) {
		r := newHostedRig(t)
		r.file.Artifact.StorageKey = "reg-1/objects/missing"
		rec := r.do(http.MethodGet, nil)
		if rec.Code != http.StatusTeapot || len(r.failures) != 1 || !errors.Is(r.failures[0], storage.ErrNotFound) {
			t.Fatalf("status = %d, failures = %v, want the renderer's answer to ErrNotFound", rec.Code, r.failures)
		}
		if rec.Header().Get("ETag") != "" || rec.Header().Get("Accept-Ranges") != "" {
			t.Fatalf("a failure kept the validators: %v", rec.Header())
		}
		if len(r.meters) != 0 {
			t.Fatalf("a failure metered %+v", r.meters)
		}
	})
	t.Run("a HEAD checks the object exists", func(t *testing.T) {
		r := newHostedRig(t)
		r.file.Artifact.StorageKey = "reg-1/objects/missing"
		rec := r.do(http.MethodHead, nil)
		if rec.Code != http.StatusTeapot || len(r.failures) != 1 || !errors.Is(r.failures[0], storage.ErrNotFound) {
			t.Fatalf("status = %d, failures = %v", rec.Code, r.failures)
		}
	})
	t.Run("a tenant without a bucket is the bucket error", func(t *testing.T) {
		r := newHostedRig(t)
		r.gw.Buckets = storagetest.None{}
		rec := r.do(http.MethodGet, nil)
		if rec.Code != http.StatusTeapot || len(r.failures) != 1 || !IsBucketNotConfigured(r.failures[0]) {
			t.Fatalf("status = %d, failures = %v, want ErrBucketNotConfigured", rec.Code, r.failures)
		}
	})
	t.Run("without a renderer the default answers 404, the bucket error or 502", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			prepare func(r *hostedRig)
			status  int
		}{
			{"missing", func(r *hostedRig) { r.file.Artifact.StorageKey = "reg-1/objects/missing" }, http.StatusNotFound},
			{"no bucket", func(r *hostedRig) { r.gw.Buckets = storagetest.None{} }, BucketNotConfiguredStatus},
			{"storage down", func(r *hostedRig) { r.gw.Buckets = storagetest.Shared{Store: failingStore{r.store.Store}} }, http.StatusBadGateway},
		} {
			r := newHostedRig(t)
			tc.prepare(r)
			engine := gin.New()
			engine.GET("/g", func(c *gin.Context) {
				c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
				ServeHostedFile(c, r.gw, r.file, HostedHooks{})
			})
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/g", nil))
			if rec.Code != tc.status {
				t.Fatalf("%s: status = %d, want %d", tc.name, rec.Code, tc.status)
			}
		}
	})
	t.Run("a failed presign streams the file instead", func(t *testing.T) {
		r := newHostedRig(t)
		r.tenantSettings(redirectSettings)
		r.gw.Buckets = storagetest.Shared{Store: brokenPresigner{r.store.Store}}
		rec := r.do(http.MethodGet, nil)
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), r.body) {
			t.Fatalf("status = %d, body %q, want the file streamed", rec.Code, rec.Body.String())
		}
	})
	t.Run("an object shorter than its row is not served as a complete file", func(t *testing.T) {
		r := newHostedRig(t)
		r.file.Size = int64(len(r.body)) + 10
		rec := r.do(http.MethodGet, nil)
		if rec.Body.Len() > len(r.body) {
			t.Fatalf("served %d bytes of a %d byte object", rec.Body.Len(), len(r.body))
		}
	})
}

// failingStore is a store whose reads fail but whose objects exist.
type failingStore struct{ storage.Store }

func (failingStore) Get(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("storage is down")
}

// brokenPresigner is a store that streams but cannot presign.
type brokenPresigner struct{ storage.Store }

func (brokenPresigner) PresignGet(context.Context, string, storage.PresignOptions) (storage.Presigned, error) {
	return storage.Presigned{}, errors.New("presign is down")
}
