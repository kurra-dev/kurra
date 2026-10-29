package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// streamBenchSizes are the body sizes the stream benchmarks send: a typical
// package archive and a container layer.
var streamBenchSizes = []struct {
	name string
	size int
}{
	{"64KiB", 64 << 10},
	{"8MiB", 8 << 20},
}

var streamBenchWorkers = []int{1, 16, 64}

// quietSlog discards log lines for the rest of the benchmark: the request log
// would otherwise split the benchmark's output.
func quietSlog(b *testing.B) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
}

// streamBenchClient keeps one connection per worker, so every request reuses
// a warm connection, as a client pool does.
func streamBenchClient(b *testing.B, workers int) *http.Client {
	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{MaxIdleConnsPerHost: workers, MaxIdleConns: workers, DisableCompression: true},
	}
	b.Cleanup(client.CloseIdleConnections)
	return client
}

// streamBenchGet sends req and reads the whole body, failing on a status
// other than want or a body of another length.
func streamBenchGet(client *http.Client, req *http.Request, want int, length int64) error {
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	n, err := io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	switch {
	case err != nil:
		return err
	case resp.StatusCode != want:
		return fmt.Errorf("status %d", resp.StatusCode)
	case n != length:
		return fmt.Errorf("read %d of %d bytes", n, length)
	}
	return nil
}

// BenchmarkStream_OCIBlob streams a cached OCI blob through the registry
// hostname listener's engine (NewOCIHostHandler, with every middleware it
// installs) on a real loopback server, so the cost of the response path is
// measured end to end: auth, rate limiting, the request log, the copy.
func BenchmarkStream_OCIBlob(b *testing.B) {
	gin.SetMode(gin.TestMode)
	quietSlog(b)
	orig := ociAdapterFactory
	ociAdapterFactory = func(ecosystem.Ecosystem, string) registry.Adapter {
		return &fakeOCIAdapter{ecosystem: "docker"}
	}
	b.Cleanup(func() { ociAdapterFactory = orig })

	deps := Deps{
		Gateway: cache.New(storagetest.Shared{Store: memstore.New()}),
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &usagetest.Store{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	mirrors := newOCITestMirrors()
	mirrors.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: ecosystem.Docker, UpstreamHost: "registry-1.docker.io"}
	srv := httptest.NewServer(ociTestHostRouter(deps, mirrors))
	b.Cleanup(srv.Close)

	for _, sz := range streamBenchSizes {
		blob := bytes.Repeat([]byte{'o'}, sz.size)
		digest := ociDigestOf(string(blob))
		art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/" + digest}
		if _, err := deps.Gateway.PutDirect(context.Background(), auth.Principal{TenantID: "t1"}, art, bytes.NewReader(blob)); err != nil {
			b.Fatal(err)
		}
		url := srv.URL + "/v2/library/alpine/blobs/" + digest
		for _, workers := range streamBenchWorkers {
			b.Run(fmt.Sprintf("size=%s/workers=%d", sz.name, workers), func(b *testing.B) {
				client := streamBenchClient(b, workers)
				b.ReportAllocs()
				b.SetBytes(int64(sz.size))
				loadtest.Run(b, workers, func(ctx context.Context) error {
					req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
					if err != nil {
						return err
					}
					req.Host = "mirror.test"
					req.Header.Set("Authorization", "Bearer kurra_test")
					return streamBenchGet(client, req, http.StatusOK, int64(sz.size))
				})
			})
		}
	}
}

// BenchmarkWriteDeadline is the cost of the rolling write deadline: moving it
// on a loopback TCP connection (what a re-arm does, at most once a second per
// stream), and the check every read and write makes between re-arms.
func BenchmarkWriteDeadline(b *testing.B) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = ln.Close() })
	go func() {
		if c, err := ln.Accept(); err == nil {
			b.Cleanup(func() { _ = c.Close() })
		}
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = conn.Close() })

	b.Run("rearm", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = conn.SetWriteDeadline(time.Now().Add(time.Minute))
		}
	})
	b.Run("check", func(b *testing.B) {
		d := writeDeadline{idle: time.Minute, every: time.Second, armed: time.Now().Add(time.Hour)}
		b.ReportAllocs()
		for b.Loop() {
			d.tick()
		}
	})
}

// streamBenchEngine is an engine with the response-path middleware every
// listener installs.
func streamBenchEngine() *gin.Engine {
	engine := gin.New()
	engine.Use(RequestLogger(), StreamTransfers(Deps{}), AbortConnection(), gin.Recovery())
	return engine
}

// BenchmarkStream_HostedRange answers Range requests for the second half of
// a hosted file through ServeHostedFile on a real loopback server.
func BenchmarkStream_HostedRange(b *testing.B) {
	gin.SetMode(gin.TestMode)
	quietSlog(b)
	store := memstore.New()
	gw := cache.New(storagetest.Shared{Store: store})
	engine := streamBenchEngine()
	files := map[string]HostedFile{}
	engine.GET("/f/:size", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
		ServeHostedFile(c, gw, files[c.Param("size")], HostedHooks{OwnBlocklistPolicy: true})
	})
	for _, sz := range streamBenchSizes {
		key := "reg-1/objects/" + sz.name
		if _, err := store.Put(context.Background(), key, bytes.NewReader(bytes.Repeat([]byte{'h'}, sz.size))); err != nil {
			b.Fatal(err)
		}
		files[sz.name] = HostedFile{
			Registry: registries.Registry{ID: "reg-1", TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindHosted},
			Artifact: registry.Artifact{Ecosystem: "npm-published", Name: "left-pad", StorageKey: key},
			Name:     "left-pad", Version: "1.0.0", Size: int64(sz.size),
			ETag: `"abc"`, ModTime: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
			ContentType: "application/octet-stream", Class: registries.RouteArtifact,
		}
	}
	srv := httptest.NewServer(engine)
	b.Cleanup(srv.Close)

	for _, sz := range streamBenchSizes {
		half := int64(sz.size / 2)
		spec := "bytes=" + strconv.FormatInt(half, 10) + "-"
		url := srv.URL + "/f/" + sz.name
		for _, workers := range streamBenchWorkers {
			b.Run(fmt.Sprintf("size=%s/workers=%d", sz.name, workers), func(b *testing.B) {
				client := streamBenchClient(b, workers)
				b.ReportAllocs()
				b.SetBytes(int64(sz.size) - half)
				loadtest.Run(b, workers, func(ctx context.Context) error {
					req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
					if err != nil {
						return err
					}
					req.Header.Set("Range", spec)
					return streamBenchGet(client, req, http.StatusPartialContent, int64(sz.size)-half)
				})
			})
		}
	}
}
