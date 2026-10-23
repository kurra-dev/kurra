package cache

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// panickingPutStore panics as soon as the background write starts reading.
type panickingPutStore struct{ storage.Store }

func (panickingPutStore) Put(context.Context, string, io.Reader) (int64, error) {
	panic("put exploded")
}

// panickingCopyStore stores the staged object, then panics when it is
// promoted.
type panickingCopyStore struct{ *memstore.Store }

func (panickingCopyStore) Copy(context.Context, string, string) error {
	panic("promote exploded")
}

// panicTestGateway returns a direct-mode Gateway over store whose background
// work runs on a group that counts its panics.
func panicTestGateway(t *testing.T, store storage.Store, adapter registry.Adapter) (*Gateway, *safego.Group, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })
	counter, err := safego.PanicCounter(mp)
	if err != nil {
		t.Fatal(err)
	}
	group := safego.NewGroup(slog.New(slog.NewTextHandler(io.Discard, nil)), counter)
	reg := registry.NewManager()
	reg.Register(adapter)
	return New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0), WithGoroutines(group)), group, reader
}

func requireGoroutinePanics(t *testing.T, reader *sdkmetric.ManualReader, name string, want int64) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var got int64
	for _, dp := range sumDataPoints(t, &rm, "goroutine.panics") {
		if n, _ := attrString(dp, "name"); n == name {
			got += dp.Value
		}
	}
	if got != want {
		t.Fatalf("goroutine.panics{name=%q} = %d, want %d", name, got, want)
	}
}

func drain(t *testing.T, g *safego.Group) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := g.Wait(ctx); err != nil {
		t.Fatalf("background work did not finish: %v", err)
	}
}

// The background write is the reader of the pipe the client's download is
// copied into. If it dies, the writer must be released with an error, or the
// download hangs for ever.
func TestFetchDirect_PanicInTheBackgroundPutDoesNotWedgeTheDownload(t *testing.T) {
	mem := memstore.New()
	adapter := &fakeAdapter{name: "npm", body: strings.Repeat("tarball bytes ", 8<<10)}
	gw, group, reader := panicTestGateway(t, panickingPutStore{Store: mem}, adapter)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, _, err := gw.fetchMode(context.Background(), principal, art, adapter, FetchModeDirect)
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, rc)
		read <- err
	}()
	select {
	case err := <-read:
		if !errors.Is(err, errBackgroundPutIncomplete) {
			t.Fatalf("download ended with %v, want %v", err, errBackgroundPutIncomplete)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the download hung after the background write panicked")
	}
	_ = rc.Close()

	drain(t, group)
	requireGoroutinePanics(t, reader, "cache.background_put", 1)
	if mem.Len() != 0 {
		t.Fatalf("a failed download left %d object(s) in the cache", mem.Len())
	}
}

// A panic after the whole body was stored, while the object is promoted to its
// real name, is contained and leaves nothing under that name.
func TestFetchDirect_PanicInPromoteCachesNothing(t *testing.T) {
	mem := memstore.New()
	adapter := &fakeAdapter{name: "npm", body: "tarball bytes"}
	gw, group, reader := panicTestGateway(t, panickingCopyStore{Store: mem}, adapter)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "2.0.0", Path: "left-pad-2.0.0.tgz"}

	rc, _, err := gw.fetchMode(context.Background(), principal, art, adapter, FetchModeDirect)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(rc); err != nil || string(body) != "tarball bytes" {
		t.Fatalf("read = %q, %v; the client's download must not depend on the write", body, err)
	}
	_ = rc.Close()

	drain(t, group)
	requireGoroutinePanics(t, reader, "cache.background_put", 1)
	if ok, _ := mem.Exists(context.Background(), storageKey(principal, art)); ok {
		t.Fatal("an object whose promotion panicked was cached under its real name")
	}
}
