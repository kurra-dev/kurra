package cache

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// statusDigestAdapter is a digestAdapter whose metadata request can answer a
// status other than 200.
type statusDigestAdapter struct {
	digestAdapter
	status int
}

func (a *statusDigestAdapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	if a.status != 0 && a.status != http.StatusOK {
		a.metaCalls++
		return registry.MetadataResult{StatusCode: a.status}, nil
	}
	return a.digestAdapter.FetchMetadata(ctx, art, cred, etag)
}

// listingAdapter's metadata document is a newline separated list of the paths
// it lists; every listed file's digest is the sha256 of "genuine".
type listingAdapter struct{ statusDigestAdapter }

func (a *listingAdapter) ListedDigests(art registry.Artifact, body []byte) (string, string, bool) {
	for _, line := range strings.Split(string(body), "\n") {
		if line == art.Path {
			return sha256Hex("genuine"), "", true
		}
	}
	return "", "", false
}

var _ registry.ListingDigestAdapter = (*listingAdapter)(nil)

func adapterGateway(t *testing.T, a registry.Adapter) (*Gateway, *memstore.Store) {
	t.Helper()
	store := memstore.New()
	reg := registry.NewManager()
	reg.Register(a)
	return New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0)), store
}

func newListingAdapter(listed ...string) *listingAdapter {
	return &listingAdapter{statusDigestAdapter{digestAdapter: digestAdapter{
		fakeAdapter: fakeAdapter{name: "npm", body: "genuine"},
		metadata:    strings.Join(listed, "\n"),
	}}}
}

func TestGatewayFetch_ListingAdapterRefusesAFileTheIndexDoesNotList(t *testing.T) {
	for _, mode := range []FetchMode{FetchModeCacheFirst, FetchModeDirect} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			a := newListingAdapter("left-pad/-/other-1.0.0.tgz")
			gw, store := adapterGateway(t, a)
			_, _, err := fetchAll(gw, digestArt, a, mode)
			var status *registry.ErrUpstreamStatus
			if !errors.As(err, &status) || status.StatusCode != http.StatusNotFound {
				t.Fatalf("err = %v, want a 404", err)
			}
			if a.calls != 0 {
				t.Errorf("the unlisted file was fetched %d time(s)", a.calls)
			}
			if a.metaCalls != 1 {
				t.Errorf("metadata fetched %d times, want one live fetch", a.metaCalls)
			}
			waitStoreEmpty(t, store)
		})
	}
}

func TestGatewayFetch_ListingAdapterHoldsAListedFileToItsDigest(t *testing.T) {
	for _, mode := range []FetchMode{FetchModeCacheFirst, FetchModeDirect} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			a := newListingAdapter(digestArt.Path)
			a.body = "tampered"
			gw, store := adapterGateway(t, a)
			if _, _, err := fetchAll(gw, digestArt, a, mode); !errors.Is(err, ErrIntegrity) {
				t.Fatalf("err = %v, want ErrIntegrity", err)
			}
			waitStoreEmpty(t, store)

			a.body = "genuine"
			next := digestArt
			next.Path = "left-pad/-/left-pad-1.0.1.tgz"
			a.metadata += "\n" + next.Path
			body, _, err := fetchAll(gw, next, a, mode)
			if err != nil || body != "genuine" {
				t.Fatalf("listed file: body %q, err %v", body, err)
			}
		})
	}
}

// A memory copy that does not list a file may predate it: the index is
// revalidated once before the file is refused.
func TestGatewayFetch_ListingAdapterRevalidatesAStaleCopyBeforeRefusing(t *testing.T) {
	principal := auth.Principal{TenantID: "t1"}
	seed := func(t *testing.T, a *listingAdapter, gw *Gateway) {
		t.Helper()
		meta, _ := a.DigestMetadata(digestArt)
		if _, err := gw.FetchMetadataLiveStale(context.Background(), principal, meta, a); err != nil {
			t.Fatal(err)
		}
		if a.metaCalls != 1 {
			t.Fatalf("setup fetched metadata %d times", a.metaCalls)
		}
	}

	t.Run("listed by the live index", func(t *testing.T) {
		a := newListingAdapter("left-pad/-/other-1.0.0.tgz")
		gw, store := adapterGateway(t, a)
		seed(t, a, gw)
		a.metadata = digestArt.Path // the release appeared after the copy was taken
		body, _, err := fetchAll(gw, digestArt, a, FetchModeCacheFirst)
		if err != nil || body != "genuine" {
			t.Fatalf("body %q, err %v", body, err)
		}
		if a.metaCalls != 2 {
			t.Errorf("metadata fetched %d times, want the client's request plus one revalidation", a.metaCalls)
		}
		waitStoreLen(t, store, 1)
	})

	t.Run("still unlisted live", func(t *testing.T) {
		a := newListingAdapter("left-pad/-/other-1.0.0.tgz")
		gw, store := adapterGateway(t, a)
		seed(t, a, gw)
		_, _, err := fetchAll(gw, digestArt, a, FetchModeCacheFirst)
		var status *registry.ErrUpstreamStatus
		if !errors.As(err, &status) || status.StatusCode != http.StatusNotFound {
			t.Fatalf("err = %v, want a 404", err)
		}
		if a.metaCalls != 2 || a.calls != 0 {
			t.Errorf("metadata fetched %d times (want 2), file fetched %d times (want 0)", a.metaCalls, a.calls)
		}
		waitStoreEmpty(t, store)
	})

	t.Run("listed by the copy costs no request", func(t *testing.T) {
		a := newListingAdapter(digestArt.Path)
		gw, store := adapterGateway(t, a)
		seed(t, a, gw)
		if _, _, err := fetchAll(gw, digestArt, a, FetchModeCacheFirst); err != nil {
			t.Fatal(err)
		}
		if a.metaCalls != 1 {
			t.Errorf("metadata fetched %d times, want only the client's own request", a.metaCalls)
		}
		waitStoreLen(t, store, 1)
	})
}

// A missing index is a missing file for a listing adapter only; elsewhere it
// stays the generic lookup failure.
func TestGatewayFetch_MissingIndexIsA404OnlyForAListingAdapter(t *testing.T) {
	for _, code := range []int{http.StatusNotFound, http.StatusGone} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			listing := newListingAdapter(digestArt.Path)
			listing.status = code
			gw, _ := adapterGateway(t, listing)
			_, _, err := fetchAll(gw, digestArt, listing, FetchModeCacheFirst)
			var status *registry.ErrUpstreamStatus
			if !errors.As(err, &status) || status.StatusCode != http.StatusNotFound {
				t.Fatalf("listing adapter: err = %v, want a 404", err)
			}

			plain := &statusDigestAdapter{digestAdapter: digestAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "genuine"}}, status: code}
			gw, _ = adapterGateway(t, plain)
			_, _, err = fetchAll(gw, digestArt, plain, FetchModeCacheFirst)
			if err == nil || errors.As(err, &status) {
				t.Fatalf("plain digest adapter: err = %v, want the generic lookup failure", err)
			}
		})
	}
}
