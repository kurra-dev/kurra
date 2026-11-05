package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// httpAdapter fetches from a fake upstream over HTTP, reporting non-200s
// the way real adapters do.
type httpAdapter struct {
	url string
}

func (a *httpAdapter) Name() string { return "npm" }

func (a *httpAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url+"/"+art.Path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, registry.NewErrUpstreamStatus(art, resp)
	}
	return resp.Body, nil
}

func TestGatewayFetch_BacksOffThrottlingUpstream(t *testing.T) {
	var hits atomic.Int32
	throttle := atomic.Bool{}
	throttle.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if throttle.Load() {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	adapter := &httpAdapter{url: srv.URL}
	gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	p := auth.Principal{TenantID: "t1"}
	art := func(n string) registry.Artifact {
		return registry.Artifact{Ecosystem: "npm", Name: n, Version: "1.0.0", Path: n + ".tgz"}
	}

	_, _, err := gw.FetchWithAdapter(context.Background(), p, art("a"), adapter)
	var st *registry.ErrUpstreamStatus
	if !errors.As(err, &st) || st.StatusCode != http.StatusTooManyRequests || st.RetryAfter != 30*time.Second {
		t.Fatalf("first fetch err = %v, want 429 with Retry-After 30s", err)
	}

	// A different artifact on the same upstream must not reach it.
	_, _, err = gw.FetchWithAdapter(context.Background(), p, art("b"), adapter)
	var bo *ErrUpstreamBackoff
	if !errors.As(err, &bo) {
		t.Fatalf("second fetch err = %v, want ErrUpstreamBackoff", err)
	}
	if bo.StatusCode != http.StatusTooManyRequests || bo.RetryAfter < 25*time.Second || bo.RetryAfter > maxBackoff {
		t.Fatalf("backoff = %+v, want 429 and ~30s", bo)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("upstream hits = %d, want 1", got)
	}

	// The throttle is on the shared egress, not on the tenant: another tenant's
	// anonymous fetch from the same upstream waits out the same window instead
	// of drawing its own 429.
	throttle.Store(false)
	if _, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t2"}, art("c"), adapter); !errors.As(err, &bo) {
		t.Fatalf("other tenant, same anonymous upstream: err = %v, want ErrUpstreamBackoff", err)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("upstream hits = %d, want 1: the other tenant reached a throttled upstream", got)
	}
}

// A window nobody has needed for a while is forgotten, so the table does not
// grow with every upstream and credential ever throttled.
func TestBackoff_ExpiredWindowsAreForgotten(t *testing.T) {
	b := newUpstreamBackoff()
	t0 := time.Now()
	for i := range 500 {
		b.note(fmt.Sprint("upstream-", i), http.StatusTooManyRequests, 30*time.Second, t0)
	}
	b.sweep(t0.Add(time.Minute)) // windows have closed, but the escalation count is still remembered
	if n := len(b.m); n != 500 {
		t.Fatalf("%d windows after an early sweep, want all 500 kept", n)
	}
	b.sweep(t0.Add(time.Minute + 2*maxBackoff))
	if n := len(b.m); n != 0 {
		t.Fatalf("%d windows survived the sweep", n)
	}
}

// A burst of throttles inside one window escalates the schedule once; only a
// longer Retry-After extends the window, and the next window escalates again.
func TestBackoff_EscalatesOncePerWindow(t *testing.T) {
	b := newUpstreamBackoff()
	t0 := time.Now()
	for range 5 {
		b.note("k", http.StatusTooManyRequests, 0, t0)
	}
	if st := b.m["k"]; st.fails != 1 {
		t.Fatalf("fails after a burst = %d, want 1", st.fails)
	}
	first := b.m["k"].until
	if left := b.note("k", http.StatusServiceUnavailable, time.Minute, t0.Add(time.Second)); left != time.Minute || b.m["k"].status != http.StatusServiceUnavailable {
		t.Fatalf("a longer Retry-After inside the window: %s left, status %d", left, b.m["k"].status)
	}
	if b.m["k"].fails != 1 || !b.m["k"].until.After(first) {
		t.Fatal("the longer Retry-After escalated or did not extend the window")
	}
	b.note("k", http.StatusTooManyRequests, 0, t0.Add(2*time.Minute))
	if st := b.m["k"]; st.fails != 2 {
		t.Fatalf("fails in the next window = %d, want 2", st.fails)
	}
}

// Recording a throttle sweeps from time to time, so nothing has to run in the
// background.
func TestBackoff_NotingAThrottleSweepsDueWindows(t *testing.T) {
	b := newUpstreamBackoff()
	t0 := time.Now()
	b.note("old", http.StatusTooManyRequests, time.Second, t0)
	b.note("new", http.StatusTooManyRequests, time.Second, t0.Add(time.Minute+3*maxBackoff))
	if _, ok := b.m["old"]; ok {
		t.Fatal("the long-closed window was not swept when a later throttle was noted")
	}
	if _, ok := b.m["new"]; !ok {
		t.Fatal("the new window was lost")
	}
}

// A credential has a rate limit of its own at the upstream, so one tenant's
// credential being throttled leaves another's, and the anonymous path, alone.
func TestBackoff_IsPerCredentialNotPerTenant(t *testing.T) {
	gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	// An adapter that names its upstream host, as the real ones do: that is
	// what lets a credential be told apart.
	adapter := &upstreamHostQuotaAdapter{
		quotaReportingFakeAdapter: quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "npm"}},
		host:                      "registry.example",
	}
	art := func(cred string) registry.Artifact {
		return registry.Artifact{Ecosystem: "npm", Name: "x", Path: "x.tgz", RegistryID: "reg", UpstreamCredentialID: cred}
	}
	throttled := func(a registry.Artifact) error {
		return &registry.ErrUpstreamStatus{Artifact: a, StatusCode: http.StatusTooManyRequests, RetryAfter: time.Minute}
	}

	gw.observeUpstream("t1", art("cred-1"), adapter, throttled(art("cred-1")))
	if err := gw.checkBackoff("t1", art("cred-1"), adapter); !errors.As(err, new(*ErrUpstreamBackoff)) {
		t.Fatalf("the throttled credential: err = %v, want a backoff", err)
	}
	for name, a := range map[string]registry.Artifact{"another credential": art("cred-2"), "no credential": art("")} {
		if err := gw.checkBackoff("t1", a, adapter); err != nil {
			t.Errorf("%s was held back by another credential's window: %v", name, err)
		}
	}
}

func TestGateway_RecordsBackoffAndRateLimitMetrics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()

	adapter := &httpAdapter{url: srv.URL}
	gw := New(storagetest.Shared{Store: memstore.New()}, WithObservability(sdktrace.NewTracerProvider(), mp))
	p := auth.Principal{TenantID: "t1"}
	for _, n := range []string{"a", "b"} {
		_, _, _ = gw.FetchWithAdapter(context.Background(), p, registry.Artifact{Ecosystem: "npm", Name: n, Version: "1.0.0", Path: n + ".tgz"}, adapter)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	events := map[string]int64{}
	for _, dp := range sumDataPoints(t, &rm, "cache.upstream_backoff") {
		ev, _ := attrString(dp, "event")
		events[ev] += dp.Value
	}
	if events["opened"] != 1 || events["rejected"] != 1 {
		t.Fatalf("backoff events = %v, want one opened and one rejected", events)
	}
	found := false
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == "cache.upstream_rate_limit.wait" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("cache.upstream_rate_limit.wait not recorded")
	}
}

func TestBackoffWindow_BoundedAndJittered(t *testing.T) {
	for range 100 {
		if w := backoffWindow(10*time.Second, 1); w < 10*time.Second || w > 12*time.Second {
			t.Fatalf("window %v outside [10s, 12s]", w)
		}
		if w := backoffWindow(24*time.Hour, 1); w > time.Duration(float64(maxBackoff)*(1+backoffJitter))+time.Second {
			t.Fatalf("hostile Retry-After not capped: %v", w)
		}
	}
	if w := backoffWindow(0, 1); w < defaultBackoff {
		t.Fatalf("default window %v < %v", w, defaultBackoff)
	}
	if backoffWindow(0, 3) < 4*defaultBackoff {
		t.Fatal("default window should double per consecutive throttle")
	}
}

func TestUpstreamBackoff_ClearsAfterSuccessAndExpiry(t *testing.T) {
	b := newUpstreamBackoff()
	now := time.Now()
	w := b.note("k", http.StatusServiceUnavailable, 2*time.Second, now)
	if _, st, ok := b.remaining("k", now); !ok || st != http.StatusServiceUnavailable {
		t.Fatal("window should be open")
	}
	if _, _, ok := b.remaining("k", now.Add(w+time.Millisecond)); ok {
		t.Fatal("window should expire")
	}
	b.note("k", http.StatusTooManyRequests, time.Minute, now)
	b.clear("k")
	if _, _, ok := b.remaining("k", now); ok {
		t.Fatal("clear should reopen the upstream")
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"":     0,
		"7":    7 * time.Second,
		"-3":   0,
		"junk": 0,
		now.Add(90 * time.Second).UTC().Format(http.TimeFormat): 90 * time.Second,
		now.Add(-time.Hour).UTC().Format(http.TimeFormat):       0,
	}
	for in, want := range cases {
		if got := registry.ParseRetryAfter(in, now); got != want {
			t.Errorf("ParseRetryAfter(%q) = %v, want %v", in, got, want)
		}
	}
}
