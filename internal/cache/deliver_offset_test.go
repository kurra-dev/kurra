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

func TestCachedInfo(t *testing.T) {
	gw, _ := primedGateway(t, memstore.New())
	ctx := context.Background()

	info, found, err := gw.CachedInfo(ctx, robustnessPrincipal, robustnessArtifact)
	if err != nil || !found || info.Size != 10 || info.LastModified.IsZero() {
		t.Fatalf("cached: info = %+v, found = %v, err = %v; want size 10 and a modification time", info, found, err)
	}

	other := robustnessArtifact
	other.Name = "never-fetched"
	info, found, err = gw.CachedInfo(ctx, robustnessPrincipal, other)
	if err != nil || found || info.Size != -1 {
		t.Fatalf("missing: info = %+v, found = %v, err = %v; want size -1, not found", info, found, err)
	}
}

// What Deliver returns with the body is the metadata Stat reports: the modification time a resuming client is given
// as its validator. A hit has it with no request of its own; a filled miss carries the commit's size and ETag and the
// modification time storage reports for the committed object, so the same validator holds from the first answer on.
func TestDeliver_CarriesTheObjectMetadataOfAHitAndOfAFilledMiss(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "0123456789"}
	gw := robustnessGateway(t, memstore.New(), adapter)

	miss, _ := deliverBody(t, gw, DeliverOptions{}, adapter)
	stat, found, err := gw.CachedInfo(context.Background(), robustnessPrincipal, robustnessArtifact)
	if err != nil || !found {
		t.Fatalf("CachedInfo: found = %v, err = %v", found, err)
	}
	if miss.Hit || !miss.Info.LastModified.Equal(stat.LastModified) || miss.Info.Size != 10 || miss.Info.ETag == "" {
		t.Fatalf("filled miss: hit = %v, info = %+v; want the commit's size and ETag and the stored modification time %v", miss.Hit, miss.Info, stat.LastModified)
	}

	for _, offset := range []int64{0, 4} {
		hit, _ := deliverBody(t, gw, DeliverOptions{Offset: offset}, adapter)
		if !hit.Hit || !hit.Info.LastModified.Equal(stat.LastModified) {
			t.Fatalf("hit at offset %d: hit = %v, info = %+v; want modification time %v", offset, hit.Hit, hit.Info, stat.LastModified)
		}
	}
}
