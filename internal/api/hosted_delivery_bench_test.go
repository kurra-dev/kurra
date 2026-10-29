package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// openCountingStore counts the reads it opens and gives each the round trip
// a remote object store would.
type openCountingStore struct {
	*memstore.Store
	opens *loadtest.Counter
	rtt   time.Duration
}

func (s openCountingStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.opens.Add(1)
	time.Sleep(s.rtt)
	return s.Store.Get(ctx, key)
}

func (s openCountingStore) GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	s.opens.Add(1)
	time.Sleep(s.rtt)
	return s.Store.GetRange(ctx, key, offset)
}

// BenchmarkServeHostedFile_Range serves Range requests for a hosted file: one
// range, and a request listing many small ranges. storage-opens/op is how many
// storage reads each request started.
func BenchmarkServeHostedFile_Range(b *testing.B) {
	gin.SetMode(gin.TestMode)
	const key = "reg-1/objects/blob"
	body := bytes.Repeat([]byte("0123456789abcdef"), 4<<10) // 64 KiB
	opens := &loadtest.Counter{}
	store := openCountingStore{Store: memstore.New(), opens: opens, rtt: 200 * time.Microsecond}
	if _, err := store.Store.Put(context.Background(), key, bytes.NewReader(body)); err != nil {
		b.Fatal(err)
	}
	gw := cache.New(storagetest.Shared{Store: store})
	file := HostedFile{
		Registry: registries.Registry{ID: "reg-1", TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindHosted},
		Artifact: registry.Artifact{Ecosystem: "npm-published", Name: "left-pad", StorageKey: key},
		Name:     "left-pad", Version: "1.0.0", Size: int64(len(body)),
		ETag: `"abc"`, ModTime: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		ContentType: "application/octet-stream", Class: registries.RouteMetadata,
	}
	engine := gin.New()
	engine.GET("/f", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
		ServeHostedFile(c, gw, file, HostedHooks{OwnBlocklistPolicy: true})
	})

	many := make([]string, 64)
	for i := range many {
		many[i] = fmt.Sprintf("%d-%d", i*2, i*2)
	}
	for _, tc := range []struct{ name, spec string }{
		{"single", "bytes=1024-2047"},
		{"multi", "bytes=" + strings.Join(many, ",")},
	} {
		b.Run(tc.name, func(b *testing.B) {
			opens.Reset()
			loadtest.Run(b, 16, func(context.Context) error {
				req := httptest.NewRequest(http.MethodGet, "/f", nil)
				req.Header.Set("Range", tc.spec)
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK && rec.Code != http.StatusPartialContent {
					return fmt.Errorf("status %d", rec.Code)
				}
				return nil
			})
			opens.ReportPerOp(b, "storage-opens/op")
		})
	}
}
