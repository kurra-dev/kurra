package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// digestAdapter publishes each artifact's sha256 in a metadata document whose
// body is just that hex digest, standing in for npm's packument.
type digestAdapter struct {
	fakeAdapter
	metadata    string
	metadataErr error
	metaCalls   int
}

func (a *digestAdapter) FetchMetadata(context.Context, registry.Artifact, *registry.Credential, string) (registry.MetadataResult, error) {
	a.metaCalls++
	if a.metadataErr != nil {
		return registry.MetadataResult{}, a.metadataErr
	}
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(a.metadata), ContentType: "text/plain"}, nil
}

func (a *digestAdapter) DigestMetadata(art registry.Artifact) (registry.Artifact, bool) {
	if art.Path == "" {
		return registry.Artifact{}, false
	}
	meta := art
	meta.Path = ""
	return meta, true
}

func (a *digestAdapter) ExpectedDigests(_ registry.Artifact, body []byte) (string, string) {
	return string(body), ""
}

func digestGateway(t *testing.T, a *digestAdapter) (*Gateway, *memstore.Store) {
	t.Helper()
	store := memstore.New()
	reg := registry.NewManager()
	reg.Register(a)
	return New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0)), store
}

func fetchAll(gw *Gateway, art registry.Artifact, a registry.Adapter, mode FetchMode) (string, bool, error) {
	rc, hit, err := gw.fetchMode(context.Background(), auth.Principal{TenantID: "t1"}, art, a, mode)
	if err != nil {
		return "", hit, err
	}
	defer func() { _ = rc.Close() }()
	body, err := io.ReadAll(rc)
	return string(body), hit, err
}

var digestArt = registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "", Path: "left-pad/-/left-pad-1.0.0.tgz"}

func TestGatewayFetch_HoldsBytesToTheDigestTheMetadataStates(t *testing.T) {
	for _, mode := range []FetchMode{FetchModeCacheFirst, FetchModeDirect} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			a := &digestAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "tampered"}, metadata: sha256Hex("genuine")}
			gw, store := digestGateway(t, a)

			_, _, err := fetchAll(gw, digestArt, a, mode)
			if !errors.Is(err, ErrIntegrity) {
				t.Fatalf("err = %v, want ErrIntegrity", err)
			}
			waitStoreEmpty(t, store)

			// The corrupt copy was never kept: with the upstream fixed, the
			// next fetch goes to the upstream and is stored. A distinct file,
			// so direct mode's asynchronous cleanup of the failed write above
			// cannot race it.
			a.body = "genuine"
			next := digestArt
			next.Path = "left-pad/-/left-pad-1.0.1.tgz"
			body, hit, err := fetchAll(gw, next, a, mode)
			if err != nil || hit || body != "genuine" {
				t.Fatalf("fetch after the fix: body %q, hit %v, err %v", body, hit, err)
			}
			waitStoreLen(t, store, 1)
		})
	}
}

func TestGatewayFetch_NoDigestPublishedMeansNoCheck(t *testing.T) {
	for _, mode := range []FetchMode{FetchModeCacheFirst, FetchModeDirect} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			a := &digestAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "anything"}, metadata: ""}
			gw, store := digestGateway(t, a)
			if body, _, err := fetchAll(gw, digestArt, a, mode); err != nil || body != "anything" {
				t.Fatalf("body %q, err %v", body, err)
			}
			waitStoreLen(t, store, 1)
		})
	}
}

func TestGatewayFetch_DigestLookupFailureRefusesTheFetch(t *testing.T) {
	for _, mode := range []FetchMode{FetchModeCacheFirst, FetchModeDirect} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			a := &digestAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "genuine"}, metadataErr: errors.New("registry unreachable")}
			gw, store := digestGateway(t, a)
			if _, _, err := fetchAll(gw, digestArt, a, mode); err == nil {
				t.Fatal("bytes were fetched with no digest to hold them to")
			}
			if a.calls != 0 {
				t.Errorf("the artifact was fetched %d time(s) before its digest was known", a.calls)
			}
			waitStoreEmpty(t, store)
		})
	}
}

func TestGatewayFetch_RequestDigestWinsAndSkipsTheLookup(t *testing.T) {
	a := &digestAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "genuine"}, metadata: sha256Hex("something else")}
	gw, store := digestGateway(t, a)
	art := digestArt
	art.ExpectedSHA256 = sha256Hex("genuine")
	if body, _, err := fetchAll(gw, art, a, FetchModeCacheFirst); err != nil || body != "genuine" {
		t.Fatalf("body %q, err %v", body, err)
	}
	if a.metaCalls != 0 {
		t.Errorf("metadata fetched %d time(s) though the request carried its digest", a.metaCalls)
	}
	waitStoreLen(t, store, 1)
}

// The packument the client has just fetched is already in memory, and a cache
// hit needs no lookup at all: a download costs no extra upstream request.
func TestGatewayFetch_ReusesCachedMetadataAndSkipsHits(t *testing.T) {
	a := &digestAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "genuine"}, metadata: sha256Hex("genuine")}
	gw, store := digestGateway(t, a)
	principal := auth.Principal{TenantID: "t1"}
	meta, _ := a.DigestMetadata(digestArt)
	if _, err := gw.FetchMetadataLiveStale(context.Background(), principal, meta, a); err != nil {
		t.Fatal(err)
	}
	if a.metaCalls != 1 {
		t.Fatalf("setup fetched metadata %d times", a.metaCalls)
	}

	if _, _, err := fetchAll(gw, digestArt, a, FetchModeCacheFirst); err != nil {
		t.Fatal(err)
	}
	waitStoreLen(t, store, 1)
	if _, hit, err := fetchAll(gw, digestArt, a, FetchModeCacheFirst); err != nil || !hit {
		t.Fatalf("second fetch: hit %v, err %v", hit, err)
	}
	if a.metaCalls != 1 {
		t.Errorf("metadata fetched %d times, want only the client's own request", a.metaCalls)
	}
}

func TestGatewayFetch_AdaptersWithoutDigestsAreUntouched(t *testing.T) {
	a := &fakeAdapter{name: "cargo", body: "bytes"}
	reg := registry.NewManager()
	reg.Register(a)
	store := memstore.New()
	gw := New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
	art := registry.Artifact{Ecosystem: "cargo", Name: "foo", Version: "1.0.0", Path: "foo-1.0.0.crate"}
	if body, _, err := fetchAll(gw, art, a, FetchModeCacheFirst); err != nil || body != "bytes" {
		t.Fatalf("body %q, err %v", body, err)
	}
}
