package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// noPublicEndpointStore is a presigning store configured without a public
// endpoint, as an S3 bucket without one is: it does not presign.
type noPublicEndpointStore struct{ *storagetest.PresignStore }

func (noPublicEndpointStore) CanPresign() bool { return false }

// BenchmarkRedirectDelivery_CachedJar sends GETs for cached 64 KiB jars
// through a Maven mirror whose tenant is in redirect delivery mode, on a
// bucket with a public endpoint and on one without. redirects/op is the share
// answered with a 307, bytes-served/op what kurra streamed itself; errors/op
// is the share answered with anything but 200 or 307.
func BenchmarkRedirectDelivery_CachedJar(b *testing.B) {
	const cachedJars = 64
	for _, tc := range []struct {
		name  string
		store func() storage.Store
	}{
		{"public-endpoint", func() storage.Store { return storagetest.NewPresignStore() }},
		{"no-public-endpoint", func() storage.Store { return noPublicEndpointStore{storagetest.NewPresignStore()} }},
	} {
		for _, workers := range []int{1, 16, 64} {
			b.Run(fmt.Sprintf("%s/workers=%d", tc.name, workers), func(b *testing.B) {
				h, _ := newMavenBench(b, tc.store(), map[string]any{registries.SettingDeliveryMode: registries.DeliveryRedirect})
				for v := range cachedJars {
					if code := redirectBenchGet(h, mavenBenchJarPath(v), nil); code != http.StatusOK && code != http.StatusTemporaryRedirect {
						b.Fatalf("warming jar %d: status %d", v, code)
					}
				}
				var next atomic.Int64
				var redirects, served loadtest.Counter
				loadtest.Run(b, workers, func(context.Context) error {
					switch code := redirectBenchGet(h, mavenBenchJarPath(int(next.Add(1))%cachedJars), &served); code {
					case http.StatusTemporaryRedirect:
						redirects.Add(1)
					case http.StatusOK:
					default:
						return fmt.Errorf("status %d", code)
					}
					return nil
				})
				redirects.ReportPerOp(b, "redirects/op")
				served.ReportPerOp(b, "bytes-served/op")
			})
		}
	}
}

func redirectBenchGet(h http.Handler, path string, served *loadtest.Counter) int {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.SetBasicAuth("ci", "kurra_test")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if served != nil {
		served.Add(int64(rec.Body.Len()))
	}
	return rec.Code
}
