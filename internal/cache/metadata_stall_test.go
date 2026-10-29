package cache

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// httpMetadataAdapter reads its document over HTTP, through the stall guard
// the upstream client applies, as the real adapters do.
type httpMetadataAdapter struct {
	fakeAdapter
	url    string
	client *http.Client
}

func (a *httpMetadataAdapter) FetchMetadata(ctx context.Context, _ registry.Artifact, _ *registry.Credential, _ string) (registry.MetadataResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, registry.DefaultMaxMetadataBytes)
	if err != nil {
		return registry.MetadataResult{}, fmt.Errorf("read metadata: %w", err)
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: "text/plain"}, nil
}

// An upstream that sends a metadata document's headers and then nothing ends
// the flight at the idle timeout: the held copy is served stale, and the next
// request asks the upstream again rather than queueing behind the stall.
func TestFetchMetadataLive_AStalledBodyServesStaleAndFreesTheKey(t *testing.T) {
	var stall atomic.Bool
	var calls atomic.Int64
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !stall.Load() {
			_, _ = w.Write([]byte("good"))
			return
		}
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("par"))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	gw := staleGateway(WithMetadataFreshness(0, 0), WithUpstreamIdleTimeout(100*time.Millisecond))
	ad := &httpMetadataAdapter{fakeAdapter: fakeAdapter{name: "pypi"}, url: srv.URL,
		client: &http.Client{Transport: registry.StallGuard(http.DefaultTransport)}}
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests"}
	p := auth.Principal{TenantID: "t1"}

	if _, err := gw.FetchMetadataLiveStale(context.Background(), p, art, ad); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	stall.Store(true)
	for i := range 2 {
		done := make(chan struct{})
		var res MetadataResponse
		var err error
		go func() {
			defer close(done)
			res, err = gw.FetchMetadataLiveStale(context.Background(), p, art, ad)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatalf("fetch %d is still waiting on a stalled metadata body", i+2)
		}
		if err != nil || !res.Stale || string(res.Body) != "good" {
			t.Fatalf("fetch %d: got %+v, %v; want the held copy, stale", i+2, res, err)
		}
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("upstream asked %d times, want 3: each request after the stall must ask again", got)
	}
}

// The upstream client watches a body only for a request that asked for it.
func TestStallGuard_OnlyForRequestsThatAskForIt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		_, _ = w.Write([]byte("par"))
		w.(http.Flusher).Flush()
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte("tial-body"))
	}))
	defer srv.Close()
	client := &http.Client{Transport: registry.StallGuard(http.DefaultTransport)}
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		stalled bool
	}{
		{"unguarded", context.Background(), false},
		{"guarded", registry.WithBodyIdleTimeout(context.Background(), 50*time.Millisecond), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequestWithContext(tc.ctx, http.MethodGet, srv.URL, nil)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			_, err = registry.ReadAllBounded(resp.Body, -1, 1<<20)
			if got := err == ErrUpstreamStalled; got != tc.stalled {
				t.Fatalf("read error %v; stalled = %v, want %v", err, got, tc.stalled)
			}
		})
	}
}
