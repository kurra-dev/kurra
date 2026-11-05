package quota_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/quota"
	"github.com/kurra-dev/kurra/internal/quota/quotatest"
	"github.com/kurra-dev/kurra/internal/registry"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// meteredHub is a registry that allows limit manifest GETs and reports what
// is left on every manifest answer, HEADs included.
type meteredHub struct {
	srv   *httptest.Server
	limit int
	gets  atomic.Int64
	heads atomic.Int64
	// rtt holds each answer back, so requests overlap.
	rtt time.Duration
	// headDigest makes a HEAD name the manifest's digest.
	headDigest bool
}

func newMeteredHub(t *testing.T, limit int) *meteredHub {
	t.Helper()
	h := &meteredHub{limit: limit, headDigest: true}
	h.srv = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.srv.Close)
	return h
}

func hubBody(repo, tag string) ([]byte, string) {
	body := fmt.Appendf(nil, `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","annotations":{"ref":"%s:%s"}}`, repo, tag)
	sum := sha256.Sum256(body)
	return body, "sha256:" + hex.EncodeToString(sum[:])
}

func (h *meteredHub) serve(w http.ResponseWriter, r *http.Request) {
	time.Sleep(h.rtt)
	repo, tag, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	body, digest := hubBody(repo, tag)
	var spent int64
	if r.Method == http.MethodHead {
		h.heads.Add(1)
		spent = h.gets.Load()
	} else {
		spent = h.gets.Add(1)
	}
	left := h.limit - int(spent)
	w.Header().Set("RateLimit-Limit", strconv.Itoa(h.limit)+";w=21600")
	w.Header().Set("RateLimit-Remaining", strconv.Itoa(max(left, 0))+";w=21600")
	if left < 0 {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		if h.headDigest {
			w.Header().Set("Docker-Content-Digest", digest)
		}
		return
	}
	w.Header().Set("Docker-Content-Digest", digest)
	_, _ = w.Write(body)
}

// hubGateway is a gateway in front of h through one anonymous mirror, with the
// quota counted in store.
func hubGateway(t *testing.T, h *meteredHub, store quota.Store, opts ...cache.Option) (*cache.Gateway, *ociregistry.Adapter) {
	t.Helper()
	gw := cache.New(storagetest.Shared{Store: memstore.New()}, opts...)
	gw.Quota = quota.Adapter{Store: store}
	a := ociregistry.New("docker", strings.TrimPrefix(h.srv.URL, "http://"))
	a.Scheme, a.Client = "http", h.srv.Client()
	return gw, a
}

func tagArt(tenant, tag string) registry.Artifact {
	return registry.Artifact{Ecosystem: "docker", Name: tenant + "/app", Path: "manifests/" + tag, RegistryID: "reg-" + tenant}
}

func anonymousKey(a *ociregistry.Adapter) string {
	return "dockerhub-quota:anonymous:" + registry.HostKey(a.UpstreamHost())
}

// Tag pulls sent together never pass the hub's last pull: the units are taken
// as each GET is sent, not when its answer says what is left.
func TestGateway_ConcurrentTagPullsStopAtTheLastPull(t *testing.T) {
	h := newMeteredHub(t, 10)
	h.rtt = 20 * time.Millisecond
	store := quota.NewMemStore()
	gw, a := hubGateway(t, h, store)
	// The gateway reserves at the wall clock, so the seeded window must still
	// be open now; quotatest.Now's would have reset the count.
	now := time.Now()
	quotatest.Settle(t, store, anonymousKey(a), quotatest.Solo, quota.Settlement{
		Now: now, Answer: &quota.Quota{Limit: 10, Remaining: 10, ResetAt: now.Add(time.Hour), ObservedAt: now},
	})

	var ok, refused atomic.Int64
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			_, err := gw.FetchMetadataLiveThrottled(context.Background(), auth.Principal{TenantID: "t1"}, tagArt("t1", "v"+strconv.Itoa(i)), a)
			var exhausted *cache.ErrUpstreamQuotaExhausted
			switch {
			case err == nil:
				ok.Add(1)
			case errors.As(err, &exhausted):
				refused.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if h.gets.Load() != 10 || ok.Load() != 10 || refused.Load() != 30 {
		t.Fatalf("hub sent %d GETs; served %d, refused %d; want 10, 10, 30", h.gets.Load(), ok.Load(), refused.Load())
	}
}

// A tag revalidated with a HEAD sets the count from the HEAD's headers
// without spending a pull.
func TestGateway_ARevalidatingHeadResyncs(t *testing.T) {
	h := newMeteredHub(t, 100)
	h.gets.Store(60) // others on the egress have pulled 60
	store := quota.NewMemStore()
	gw, a := hubGateway(t, h, store)
	key := anonymousKey(a)
	ctx := context.Background()
	if _, err := gw.FetchMetadataLiveThrottled(ctx, auth.Principal{TenantID: "t1"}, tagArt("t1", "latest"), a); err != nil {
		t.Fatal(err)
	}
	if got := quotatest.Remaining(t, store, key); got != 39 {
		t.Fatalf("after the GET, remaining %d, want 39", got)
	}
	h.gets.Store(70)
	if _, err := gw.FetchMetadataLiveThrottled(ctx, auth.Principal{TenantID: "t1"}, tagArt("t1", "latest"), a); err != nil {
		t.Fatal(err)
	}
	if h.heads.Load() != 1 || h.gets.Load() != 70 {
		t.Fatalf("revalidating sent %d HEADs and spent %d pulls", h.heads.Load(), h.gets.Load()-70)
	}
	if got := quotatest.Remaining(t, store, key); got != 30 {
		t.Fatalf("after the HEAD, remaining %d, want 30", got)
	}
}

// holdAtZero seeds key with an answer that said nothing was left, observed ago
// and assumed to last most of a window.
func holdAtZero(t *testing.T, store *quota.MemStore, key string, ago time.Duration) {
	t.Helper()
	now := time.Now()
	quotatest.Settle(t, store, key, quotatest.Solo, quota.Settlement{
		Now: now, Answer: &quota.Quota{Limit: 100, Remaining: 0, ResetAt: now.Add(5 * time.Hour), ObservedAt: now.Add(-ago)},
	})
}

// An anonymous count held at nothing left, unanswered for a while, is read
// again with a HEAD of the manifest a refused pull asked for; pulls the hub
// has freed since are then served.
func TestGateway_AHeldZeroIsReadAgain(t *testing.T) {
	h := newMeteredHub(t, 100)
	store := quota.NewMemStore()
	gw, a := hubGateway(t, h, store)
	holdAtZero(t, store, anonymousKey(a), 10*time.Minute)
	if _, err := gw.FetchMetadataLiveThrottled(context.Background(), auth.Principal{TenantID: "t1"}, tagArt("t1", "latest"), a); err != nil {
		t.Fatalf("a pull after the hub freed pulls = %v, want it served", err)
	}
	if h.heads.Load() != 1 || h.gets.Load() != 1 {
		t.Fatalf("hub got %d HEADs and %d GETs, want 1 and 1", h.heads.Load(), h.gets.Load())
	}
}

// A count held at nothing left is not read again while its answer is recent,
// and a read that finds nothing left is not repeated at once.
func TestGateway_AHeldZeroIsReadAtMostOncePerInterval(t *testing.T) {
	h := newMeteredHub(t, 100)
	h.gets.Store(100)
	store := quota.NewMemStore()
	gw, a := hubGateway(t, h, store)
	fetch := func() error {
		_, err := gw.FetchMetadataLiveThrottled(context.Background(), auth.Principal{TenantID: "t1"}, tagArt("t1", "latest"), a)
		return err
	}
	holdAtZero(t, store, anonymousKey(a), time.Minute)
	if _, ok := errors.AsType[*cache.ErrUpstreamQuotaExhausted](fetch()); !ok || h.heads.Load() != 0 {
		t.Fatalf("a pull a minute after the answer: %d HEADs, want refused without one", h.heads.Load())
	}
	holdAtZero(t, store, anonymousKey(a), 10*time.Minute)
	for range 3 {
		if _, ok := errors.AsType[*cache.ErrUpstreamQuotaExhausted](fetch()); !ok {
			t.Fatal("a pull while the hub has nothing left was not refused")
		}
	}
	if h.heads.Load() != 1 || h.gets.Load() != 100 {
		t.Fatalf("hub got %d HEADs and %d GETs past the limit, want 1 and 0", h.heads.Load(), h.gets.Load()-100)
	}
}

// A tenant refused for its share of an anonymous limit is refused before it
// takes a slot, as quota_share in cache.refused; a credentialed mirror of the
// same hub is not shared.
func TestGateway_ShareRefusalIsCounted(t *testing.T) {
	h := newMeteredHub(t, 4)
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	gw, a := hubGateway(t, h, quota.NewMemStore(), cache.WithObservability(tracenoop.NewTracerProvider(), mp))
	gw.UpstreamCredentials = staticCredentials{}
	ctx := context.Background()
	fetch := func(tenant, tag string) error {
		_, err := gw.FetchMetadataLiveThrottled(ctx, auth.Principal{TenantID: tenant}, tagArt(tenant, tag), a)
		return err
	}
	for _, step := range []struct{ tenant, tag string }{{"a", "1"}, {"b", "1"}, {"a", "2"}} {
		if err := fetch(step.tenant, step.tag); err != nil {
			t.Fatal(err)
		}
	}
	err := fetch("a", "3")
	if exhausted, ok := errors.AsType[*cache.ErrUpstreamQuotaExhausted](err); !ok || !exhausted.Share || exhausted.Artifact.Name != "a/app" {
		t.Fatalf("a's third pull = %v, want refused for its share", err)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatal(err)
	}
	if got := refusedFor(rm, cache.RefusedQuotaShare); got != 1 {
		t.Fatalf("cache.refused{reason=quota_share} = %d, want 1", got)
	}
	if h.gets.Load() != 3 {
		t.Fatalf("hub sent %d GETs, want 3", h.gets.Load())
	}

	paid := tagArt("a", "4")
	paid.UpstreamCredentialID = "cred"
	if _, err := gw.FetchMetadataLiveThrottled(ctx, auth.Principal{TenantID: "a"}, paid, a); err != nil {
		t.Fatalf("a credentialed pull = %v, want it outside the anonymous share", err)
	}
}

// staticCredentials resolves every upstream credential to a bearer token.
type staticCredentials struct{}

func (staticCredentials) Resolve(_ context.Context, _, id string) (upstreamcred.Resolved, error) {
	return upstreamcred.Resolved{Credential: upstreamcred.Credential{ID: id, Scheme: "bearer"}, Secret: "secret-" + id}, nil
}

func refusedFor(rm metricdata.ResourceMetrics, reason string) int64 {
	var n int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			if m.Name != "cache.refused" || !ok {
				continue
			}
			for _, dp := range sum.DataPoints {
				if v, _ := dp.Attributes.Value("reason"); v.AsString() == reason {
					n += dp.Value
				}
			}
		}
	}
	return n
}
