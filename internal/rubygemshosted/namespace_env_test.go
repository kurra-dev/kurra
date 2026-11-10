package rubygemshosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
)

// publicGemBytes are the bytes the fake upstream serves for every public gem;
// the info line's checksum is their sha256, so the mirror accepts them.
const publicGemBytes = "public-gem-bytes"

// upstreamHit is one request a fake upstream received.
type upstreamHit struct {
	Path, Authorization string
}

// fakeUpstream is a fake rubygems.org: it serves the info document and the
// download of the names marked public (in the exact spelling given, as the
// real one looks gems up), a configured status for others and the fixed
// documents the older tests read, and it records the requests it received.
type fakeUpstream struct {
	*httptest.Server
	mu     sync.Mutex
	public map[string]bool
	status map[string]int
	delay  map[string]time.Duration
	hits   []upstreamHit
}

func newFakeUpstream(t testing.TB, total *atomic.Int64) *fakeUpstream {
	t.Helper()
	u := &fakeUpstream{public: map[string]bool{}, status: map[string]int{}, delay: map[string]time.Duration{}}
	sum := sha256.Sum256([]byte(publicGemBytes))
	checksum := hex.EncodeToString(sum[:])
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		total.Add(1)
		var name string
		download := false
		switch {
		case strings.HasPrefix(r.URL.Path, "/info/"):
			name = strings.TrimPrefix(r.URL.Path, "/info/")
		case strings.HasPrefix(r.URL.Path, "/gems/"):
			name, download = strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/gems/"), "-1.0.0.gem"), true
		}
		u.mu.Lock()
		u.hits = append(u.hits, upstreamHit{Path: r.URL.Path, Authorization: r.Header.Get("Authorization")})
		code, forced := u.status[name]
		isPublic := u.public[name]
		wait := u.delay[name]
		var listed []string
		for n := range u.public {
			listed = append(listed, n)
		}
		u.mu.Unlock()
		sort.Strings(listed)
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-r.Context().Done():
				return
			}
		}
		switch {
		case name != "" && forced:
			w.WriteHeader(code)
		case isPublic && download:
			_, _ = w.Write([]byte(publicGemBytes))
		case isPublic:
			fmt.Fprintf(w, "---\n1.0.0 |checksum:%s\n", checksum)
		case r.URL.Path == "/versions":
			body := "created_at: 2026-01-01T00:00:00Z\n---\nkurra-test 0.0.1 deadbeef\nrake 13.0.0 abc\n"
			for _, n := range listed {
				body += n + " 1.0.0 aaaa\n"
			}
			_, _ = w.Write([]byte(body))
		case r.URL.Path == "/names":
			_, _ = w.Write([]byte("---\nkurra-test\nrake\n"))
		case r.URL.Path == "/info/rake":
			_, _ = w.Write([]byte("---\n13.0.0 |checksum:ff\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *fakeUpstream) setPublic(names ...string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, n := range names {
		u.public[n] = true
	}
}

func (u *fakeUpstream) setStatus(name string, code int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if code == 0 {
		delete(u.status, name)
		return
	}
	u.status[name] = code
}

func (u *fakeUpstream) setDelay(name string, d time.Duration) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.delay[name] = d
}

func (u *fakeUpstream) requests() []upstreamHit {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]upstreamHit(nil), u.hits...)
}

func (u *fakeUpstream) hitsFor(path string) int {
	n := 0
	for _, h := range u.requests() {
		if h.Path == path {
			n++
		}
	}
	return n
}

// fakePrefixCache is a catalog.PrefixChecker over keys the test records.
type fakePrefixCache struct {
	mu   sync.Mutex
	keys []string
}

func (f *fakePrefixCache) HasPrefix(_ context.Context, _, prefix string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range f.keys {
		if strings.HasPrefix(k, prefix) {
			return true, nil
		}
	}
	return false, nil
}

// apiAudit collects the events the admin API audits.
type apiAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *apiAudit) Record(_ context.Context, e audit.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

// auditSink forwards the audit logger's writes to the test's recorder; the
// store's read methods are not used.
type auditSink struct {
	audit.Store
	rec *apiAudit
}

func (a auditSink) Record(ctx context.Context, e audit.Event) error { return a.rec.Record(ctx, e) }

// namespaceWiring is what enableNamespace puts on the env.
type namespaceWiring struct {
	reservations reservations.Store
	everHosted   reservations.EverHostedStore
	overrides    reservations.OverrideStore
	denier       *reservations.Denier
	guardrail    *reservations.Guardrail
	prober       *rubygemshosted.Prober
	// fakeEverHosted is set for the in-memory stores only.
	fakeEverHosted *reservationstest.EverHosted
	// audits are the admin API's events; gov the handler's.
	audits *apiAudit
	gov    *govRecorder
	mirror registries.Registry
}

// enableNamespace wires the stores the namespace and trust rules read onto
// the handler and the router's dependencies, with the guardrail asking the
// tenant's mirror registries through the gateway.
func (e *env) enableNamespace(t *testing.T) *namespaceWiring {
	t.Helper()
	n := &namespaceWiring{audits: &apiAudit{}, gov: &govRecorder{}}
	if e.database != nil {
		n.reservations, n.everHosted, n.overrides = reservationspg.New(e.database), reservationspg.NewEverHosted(e.database), reservationspg.NewOverrides(e.database)
	} else {
		n.fakeEverHosted = &reservationstest.EverHosted{}
		n.reservations, n.everHosted, n.overrides = &reservationstest.Reservations{Regs: e.regs}, n.fakeEverHosted, &reservationstest.Overrides{}
	}
	mirror, err := e.deps.Registries.FindBySlug(t.Context(), e.tenant, ecosystem.RubyGems, mirrorSlug)
	if err != nil {
		t.Fatalf("find the mirror: %v", err)
	}
	n.mirror = mirror
	n.denier = reservations.NewDenier(n.reservations, n.everHosted, reservations.WithDenyTTL(0))
	n.prober = &rubygemshosted.Prober{Registries: e.deps.Registries, Gateway: e.deps.Gateway, Client: http.DefaultClient, Timeout: 2 * time.Second}
	if e.database != nil {
		n.prober.Cache = catalogpg.New(e.database)
	}
	n.guardrail = &reservations.Guardrail{
		Probers:    map[ecosystem.Ecosystem]reservations.Prober{ecosystem.RubyGems: n.prober},
		Overrides:  n.overrides,
		EverHosted: n.everHosted,
	}
	e.handler.Reservations, e.handler.EverHosted, e.handler.Guardrail, e.handler.Governance = n.reservations, n.denier, n.guardrail, n.gov

	e.deps.Reservations = n.reservations
	e.deps.EverHosted = n.everHosted
	e.deps.ShadowOverrides = n.overrides
	e.deps.Guardrail = n.guardrail
	e.deps.MirrorDenier = n.denier
	e.deps.DenyInvalidator = n.denier
	e.deps.EverHostedPurgeCheck = reservations.PurgeCheckers{ecosystem.RubyGems: e.handler}
	e.deps.HostedNameFinders = reservations.HostedNameFinders{ecosystem.RubyGems: e.handler}
	e.deps.Audit = audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: n.audits})
	e.namespace = n
	return n
}

var slugCounter atomic.Int64

func uniqueSlug(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, slugCounter.Add(1))
}

// newHosted creates another hosted RubyGems registry of the env's tenant,
// with strict mode off.
func (e *env) newHosted(t *testing.T, slug string) registries.Registry {
	t.Helper()
	if e.database == nil {
		return e.regs.add(registries.Registry{TenantID: e.tenant, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
	}
	off := false
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: e.tenant, Ecosystem: ecosystem.RubyGems, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &off,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r
}

// addMirror adds a RubyGems mirror of the env's tenant to the in-memory
// registries.
func (e *env) addMirror(slug, upstream string) registries.Registry {
	return e.regs.add(registries.Registry{TenantID: e.tenant, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: upstream})
}

// setStrict turns strict mode of a hosted registry on or off.
func (e *env) setStrict(t *testing.T, regID string, on bool) {
	t.Helper()
	var updated registries.Registry
	if e.database != nil {
		var err error
		if updated, err = e.deps.Registries.Update(t.Context(), e.tenant, regID, registries.Update{StrictMode: &on}); err != nil {
			t.Fatalf("set strict mode: %v", err)
		}
	} else {
		e.regs.mu.Lock()
		for i := range e.regs.rows {
			if e.regs.rows[i].ID == regID {
				e.regs.rows[i].StrictMode = &on
				updated = e.regs.rows[i]
			}
		}
		e.regs.mu.Unlock()
	}
	e.deps.RegistryResolver.Invalidate(updated)
}

// apiCall calls the admin API of the env's tenant.
func (e *env) apiCall(router http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, "/api/v1/tenants/"+e.tenant+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// reserveOn reserves pattern on the hosted registry regID as an administrator.
func (e *env) reserveOn(router http.Handler, regID, pattern string, extra map[string]any) *httptest.ResponseRecorder {
	body := map[string]any{"pattern": pattern}
	for k, v := range extra {
		body[k] = v
	}
	return e.apiCall(router, http.MethodPost, "/registries/"+regID+"/reservations", tokenAdmin, body)
}

// auditEvents returns the admin API's events with the action.
func (e *env) auditEvents(action string) []audit.Event {
	e.namespace.audits.mu.Lock()
	defer e.namespace.audits.mu.Unlock()
	var out []audit.Event
	for _, ev := range e.namespace.audits.events {
		if ev.Action == action {
			out = append(out, ev)
		}
	}
	return out
}

// govEvents returns the handler's events with the action as text: the name
// and the metadata as JSON.
func (e *env) govEvents(action string) []string {
	r := e.namespace.gov
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, ev := range r.events {
		if ev.Action == action {
			meta, _ := json.Marshal(ev.Metadata)
			out = append(out, ev.Name+" "+string(meta))
		}
	}
	return out
}

// metaIs reports whether meta holds want under key, compared as JSON.
func metaIs(meta map[string]any, key string, want any) bool {
	got, ok := meta[key]
	if !ok {
		return false
	}
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	return string(g) == string(w)
}

// metaHas reports whether meta's value under key, as text, contains sub.
func metaHas(meta map[string]any, key, sub string) bool {
	got, ok := meta[key]
	return ok && strings.Contains(fmt.Sprint(got), sub)
}

// recordCachedGem makes kurra's own cache records say the mirror once cached
// a .gem of name.
func (e *env) recordCachedGem(t *testing.T, name string) {
	t.Helper()
	n := e.namespace
	file := name + "-1.0.0.gem"
	art := registry.Artifact{Ecosystem: "rubygems", RegistryID: n.mirror.ID, Path: file}
	key := registries.MirrorPrefix(n.mirror) + art.CacheKey()
	if e.database != nil {
		if err := catalogpg.New(e.database).RecordCache(t.Context(), e.tenant, key, art, 1, "a", "b", "c"); err != nil {
			t.Fatal(err)
		}
		return
	}
	cache, ok := n.prober.Cache.(*fakePrefixCache)
	if !ok {
		cache = &fakePrefixCache{}
		n.prober.Cache = cache
	}
	cache.mu.Lock()
	cache.keys = append(cache.keys, key)
	cache.mu.Unlock()
}
