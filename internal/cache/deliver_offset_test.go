package cache

import (
	"context"
	"io"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// rangelessStore is a store that cannot read from an offset: embedding the
// interface hides the memstore's GetRange.
type rangelessStore struct{ storage.Store }

func deliverBody(t *testing.T, gw *Gateway, opts DeliverOptions, adapter *fakeAdapter) (Delivery, string) {
	t.Helper()
	d, err := gw.Deliver(context.Background(), robustnessPrincipal, robustnessArtifact, adapter, opts)
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	b, err := io.ReadAll(d.Body)
	_ = d.Body.Close()
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return d, string(b)
}

func primedGateway(t *testing.T, store storage.Store) (*Gateway, *fakeAdapter) {
	t.Helper()
	adapter := &fakeAdapter{name: "npm", body: "0123456789"}
	gw := robustnessGateway(t, store, adapter)
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatalf("priming fetch: %v", err)
	}
	return gw, adapter
}

func TestDeliver_OffsetStreamsTheTailOfAHit(t *testing.T) {
	gw, adapter := primedGateway(t, memstore.New())

	d, body := deliverBody(t, gw, DeliverOptions{Offset: 4}, adapter)
	if !d.Hit || d.Offset != 4 || body != "456789" {
		t.Fatalf("hit = %v, offset = %d, body = %q; want a hit from 4 with 456789", d.Hit, d.Offset, body)
	}

	d, body = deliverBody(t, gw, DeliverOptions{}, adapter)
	if d.Offset != 0 || body != "0123456789" {
		t.Fatalf("no offset asked: offset = %d, body = %q; want the whole object", d.Offset, body)
	}
}

// A store that cannot read from an offset serves the whole object and says so,
// so the caller does not label it a partial response.
func TestDeliver_OffsetIsIgnoredByAStoreThatCannotReadFromIt(t *testing.T) {
	gw, adapter := primedGateway(t, rangelessStore{memstore.New()})

	d, body := deliverBody(t, gw, DeliverOptions{Offset: 4}, adapter)
	if d.Offset != 0 || body != "0123456789" {
		t.Fatalf("offset = %d, body = %q; want the whole object from 0", d.Offset, body)
	}
}

// A miss is fetched and stored whole; there is nothing cached to resume.
func TestDeliver_OffsetOnAMissServesTheWholeObject(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "0123456789"}
	gw := robustnessGateway(t, memstore.New(), adapter)

	d, body := deliverBody(t, gw, DeliverOptions{Offset: 4}, adapter)
	if d.Hit || d.Offset != 0 || body != "0123456789" {
		t.Fatalf("hit = %v, offset = %d, body = %q; want a miss served whole", d.Hit, d.Offset, body)
	}
}

func TestCachedSize(t *testing.T) {
	gw, _ := primedGateway(t, memstore.New())
	ctx := context.Background()

	size, found, err := gw.CachedSize(ctx, robustnessPrincipal, robustnessArtifact)
	if err != nil || !found || size != 10 {
		t.Fatalf("cached: size = %d, found = %v, err = %v; want 10, true", size, found, err)
	}

	other := robustnessArtifact
	other.Name = "never-fetched"
	size, found, err = gw.CachedSize(ctx, robustnessPrincipal, other)
	if err != nil || found || size != -1 {
		t.Fatalf("missing: size = %d, found = %v, err = %v; want -1, false", size, found, err)
	}
}
