package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// Every combination of a Docker mirror's blob_fetch_mode, the tenant's
// fetch_mode and an organization pin, the retired direct included, is served
// by the fill: a layer whose bytes do not match the digest it is requested by
// is refused before the first byte (502), never streamed and cut. An
// organization's pin of direct still pins, to the fill.
func TestOCIMirror_StoredDirectModeIsServedByTheFill(t *testing.T) {
	cases := []struct {
		name       string
		mirrorMode string // empty: the mirror sets none
		effective  map[string]any
		lookupErr  error
	}{
		{"nothing set", "", nil, nil},
		{"mirror direct", "direct", nil, nil},
		{"mirror cache_first", "cache_first", nil, nil},
		{"tenant direct, mirror unset", "", map[string]any{"fetch_mode": "direct"}, nil},
		{"tenant docker override direct, mirror cache_first", "cache_first", map[string]any{"fetch_mode_overrides": map[string]any{"docker": "direct"}}, nil},
		{"org pins direct, mirror cache_first", "cache_first", map[string]any{"fetch_mode": "direct"}, nil},
		{"org pins cache_first, mirror direct", "direct", map[string]any{"fetch_mode": "cache_first"}, nil},
		{"settings lookup error, mirror direct", "direct", nil, errors.New("settings unavailable")},
	}
	digest := ociDigestOf("not-the-layer-bytes")
	for _, tc := range cases {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			t.Run(tc.name+"/"+method, func(t *testing.T) {
				stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: "layer-bytes"})
				deps, _, _ := newOCITestDeps(t)
				if tc.effective != nil || tc.lookupErr != nil {
					// The organization's keys are part of the tenant's effective settings.
					deps.Gateway.Settings = fakeSettingsResolver{settings: tc.effective, err: tc.lookupErr}
				}
				reg := ociMirrorRegistry()
				reg.UpstreamCredentialID = ""
				if tc.mirrorMode != "" {
					reg.Settings = map[string]any{"blob_fetch_mode": tc.mirrorMode}
				}

				req := ociGetReq("/v2/library/alpine/blobs/" + digest)
				req.Method = method
				rec, aborted := serveOCIHostAborting(deps, reg, req)
				if aborted || rec.Code != http.StatusBadGateway {
					t.Fatalf("status = %d (aborted %v), want the layer refused before serving (502); body: %s", rec.Code, aborted, rec.Body.String())
				}
				if method == http.MethodGet && !strings.Contains(rec.Body.String(), "DIGEST_INVALID") {
					t.Fatalf("body = %s, want DIGEST_INVALID", rec.Body.String())
				}
			})
		}
	}
}

// heldBlobAdapter serves body once release is closed, counting its fetches.
type heldBlobAdapter struct {
	body    string
	release chan struct{}
	fetches atomic.Int32
}

func (a *heldBlobAdapter) Name() string { return "docker" }

func (a *heldBlobAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	a.fetches.Add(1)
	select {
	case <-a.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return io.NopCloser(strings.NewReader(a.body)), nil
}

// Concurrent pulls of one cold layer from a mirror that stores
// blob_fetch_mode direct, in an organization that pins direct, make one
// upstream fetch, and every client gets the whole layer.
func TestOCIMirror_StoredDirectModeCoalescesConcurrentPulls(t *testing.T) {
	adapter := &heldBlobAdapter{body: "layer-bytes", release: make(chan struct{})}
	stubOCIAdapterFactory(t, adapter)
	deps, _, _ := newOCITestDeps(t)
	deps.Usage = &usagetest.Store{} // safe for concurrent requests
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{"fetch_mode": "direct"}}
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""
	reg.Settings = map[string]any{"blob_fetch_mode": "direct"}
	digest := ociDigestOf("layer-bytes")

	const pulls = 50
	var wg sync.WaitGroup
	codes := make(chan int, pulls)
	bodies := make(chan string, pulls)
	for range pulls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, aborted := serveOCIHostAborting(deps, reg, ociGetReq("/v2/library/alpine/blobs/"+digest))
			if aborted {
				codes <- 0
				return
			}
			codes <- rec.Code
			bodies <- rec.Body.String()
		}()
	}
	for adapter.fetches.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	// Give the other pulls time to join the fill before the upstream answers.
	time.Sleep(50 * time.Millisecond)
	close(adapter.release)
	wg.Wait()
	close(codes)
	close(bodies)
	for code := range codes {
		if code != http.StatusOK {
			t.Fatalf("a pull answered %d, want 200", code)
		}
	}
	for body := range bodies {
		if body != "layer-bytes" {
			t.Fatalf("a pull got %q, want the whole layer", body)
		}
	}
	if n := adapter.fetches.Load(); n != 1 {
		t.Fatalf("upstream fetches = %d, want 1 for %d concurrent pulls", n, pulls)
	}
}
