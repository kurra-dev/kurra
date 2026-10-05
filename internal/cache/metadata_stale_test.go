package cache

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// outageAdapter serves one good document, then whatever next returns
// (an upstream that goes down after the first request).
type outageAdapter struct {
	fakeAdapter

	mu    sync.Mutex
	calls int
	next  func() (registry.MetadataResult, error)
}

func (a *outageAdapter) FetchMetadata(_ context.Context, _ registry.Artifact, _ *registry.Credential, _ string) (registry.MetadataResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if a.calls == 1 {
		return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte("good"), ContentType: "text/plain"}, nil
	}
	return a.next()
}

func staleGateway(opts ...Option) *Gateway {
	return New(registry.NewManager(), storagetest.Shared{Store: memstore.New()}, append([]Option{WithUpstreamRateLimit(0, 0)}, opts...)...)
}

func status(code int) func() (registry.MetadataResult, error) {
	return func() (registry.MetadataResult, error) {
		return registry.MetadataResult{StatusCode: code, Body: []byte("upstream says no")}, nil
	}
}

func TestFetchMetadataLive_StaleServedOnOutage(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	cases := map[string]func() (registry.MetadataResult, error){
		"503":        status(http.StatusServiceUnavailable),
		"500":        status(http.StatusInternalServerError),
		"429":        status(http.StatusTooManyRequests),
		"connection": func() (registry.MetadataResult, error) { return registry.MetadataResult{}, refused },
		"timeout":    func() (registry.MetadataResult, error) { return registry.MetadataResult{}, context.DeadlineExceeded },
		"typed 5xx error": func() (registry.MetadataResult, error) {
			return registry.MetadataResult{}, &registry.ErrUpstreamStatus{StatusCode: 502}
		},
	}
	for name, next := range cases {
		t.Run(name, func(t *testing.T) {
			gw := staleGateway()
			ad := &outageAdapter{fakeAdapter: fakeAdapter{name: "pypi"}, next: next}
			art := registry.Artifact{Ecosystem: "pypi", Name: "requests"}
			p := auth.Principal{TenantID: "t1"}

			if _, err := gw.FetchMetadataLiveStale(context.Background(), p, art, ad); err != nil {
				t.Fatalf("first fetch: %v", err)
			}
			res, err := gw.FetchMetadataLiveStale(context.Background(), p, art, ad)
			if err != nil {
				t.Fatalf("second fetch during outage: %v", err)
			}
			if res.StatusCode != http.StatusOK || string(res.Body) != "good" || res.ContentType != "text/plain" {
				t.Fatalf("got %d %q %q, want the cached 200", res.StatusCode, res.Body, res.ContentType)
			}
			if !res.Stale {
				t.Fatal("stale copy not marked Stale")
			}

			// The plain entry point serves the cached body too.
			code, body, _, err := gw.FetchMetadataLive(context.Background(), p, art, ad)
			if err != nil || code != http.StatusOK || string(body) != "good" {
				t.Fatalf("FetchMetadataLive during outage: %d %q %v", code, body, err)
			}
		})
	}
}

func TestFetchMetadataLive_NotStaleOnClientErrors(t *testing.T) {
	for _, code := range []int{http.StatusNotFound, http.StatusGone, http.StatusUnauthorized, http.StatusForbidden} {
		gw := staleGateway()
		ad := &outageAdapter{fakeAdapter: fakeAdapter{name: "pypi"}, next: status(code)}
		art := registry.Artifact{Ecosystem: "pypi", Name: "requests"}
		p := auth.Principal{TenantID: "t1"}

		if _, _, _, err := gw.FetchMetadataLive(context.Background(), p, art, ad); err != nil {
			t.Fatal(err)
		}
		res, err := gw.FetchMetadataLiveStale(context.Background(), p, art, ad)
		if err != nil || res.StatusCode != code || res.Stale {
			t.Fatalf("%d: got %d stale=%v err=%v, want the upstream status relayed", code, res.StatusCode, res.Stale, err)
		}

		// The removal dropped the copy: a later outage has nothing to serve.
		ad.next = status(http.StatusServiceUnavailable)
		res, err = gw.FetchMetadataLiveStale(context.Background(), p, art, ad)
		if err != nil || res.StatusCode != http.StatusServiceUnavailable || res.Stale {
			t.Fatalf("%d: removed content served after outage: %d stale=%v err=%v", code, res.StatusCode, res.Stale, err)
		}
	}
}

func TestFetchMetadataLive_NoStaleAcrossTenants(t *testing.T) {
	gw := staleGateway()
	ad := &outageAdapter{fakeAdapter: fakeAdapter{name: "pypi"}, next: status(http.StatusServiceUnavailable)}
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests"}

	if _, _, _, err := gw.FetchMetadataLive(context.Background(), auth.Principal{TenantID: "t1"}, art, ad); err != nil {
		t.Fatal(err)
	}
	res, err := gw.FetchMetadataLiveStale(context.Background(), auth.Principal{TenantID: "t2"}, art, ad)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stale || res.StatusCode != http.StatusServiceUnavailable || string(res.Body) == "good" {
		t.Fatalf("tenant t2 received t1's copy: %+v", res)
	}
}

func TestFetchMetadataLive_StaleBoundedByTTL(t *testing.T) {
	gw := staleGateway(WithMetadataStaleTTL(time.Hour))
	ad := &outageAdapter{fakeAdapter: fakeAdapter{name: "pypi"}, next: status(http.StatusServiceUnavailable)}
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests"}
	p := auth.Principal{TenantID: "t1"}

	if _, _, _, err := gw.FetchMetadataLive(context.Background(), p, art, ad); err != nil {
		t.Fatal(err)
	}
	key := p.TenantID + ":" + art.CacheKey()
	old, _ := gw.metaCache.get(key)

	// Just inside the bound: still served, with a matching Age.
	old.fetchedAt = time.Now().Add(-50 * time.Minute)
	gw.metaCache.set(key, old)
	res, err := gw.FetchMetadataLiveStale(context.Background(), p, art, ad)
	if err != nil || !res.Stale || res.Age < 50*time.Minute {
		t.Fatalf("inside TTL: %+v err=%v", res, err)
	}

	// Beyond it: the failure surfaces.
	old.fetchedAt = time.Now().Add(-2 * time.Hour)
	gw.metaCache.set(key, old)
	res, err = gw.FetchMetadataLiveStale(context.Background(), p, art, ad)
	if err != nil || res.Stale || res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("beyond TTL: %+v err=%v, want the 503", res, err)
	}
}

func TestFetchMetadataLive_StaleDisabledAndErrorsSurface(t *testing.T) {
	gw := staleGateway(WithMetadataStaleTTL(-1))
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	ad := &outageAdapter{fakeAdapter: fakeAdapter{name: "pypi"}, next: func() (registry.MetadataResult, error) { return registry.MetadataResult{}, refused }}
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests"}
	p := auth.Principal{TenantID: "t1"}

	if _, _, _, err := gw.FetchMetadataLive(context.Background(), p, art, ad); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := gw.FetchMetadataLive(context.Background(), p, art, ad); err == nil {
		t.Fatal("stale-serve disabled: want the connection error")
	}
}

func TestFetchMetadataLive_OtherErrorsNotStale(t *testing.T) {
	gw := staleGateway()
	ad := &outageAdapter{fakeAdapter: fakeAdapter{name: "pypi"}, next: func() (registry.MetadataResult, error) {
		return registry.MetadataResult{}, errors.New("rewrite exploded")
	}}
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests"}
	p := auth.Principal{TenantID: "t1"}

	if _, _, _, err := gw.FetchMetadataLive(context.Background(), p, art, ad); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := gw.FetchMetadataLive(context.Background(), p, art, ad); err == nil {
		t.Fatal("non-connection error must not be masked by a stale copy")
	}
}
