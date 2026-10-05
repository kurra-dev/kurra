package cache

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// existsAdapter is a probe-capable adapter over a fake upstream.
type existsAdapter struct {
	httpAdapter
	client *http.Client
}

func (a *existsAdapter) Exists(ctx context.Context, art registry.Artifact, cred *registry.Credential) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url+"/"+art.Name, nil)
	if err != nil {
		return false, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, registry.NewErrUpstreamStatus(art, resp)
}

type fakeUpstreamCreds struct{ secret string }

func (f fakeUpstreamCreds) Resolve(_ context.Context, _, id string) (upstreamcred.Resolved, error) {
	if id == "missing" {
		return upstreamcred.Resolved{}, errors.New("gone")
	}
	return upstreamcred.Resolved{Credential: upstreamcred.Credential{Scheme: "bearer"}, Secret: f.secret}, nil
}

func TestProbeExists_FoundNotFoundAndCredential(t *testing.T) {
	var gotAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization"))
		if r.URL.Path == "/public" {
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	ad := &existsAdapter{httpAdapter: httpAdapter{url: srv.URL}, client: srv.Client()}
	reg := registry.NewManager()
	reg.Register(ad)
	gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	gw.UpstreamCredentials = fakeUpstreamCreds{secret: "s3cret"}
	p := auth.Principal{TenantID: "t1"}
	art := func(n string) registry.Artifact {
		return registry.Artifact{Ecosystem: "npm", Name: n, RegistryID: "r1", UpstreamCredentialID: "c1"}
	}

	if found, err := gw.ProbeExists(context.Background(), p, art("public"), ad); err != nil || !found {
		t.Fatalf("public: found=%v err=%v", found, err)
	}
	if gotAuth.Load() != "Bearer s3cret" {
		t.Fatalf("Authorization = %v, want the mirror's credential", gotAuth.Load())
	}
	if found, err := gw.ProbeExists(context.Background(), p, art("private"), ad); err != nil || found {
		t.Fatalf("private: found=%v err=%v", found, err)
	}

	// A configured credential that cannot be resolved fails closed: the
	// upstream is not contacted anonymously.
	gotAuth.Store("untouched")
	bad := art("public")
	bad.UpstreamCredentialID = "missing"
	if _, err := gw.ProbeExists(context.Background(), p, bad, ad); !errors.Is(err, ErrCredentialUnavailable) {
		t.Fatalf("err = %v, want ErrCredentialUnavailable", err)
	}
	if gotAuth.Load() != "untouched" {
		t.Fatal("the upstream was contacted without the credential")
	}
}

func TestProbeExists_HonoursBackoffAndRateLimit(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	ad := &existsAdapter{httpAdapter: httpAdapter{url: srv.URL}, client: srv.Client()}
	reg := registry.NewManager()
	reg.Register(ad)
	gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	p := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "x"}

	var st *registry.ErrUpstreamStatus
	if _, err := gw.ProbeExists(context.Background(), p, art, ad); !errors.As(err, &st) || st.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("first probe err = %v, want a 429", err)
	}
	var bo *ErrUpstreamBackoff
	if _, err := gw.ProbeExists(context.Background(), p, art, ad); !errors.As(err, &bo) {
		t.Fatalf("second probe err = %v, want ErrUpstreamBackoff", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("upstream hits = %d, want 1: the backoff window must keep the probe away", hits.Load())
	}

	// A probe waits for the per-upstream budget and gives up with its context.
	slow := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0.01, 1))
	other := auth.Principal{TenantID: "t2"}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv2.Close()
	ad2 := &existsAdapter{httpAdapter: httpAdapter{url: srv2.URL}, client: srv2.Client()}
	if _, err := slow.ProbeExists(context.Background(), other, art, ad2); err != nil {
		t.Fatalf("first probe within the burst: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := slow.ProbeExists(ctx, other, art, ad2); err == nil {
		t.Fatal("a probe past the rate limit must wait and give up with its context")
	}
}

func TestProbeExists_AdapterWithoutExistence(t *testing.T) {
	ad := &httpAdapter{}
	gw := New(registry.NewManager(), storagetest.Shared{Store: memstore.New()})
	if _, err := gw.ProbeExists(context.Background(), auth.Principal{TenantID: "t"}, registry.Artifact{Name: "x"}, ad); err == nil {
		t.Fatal("an adapter that cannot probe is an error")
	}
}

func TestMetadataCached_ReflectsLiveFetches(t *testing.T) {
	ad := &fakeMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm", body: `{}`}}
	reg := registry.NewManager()
	reg.Register(ad)
	gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	p := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", RegistryID: "r1"}

	if gw.MetadataCached(p, art) {
		t.Fatal("nothing fetched yet")
	}
	if _, _, _, err := gw.FetchMetadataLive(context.Background(), p, art, ad); err != nil {
		t.Fatal(err)
	}
	if !gw.MetadataCached(p, art) {
		t.Fatal("a fetched packument is a cache record")
	}
	if gw.MetadataCached(auth.Principal{TenantID: "t2"}, art) {
		t.Fatal("another tenant's fetch is not this tenant's record")
	}
	other := art
	other.RegistryID = "r2"
	if gw.MetadataCached(p, other) {
		t.Fatal("another registry's fetch is not this registry's record")
	}
}
