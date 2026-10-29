package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	ocimemory "github.com/kurra-dev/kurra/internal/ociregistry/memory"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// wireOCIHosted serves a hosted Docker registry with the real wire handler
// and engine over in-memory metadata and blob storage, so an upload runs the
// production body path without a database.
type wireOCIHosted struct {
	wire  http.Handler
	store *memstore.Store
}

func newWireOCIHosted() *wireOCIHosted {
	meta, store := ocimemory.New(), memstore.New()
	h := &wireOCIHosted{store: store}
	h.wire = ociwire.NewHandler(ociwire.Options{Engine: func(r *http.Request) (*ociregistry.Engine, error) {
		reg, _ := registries.FromContext(r.Context())
		return ociregistry.New(ociregistry.Config{TenantID: reg.TenantID, RegistryID: reg.ID, Meta: meta, Blobs: ociregistry.NewBlobStore(store)})
	}})
	return h
}

func (h *wireOCIHosted) Serve(c *gin.Context, _ registries.Registry) {
	h.wire.ServeHTTP(c.Writer, c.Request)
}

func ociHostedRegistry() registries.Registry {
	return registries.Registry{
		ID: "44444444-4444-4444-8444-444444444444", TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindHosted,
		Slug: "images", Addressing: registries.AddressingHostname, Hostname: "images.registry.test",
	}
}

// uploadTestDeps is a Deps that lets token "kurra_test" of tenant t1 push to
// the hosted registry, served by hosted.
func uploadTestDeps(hosted OCIHosted) Deps {
	return Deps{
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		OCIHosted:            hosted,
	}
}

// startOCIUploadServer serves NewOCIHostHandler on a real listener for reg,
// as the registry host listener would hand requests to it.
func startOCIUploadServer(tb testing.TB, deps Deps, reg registries.Registry) *httptest.Server {
	tb.Helper()
	h := NewOCIHostHandler(deps)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(registries.NewContext(r.Context(), reg)))
	}))
	tb.Cleanup(srv.Close)
	return srv
}

// newBlobUpload is a monolithic blob upload (POST .../blobs/uploads/?digest=)
// of body to repo.
func newBlobUpload(ctx context.Context, base, repo string, body io.Reader, digest string, size int64) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v2/"+repo+"/blobs/uploads/?digest="+digest, body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "Bearer kurra_test")
	req.Header.Set("Content-Type", "application/octet-stream")
	return req, nil
}

func sha256Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// BenchmarkUploadBody pushes blobs through the OCI host handler on a real
// listener into memory storage: the request body path every upload takes,
// at the sizes of a small file and a large layer.
func BenchmarkUploadBody(b *testing.B) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	for _, size := range []int{64 << 10, 8 << 20} {
		body := bytes.Repeat([]byte("k"), size)
		digest := sha256Digest(body)
		for _, workers := range []int{1, 16, 64} {
			b.Run(fmt.Sprintf("size=%dKiB/workers=%d", size>>10, workers), func(b *testing.B) {
				srv := startOCIUploadServer(b, uploadTestDeps(newWireOCIHosted()), ociHostedRegistry())
				tr := &http.Transport{MaxIdleConnsPerHost: workers, IdleConnTimeout: time.Minute}
				b.Cleanup(tr.CloseIdleConnections)
				client := &http.Client{Transport: tr}
				b.SetBytes(int64(size))
				b.ReportAllocs()
				loadtest.Run(b, workers, func(ctx context.Context) error {
					req, err := newBlobUpload(ctx, srv.URL, "library/app", bytes.NewReader(body), digest, int64(size))
					if err != nil {
						return err
					}
					resp, err := client.Do(req)
					if err != nil {
						return err
					}
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
					if resp.StatusCode != http.StatusCreated {
						return fmt.Errorf("status %d", resp.StatusCode)
					}
					return nil
				})
			})
		}
	}
}
