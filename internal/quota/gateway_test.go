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

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/quota"
	"github.com/kurra-dev/kurra/internal/quota/quotatest"
	"github.com/kurra-dev/kurra/internal/registry"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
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
	quotatest.Seed(t, store, anonymousKey(a), 10, 10)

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
