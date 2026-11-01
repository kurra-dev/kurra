package cache

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/s3"
)

// bytesAdapter serves body from memory, so its upstream costs nothing.
type bytesAdapter struct {
	body  []byte
	calls loadtest.Counter
}

func (a *bytesAdapter) Name() string { return "npm" }

func (a *bytesAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	a.calls.Add(1)
	return io.NopCloser(bytes.NewReader(a.body)), nil
}

// missArtifact is a cold npm file named after i.
func missArtifact(prefix string, i int64) registry.Artifact {
	name := fmt.Sprintf("%spkg-%d", prefix, i)
	return registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0", Path: name + "-1.0.0.tgz"}
}

// sizeLabel names a size in KiB or MiB.
func sizeLabel(size int64) string {
	if size < 1<<20 {
		return strconv.FormatInt(size>>10, 10) + "KiB"
	}
	return strconv.FormatInt(size>>20, 10) + "MiB"
}

// deliverCold delivers art, reads it to the end and records how long the
// first byte took from start.
func deliverCold(ctx context.Context, gw *Gateway, art registry.Artifact, adapter registry.Adapter, ttfb *loadtest.Latencies, buf []byte) error {
	start := time.Now()
	d, err := gw.Deliver(ctx, robustnessPrincipal, art, adapter, DeliverOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = d.Body.Close() }()
	first := true
	for {
		n, err := d.Body.Read(buf)
		if n > 0 && first {
			ttfb.Record(time.Since(start))
			first = false
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// BenchmarkMiss_Sizes is a cold miss of one file at each size, against a store
// with a 2 ms round trip: what one miss costs in storage requests, and how
// long its client waits for the first byte.
func BenchmarkMiss_Sizes(b *testing.B) {
	for _, size := range []int64{1 << 10, 1 << 20, 16 << 20, 128 << 20} {
		b.Run("size="+sizeLabel(size), func(b *testing.B) {
			store := newCountingStore(2 * time.Millisecond)
			adapter := &bytesAdapter{body: make([]byte, size)}
			gw := robustnessGateway(b, store, adapter)
			var ttfb loadtest.Latencies
			var n atomic.Int64
			buf := make([]byte, 32<<10)
			store.ops.reset()
			b.ReportAllocs()
			loadtest.Run(b, 1, func(ctx context.Context) error {
				art := missArtifact("", n.Add(1))
				if err := deliverCold(ctx, gw, art, adapter, &ttfb, buf); err != nil {
					return err
				}
				// Uncounted: the next miss starts from an empty store.
				return store.Store.Delete(ctx, storageKey(robustnessPrincipal, art))
			})
			ttfb.Report(b, "ttfb")
			store.ops.report(b)
		})
	}
}

// liveS3Config is the rustfs (or other S3) bucket KURRA_TEST_S3_* names, or a
// skip when there is none.
func liveS3Config(b *testing.B) s3.Config {
	b.Helper()
	endpoint := os.Getenv("KURRA_TEST_S3_ENDPOINT")
	if endpoint == "" {
		b.Skip("KURRA_TEST_S3_ENDPOINT not set")
	}
	return s3.Config{
		Bucket:          os.Getenv("KURRA_TEST_S3_BUCKET"),
		Region:          os.Getenv("KURRA_TEST_S3_REGION"),
		Endpoint:        endpoint,
		ForcePathStyle:  true,
		AccessKeyID:     os.Getenv("KURRA_TEST_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("KURRA_TEST_S3_SECRET_ACCESS_KEY"),
	}
}

// liveS3 is a store over the live bucket through a proxy that counts its
// requests, and a store that reaches the bucket directly, for cleaning up
// uncounted.
func liveS3(b *testing.B, cfg s3.Config) (counted, direct storage.Store, ops *storageOps) {
	b.Helper()
	target, err := url.Parse(cfg.Endpoint)
	if err != nil {
		b.Fatal(err)
	}
	ops = &storageOps{}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		countS3Request(ops, r)
		proxy.ServeHTTP(w, r)
	}))
	b.Cleanup(srv.Close)
	ctx := context.Background()
	d, err := s3.New(ctx, cfg)
	if err != nil {
		b.Fatal(err)
	}
	cfg.Endpoint = srv.URL
	c, err := s3.New(ctx, cfg)
	if err != nil {
		b.Fatal(err)
	}
	return c, d, ops
}

// countS3Request counts r under the storage operation it is.
func countS3Request(ops *storageOps, r *http.Request) {
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && q.Has("list-type"):
		ops.list.Add(1)
	case r.Method == http.MethodGet && r.Header.Get("Range") != "":
		ops.getRange.Add(1)
	case r.Method == http.MethodGet:
		ops.get.Add(1)
	case r.Method == http.MethodHead:
		ops.stat.Add(1)
	case r.Method == http.MethodPut && q.Has("partNumber"):
		ops.uploadPart.Add(1)
	case r.Method == http.MethodPut && r.Header.Get("X-Amz-Copy-Source") != "":
		ops.copy.Add(1)
	case r.Method == http.MethodPut:
		ops.put.Add(1)
	case r.Method == http.MethodPost && q.Has("uploads"):
		ops.create.Add(1)
	case r.Method == http.MethodPost && q.Has("uploadId"):
		ops.complete.Add(1)
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		ops.abort.Add(1)
	case r.Method == http.MethodDelete, r.Method == http.MethodPost && q.Has("delete"):
		ops.del.Add(1)
	}
}

// liveRunID keeps one run's keys apart from another's in a shared bucket.
func liveRunID(b *testing.B) string {
	b.Helper()
	var id [6]byte
	_, _ = rand.Read(id[:])
	return "bench-" + hex.EncodeToString(id[:]) + "-"
}

// liveMissRate is how fast the live benchmarks' upstream sends: a fast
// registry CDN.
const liveMissRate = 64 << 20

// partArm is one way of writing a cold miss to the live bucket, named as its
// sub-benchmark.
type partArm struct {
	name string
	cfg  func(*s3.Config)
}

// livePartArms are the part sizes BenchmarkMiss_LiveTTFB compares; "default"
// is what a deployment runs.
func livePartArms() []partArm {
	arms := []partArm{{name: "default", cfg: func(*s3.Config) {}}}
	for _, mib := range []int64{5, 8, 16} {
		arms = append(arms, partArm{name: fmt.Sprintf("%dMiB", mib), cfg: func(c *s3.Config) { c.CommitPartSize = mib << 20 }})
	}
	return arms
}

// BenchmarkMiss_LiveTTFB is a cold miss against the live bucket at each size,
// from an upstream sending at liveMissRate: how long the client waits for its
// first byte, and the storage requests a miss makes.
func BenchmarkMiss_LiveTTFB(b *testing.B) {
	base := liveS3Config(b)
	for _, size := range []int64{1 << 20, 8 << 20, 16 << 20, 64 << 20, 128 << 20} {
		for _, arm := range livePartArms() {
			b.Run(fmt.Sprintf("size=%s/part=%s", sizeLabel(size), arm.name), func(b *testing.B) {
				cfg := base
				arm.cfg(&cfg)
				store, direct, ops := liveS3(b, cfg)
				adapter := &rateAdapter{fakeAdapter: fakeAdapter{name: "npm"}, size: size, rate: liveMissRate}
				gw := robustnessGateway(b, store, adapter)
				prefix := liveRunID(b)
				var ttfb loadtest.Latencies
				var n atomic.Int64
				buf := make([]byte, 32<<10)
				ops.reset()
				loadtest.Run(b, 1, func(ctx context.Context) error {
					art := missArtifact(prefix, n.Add(1))
					err := deliverCold(ctx, gw, art, adapter, &ttfb, buf)
					_ = direct.Delete(context.WithoutCancel(ctx), storageKey(robustnessPrincipal, art))
					return err
				})
				ttfb.Report(b, "ttfb")
				ops.report(b)
			})
		}
	}
}

// BenchmarkMiss_LiveConcurrent128MiB is 8 clients each missing a different
// 128 MiB file against the live bucket, with an upstream that costs nothing:
// how many misses a replica finishes per second when storage is the limit.
func BenchmarkMiss_LiveConcurrent128MiB(b *testing.B) {
	cfg := liveS3Config(b)
	store, direct, ops := liveS3(b, cfg)
	adapter := &bytesAdapter{body: make([]byte, 128<<20)}
	gw := robustnessGateway(b, store, adapter)
	prefix := liveRunID(b)
	var ttfb loadtest.Latencies
	var n atomic.Int64
	ops.reset()
	b.ReportAllocs()
	loadtest.Run(b, 8, func(ctx context.Context) error {
		art := missArtifact(prefix, n.Add(1))
		err := deliverCold(ctx, gw, art, adapter, &ttfb, make([]byte, 32<<10))
		_ = direct.Delete(context.WithoutCancel(ctx), storageKey(robustnessPrincipal, art))
		return err
	})
	ttfb.Report(b, "ttfb")
	ops.report(b)
}
