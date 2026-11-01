package cache

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// BenchmarkHit_StorageInstrumentation serves a cached file with and without the
// storage instrumentation wrapped around the tenant's store, with tracing and
// metrics recording as they do when enabled: the difference is what the spans
// and the histogram cost a hit.
func BenchmarkHit_StorageInstrumentation(b *testing.B) {
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(tracetest.NewNoopExporter()))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewManualReader()))
	b.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		_ = mp.Shutdown(context.Background())
	})
	for _, instrumented := range []bool{false, true} {
		for _, workers := range []int{1, 64} {
			b.Run(fmt.Sprintf("instrumented=%v/workers=%d", instrumented, workers), func(b *testing.B) {
				var store storage.Store = memstore.New()
				if instrumented {
					store = storage.NewInstrumentedStore(store, tp, mp)
				}
				adapter := &fakeAdapter{name: "npm", body: "tarball"}
				gw := robustnessGateway(b, store, adapter)
				if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
					b.Fatal(err)
				}
				loadtest.Run(b, workers, func(ctx context.Context) error {
					d, err := gw.Deliver(ctx, robustnessPrincipal, robustnessArtifact, adapter, DeliverOptions{})
					if err != nil {
						return err
					}
					_, _ = io.Copy(io.Discard, d.Body)
					return d.Body.Close()
				})
			})
		}
	}
}

// spoolBenchAdapter serves a fixed body and checks every file on its bytes, so
// each miss copies the file to a temp spool for the check to read back. With
// files set, each check also counts the files in dir, the temp directory.
type spoolBenchAdapter struct {
	body  []byte
	dir   string
	files *loadtest.Counter
}

func (a spoolBenchAdapter) Name() string { return "go" }

func (a spoolBenchAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(a.body)), nil
}

func (a spoolBenchAdapter) VerifiesContent(registry.Artifact) bool { return true }
func (a spoolBenchAdapter) VerificationScheme() string             { return registry.SchemeChecksumDatabase }

func (a spoolBenchAdapter) VerifyContent(_ context.Context, _ registry.Artifact, content registry.ContentFile) registry.Verification {
	if _, err := os.ReadFile(content.Path); err != nil {
		return registry.Verification{State: registry.VerificationUnverifiable, Reason: err.Error()}
	}
	if a.files != nil {
		if entries, err := os.ReadDir(a.dir); err == nil {
			a.files.Add(int64(len(entries)))
		}
	}
	return registry.Verification{State: registry.VerificationVerified, Scheme: registry.SchemeChecksumDatabase}
}

// BenchmarkMiss_ContentSpool is a cold miss of a file checked on its bytes:
// fetched, spooled to a temp file, stored, and judged from the spool. With one
// worker, spool-files/op is the temp files a miss holds while it is checked.
func BenchmarkMiss_ContentSpool(b *testing.B) {
	for _, workers := range []int{1, 16} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			dir := b.TempDir()
			b.Setenv("TMPDIR", dir)
			var files loadtest.Counter
			adapter := spoolBenchAdapter{body: bytes.Repeat([]byte("z"), 256<<10), dir: dir}
			if workers == 1 {
				adapter.files = &files
			}
			store := memstore.New()
			gw := robustnessGateway(b, store, adapter)
			gw.Signatures = signature.New(nil)
			var n atomic.Int64
			loadtest.Run(b, workers, func(ctx context.Context) error {
				i := n.Add(1)
				art := registry.Artifact{Ecosystem: "go", Name: fmt.Sprintf("example.com/m%d", i), Version: "v1.0.0", Path: fmt.Sprintf("m%d.zip", i)}
				rc, _, err := gw.FetchWithAdapter(ctx, robustnessPrincipal, art, adapter)
				if err != nil {
					return err
				}
				_, _ = io.Copy(io.Discard, rc)
				_ = rc.Close()
				return store.Delete(ctx, storageKey(robustnessPrincipal, art))
			})
			if adapter.files != nil {
				files.ReportPerOp(b, "spool-files/op")
			}
		})
	}
}
