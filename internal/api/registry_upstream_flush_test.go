package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/invalidation"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// memBus is an in-process invalidation.Bus: what one instance publishes
// reaches every other instance at once, never itself.
type memBus struct {
	mu   sync.Mutex
	subs map[*memBusEnd]func(invalidation.Event)
}

type memBusEnd struct {
	bus   *memBus
	ready chan struct{}
}

func (b *memBus) join() *memBusEnd { return &memBusEnd{bus: b, ready: make(chan struct{})} }

func (e *memBusEnd) Publish(_ context.Context, ev invalidation.Event) error {
	e.bus.mu.Lock()
	var others []func(invalidation.Event)
	for end, h := range e.bus.subs {
		if end != e {
			others = append(others, h)
		}
	}
	e.bus.mu.Unlock()
	for _, h := range others {
		h(ev)
	}
	return nil
}

func (e *memBusEnd) Subscribe(ctx context.Context, ready func(), handle func(invalidation.Event)) error {
	e.bus.mu.Lock()
	if e.bus.subs == nil {
		e.bus.subs = map[*memBusEnd]func(invalidation.Event){}
	}
	e.bus.subs[e] = handle
	e.bus.mu.Unlock()
	ready()
	close(e.ready)
	<-ctx.Done()
	e.bus.mu.Lock()
	delete(e.bus.subs, e)
	e.bus.mu.Unlock()
	return nil
}

// flushUpstream is a Maven repository reached at any public address the
// mirrors name: its maven-metadata.xml says which base path it was asked
// through, and requests are counted per base path.
type flushUpstream struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

func newFlushUpstream(t *testing.T) *flushUpstream {
	t.Helper()
	u := &flushUpstream{hits: map[string]int{}}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		u.mu.Lock()
		u.hits[base]++
		u.mu.Unlock()
		if !strings.HasSuffix(r.URL.Path, "/maven-metadata.xml") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<metadata from="` + base + `"/>`))
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *flushUpstream) count(base string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hits[base]
}

// client sends every request to the fake upstream, whatever its host.
func (u *flushUpstream) client() *http.Client {
	addr := u.srv.Listener.Addr().String()
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
}

// flushReplica is one instance: its own resolver, gateway (metadata fresh for
// an hour) and invalidation hub on the shared bus, over the shared store.
type flushReplica struct {
	router http.Handler
}

func wireFlushReplica(t *testing.T, d *Deps, bus *memBus, client *http.Client) {
	t.Helper()
	gw := cache.New(storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(0, 0), cache.WithMetadataFreshness(time.Hour, time.Hour))
	gw.UpstreamCredentials = d.UpstreamCredentials
	res := registries.NewResolver(d.Registries, registries.WithResolverTTL(time.Hour))
	end := bus.join()
	hub := invalidation.NewHub(end, nil)
	hub.SetRegistries(RegistryUpstreamCaches{Resolver: res, Gateway: gw})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go hub.Run(ctx)
	<-end.ready
	d.Gateway, d.RegistryResolver, d.RegistryInvalidator, d.RegistryUpstreamInvalidator = gw, res, res, hub
	d.UpstreamHTTPClient = client
}

type flushEnv struct {
	*registryEnv
	up   *flushUpstream
	a, b flushReplica
}

// newFlushEnv is two instances of one deployment joined by a bus: a serves
// the admin API and both serve Maven.
func newFlushEnv(t *testing.T) *flushEnv {
	t.Helper()
	bus := &memBus{}
	up := newFlushUpstream(t)
	var b Deps
	e := newRegistryEnv(t, func(d *Deps) {
		// The concurrent readers are far past a tenant's default budget, and
		// these tests are about what is read, not admission.
		d.RateLimitDefaultRPS, d.RateLimitDefaultBurst, d.RateLimitDefaultConcurrency = 1e6, 1e6, 1e6
		b = *d
		wireFlushReplica(t, d, bus, up.client())
		wireFlushReplica(t, &b, bus, up.client())
	})
	return &flushEnv{
		registryEnv: e, up: up,
		a: flushReplica{router: e.router},
		b: flushReplica{router: NewRouter(b)},
	}
}

const flushMetaPath = "/org/acme/lib/maven-metadata.xml"

// flushUpstreamRoot is a public address; the replicas' client sends it to the
// fake upstream.
const flushUpstreamRoot = "http://93.184.216.34/"

func (e *flushEnv) metadata(t *testing.T, r flushReplica, slug string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/maven/"+slug+flushMetaPath, nil)
	req.SetBasicAuth("ci", "tok-admin")
	rec := httptest.NewRecorder()
	r.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s on a replica: status = %d, body = %s", slug, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func flushMirror(slug, base string) map[string]any {
	return map[string]any{"ecosystem": "maven", "kind": "mirror", "slug": slug, "upstream_url": flushUpstreamRoot + base}
}

// A mirror pointed at another upstream answers its next metadata request from
// the new upstream on every instance at once, and other mirrors keep what
// they cached.
func TestRegistryUpstreamChange_DropsMetadataOnEveryInstance(t *testing.T) {
	e := newFlushEnv(t)
	central := e.mustCreate(t, flushMirror("central", "old"))
	e.mustCreate(t, flushMirror("other", "other"))
	for _, r := range []flushReplica{e.a, e.b} {
		for _, slug := range []string{"central", "other"} {
			e.metadata(t, r, slug)
			e.metadata(t, r, slug)
		}
	}
	if old, other := e.up.count("old"), e.up.count("other"); old != 2 || other != 2 {
		t.Fatalf("upstream hits: old %d, other %d; want one per instance (the second read is fresh)", old, other)
	}

	rec := e.do(http.MethodPatch, registriesPath+"/"+central.ID, "tok-admin", map[string]any{"upstream_url": flushUpstreamRoot + "new"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH: %d %s", rec.Code, rec.Body.String())
	}
	for name, r := range map[string]flushReplica{"this instance": e.a, "the other instance": e.b} {
		if got := e.metadata(t, r, "central"); !strings.Contains(got, `from="new"`) {
			t.Fatalf("%s served %s after the upstream changed", name, got)
		}
		e.metadata(t, r, "other")
	}
	if old, other := e.up.count("old"), e.up.count("other"); old != 2 || other != 2 {
		t.Fatalf("upstream hits after the change: old %d, other %d; want no more", old, other)
	}
}

// Rotating the secret of the credential a mirror uses drops what it fetched
// with the old one, on every instance.
func TestUpstreamCredentialRotation_DropsMetadataOnEveryInstance(t *testing.T) {
	e := newFlushEnv(t)
	cred := e.boundCred(t, "central", flushUpstreamRoot)
	body := flushMirror("central", "old")
	body["upstream_credential_id"] = cred.ID
	central := e.mustCreate(t, body)
	e.creds.mu.Lock()
	e.creds.refs[cred.ID] = []string{central.ID}
	e.creds.mu.Unlock()
	for _, r := range []flushReplica{e.a, e.b} {
		e.metadata(t, r, "central")
	}

	rec := e.do(http.MethodPatch, "/api/v1/tenants/t1/upstream-credentials/"+cred.ID, "tok-admin", map[string]any{"name": "renamed"})
	if rec.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	for _, r := range []flushReplica{e.a, e.b} {
		e.metadata(t, r, "central")
	}
	if n := e.up.count("old"); n != 2 {
		t.Fatalf("upstream hits after a rename: %d, want 2 (a rename changes nothing fetched)", n)
	}

	rec = e.do(http.MethodPatch, "/api/v1/tenants/t1/upstream-credentials/"+cred.ID, "tok-admin", map[string]any{"secret": testSecret + "-rotated"})
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate: %d %s", rec.Code, rec.Body.String())
	}
	for _, r := range []flushReplica{e.a, e.b} {
		e.metadata(t, r, "central")
	}
	if n := e.up.count("old"); n != 4 {
		t.Fatalf("upstream hits after the rotation: %d, want 4 (each instance asks again)", n)
	}
}

// Reads running while a registry's documents are dropped neither race nor
// keep what they fetched before the drop. Run with -race.
func TestRegistryUpstreamChange_ConcurrentReads(t *testing.T) {
	e := newFlushEnv(t)
	central := e.mustCreate(t, flushMirror("central", "old"))
	e.mustCreate(t, flushMirror("other", "other"))
	var stop atomic.Bool
	var wg sync.WaitGroup
	// A failure below must not leave the readers running into the next test.
	t.Cleanup(func() { stop.Store(true); wg.Wait() })
	for range 8 {
		wg.Go(func() {
			for !stop.Load() {
				for _, r := range []flushReplica{e.a, e.b} {
					for _, slug := range []string{"central", "other"} {
						req := httptest.NewRequest(http.MethodGet, "/maven/"+slug+flushMetaPath, nil)
						req.SetBasicAuth("ci", "tok-admin")
						r.router.ServeHTTP(httptest.NewRecorder(), req)
					}
				}
			}
		})
	}
	for i := range 21 {
		base := []string{"new", "old"}[i%2]
		time.Sleep(time.Millisecond)
		rec := e.do(http.MethodPatch, registriesPath+"/"+central.ID, "tok-admin", map[string]any{"upstream_url": flushUpstreamRoot + base})
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH: %d %s", rec.Code, rec.Body.String())
		}
	}
	stop.Store(true)
	wg.Wait()
	for _, r := range []flushReplica{e.a, e.b} {
		if got := e.metadata(t, r, "central"); !strings.Contains(got, `from="new"`) {
			t.Fatalf("an instance served %s after the change", got)
		}
	}
}
