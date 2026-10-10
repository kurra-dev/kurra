package cache

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// scriptedMetadataAdapter answers each metadata request with the next
// scripted outcome, and the last one again once the script is used up.
type scriptedMetadataAdapter struct {
	fakeAdapter
	calls  atomic.Int32
	script []func() (registry.MetadataResult, error)
}

func (a *scriptedMetadataAdapter) FetchMetadata(context.Context, registry.Artifact, *registry.Credential, string) (registry.MetadataResult, error) {
	i := int(a.calls.Add(1)) - 1
	if i >= len(a.script) {
		i = len(a.script) - 1
	}
	return a.script[i]()
}

func throttled(status int, retryAfter time.Duration) func() (registry.MetadataResult, error) {
	return func() (registry.MetadataResult, error) {
		return registry.MetadataResult{}, &registry.ErrUpstreamStatus{StatusCode: status, RetryAfter: retryAfter}
	}
}

func okDocument(body string) func() (registry.MetadataResult, error) {
	return func() (registry.MetadataResult, error) {
		return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(body), ContentType: "text/xml"}, nil
	}
}

// A throttling answer opens the upstream's backoff window: until it closes
// the upstream is not contacted and the caller is told how long to wait.
func TestFetchMetadataLiveThrottled_BacksOffAfterAThrottle(t *testing.T) {
	gw := staleGateway()
	ad := &scriptedMetadataAdapter{fakeAdapter: fakeAdapter{name: "maven"}, script: []func() (registry.MetadataResult, error){throttled(http.StatusTooManyRequests, 30*time.Second)}}
	art := registry.Artifact{Ecosystem: "maven", Path: "org/x/maven-metadata.xml"}
	p := auth.Principal{TenantID: "t1"}

	_, err := gw.FetchMetadataLiveThrottled(context.Background(), p, art, ad)
	var st *registry.ErrUpstreamStatus
	if !errors.As(err, &st) || st.StatusCode != http.StatusTooManyRequests || st.RetryAfter != 30*time.Second {
		t.Fatalf("first fetch: err = %v, want the upstream's 429 with its Retry-After", err)
	}

	_, err = gw.FetchMetadataLiveThrottled(context.Background(), p, art, ad)
	var backoff *ErrUpstreamBackoff
	if !errors.As(err, &backoff) || backoff.StatusCode != http.StatusTooManyRequests || backoff.RetryAfter < 25*time.Second {
		t.Fatalf("second fetch: err = %v, want a backoff of about 30s", err)
	}
	if n := ad.calls.Load(); n != 1 {
		t.Fatalf("the upstream was contacted %d times, want 1 (none during the window)", n)
	}

	// The window is on the shared egress, not the tenant: another tenant's
	// anonymous request waits it out too instead of drawing a 429 of its own.
	_, err = gw.FetchMetadataLiveThrottled(context.Background(), auth.Principal{TenantID: "t2"}, art, ad)
	if !errors.As(err, &backoff) || ad.calls.Load() != 1 {
		t.Fatalf("tenant t2: err = %v, upstream calls = %d; want it held back by the window without contacting the upstream", err, ad.calls.Load())
	}
}

// During the window a copy fetched earlier is served stale, and the upstream
// is left alone.
func TestFetchMetadataLiveThrottled_ServesStaleDuringTheWindow(t *testing.T) {
	gw := staleGateway()
	ad := &scriptedMetadataAdapter{fakeAdapter: fakeAdapter{name: "maven"}, script: []func() (registry.MetadataResult, error){
		okDocument("<metadata/>"), throttled(http.StatusTooManyRequests, time.Minute),
	}}
	art := registry.Artifact{Ecosystem: "maven", Path: "org/x/maven-metadata.xml"}
	p := auth.Principal{TenantID: "t1"}

	if _, err := gw.FetchMetadataLiveThrottled(context.Background(), p, art, ad); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	for i := 0; i < 3; i++ {
		res, err := gw.FetchMetadataLiveThrottled(context.Background(), p, art, ad)
		if err != nil || !res.Stale || res.StatusCode != http.StatusOK || string(res.Body) != "<metadata/>" {
			t.Fatalf("fetch %d: res = %+v, err = %v, want the stale copy", i+2, res, err)
		}
	}
	if n := ad.calls.Load(); n != 2 {
		t.Fatalf("the upstream was contacted %d times, want 2 (the copy, then the throttle)", n)
	}
}

// The ordinary entry point keeps its behaviour: no window is opened.
func TestFetchMetadataLiveStale_DoesNotOpenAWindow(t *testing.T) {
	gw := staleGateway()
	ad := &scriptedMetadataAdapter{fakeAdapter: fakeAdapter{name: "maven"}, script: []func() (registry.MetadataResult, error){throttled(http.StatusTooManyRequests, time.Minute)}}
	art := registry.Artifact{Ecosystem: "maven", Path: "org/x/maven-metadata.xml"}
	p := auth.Principal{TenantID: "t1"}

	for i := 0; i < 3; i++ {
		_, _ = gw.FetchMetadataLiveStale(context.Background(), p, art, ad)
	}
	if n := ad.calls.Load(); n != 3 {
		t.Fatalf("the upstream was contacted %d times, want 3", n)
	}
}
