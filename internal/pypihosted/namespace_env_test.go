package pypihosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
)

// upstreamHit is one request a fake upstream received.
type upstreamHit struct {
	Path, Authorization, Accept string
}

// fakeUpstream is a fake PyPI index: it serves a project's index (200) and a
// file for the names marked public, answers a configured status for others
// and 404 for everything else, and records the requests it received.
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
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		total.Add(1)
		var name string
		file := false
		switch {
		case strings.HasPrefix(r.URL.Path, "/simple/"):
			name = strings.Trim(strings.TrimPrefix(r.URL.Path, "/simple/"), "/")
		case strings.HasPrefix(r.URL.Path, "/packages/"):
			name, file = strings.Split(strings.TrimPrefix(r.URL.Path, "/packages/"), "/")[0], true
		}
		u.mu.Lock()
		u.hits = append(u.hits, upstreamHit{Path: r.URL.Path, Authorization: r.Header.Get("Authorization"), Accept: r.Header.Get("Accept")})
		code, forced := u.status[name]
		isPublic := u.public[name]
		wait := u.delay[name]
		u.mu.Unlock()
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-r.Context().Done():
				return
			}
		}
		switch {
		case forced:
			w.WriteHeader(code)
		case isPublic && file:
			_, _ = w.Write([]byte("public-file-bytes"))
		case isPublic:
			w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
			fmt.Fprintf(w, `{"meta":{"api-version":"1.1"},"name":%q,"files":[{"filename":"%s-1.0.0.tar.gz","url":"%s/packages/%s/%s-1.0.0.tar.gz","hashes":{}}]}`,
				name, name, u.URL, name, name)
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

// recordingAudit collects the events the admin API audits.
type recordingAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recordingAudit) Record(_ context.Context, e audit.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

// auditSink forwards the audit logger's writes to the test's recorder; the
// store's read methods are not used.
type auditSink struct {
	audit.Store
	rec *recordingAudit
}

func (a auditSink) Record(ctx context.Context, e audit.Event) error { return a.rec.Record(ctx, e) }

// namespaceWiring is what enableNamespace puts on the env.
type namespaceWiring struct {
	reservations reservations.Store
	everHosted   reservations.EverHostedStore
	overrides    reservations.OverrideStore
	denier       *reservations.Denier
	guardrail    *reservations.Guardrail
	prober       *pypihosted.Prober
	// fakeEverHosted is set for the in-memory stores only.
	fakeEverHosted *reservationstest.EverHosted
	// audits are the admin API's events; gov the handler's.
	audits *recordingAudit
	gov    *fakeGovernance
	mirror registries.Registry
}

// enableNamespace wires the stores the namespace and trust rules read onto
// the handler and the router's dependencies, with the guardrail asking the
// tenant's mirror registries through the gateway.
func (e *env) enableNamespace(t *testing.T) *namespaceWiring {
	t.Helper()
	n := &namespaceWiring{audits: &recordingAudit{}, gov: &fakeGovernance{}}
	if e.database != nil {
		n.reservations, n.everHosted, n.overrides = reservationspg.New(e.database), reservationspg.NewEverHosted(e.database), reservationspg.NewOverrides(e.database)
		mirror, err := e.deps.Registries.Create(t.Context(), registries.Registry{
			TenantID: e.tenant, Ecosystem: ecosystem.PyPI, Kind: registries.KindMirror, Slug: uniqueSlug("mirror"), DisplayName: "mirror", UpstreamURL: e.upstream.URL,
		})
		if err != nil {
			t.Fatalf("create mirror: %v", err)
		}
		n.mirror = mirror
	} else {
		n.fakeEverHosted = &reservationstest.EverHosted{}
		n.reservations, n.everHosted, n.overrides = &reservationstest.Reservations{Regs: e.regs}, n.fakeEverHosted, &reservationstest.Overrides{}
		n.mirror, _ = e.regs.Get(t.Context(), "t1", mirrorID)
	}
	n.denier = reservations.NewDenier(n.reservations, n.everHosted, reservations.WithDenyTTL(0))
	n.prober = &pypihosted.Prober{Registries: e.deps.Registries, Gateway: e.deps.Gateway, Client: http.DefaultClient, Timeout: 2 * time.Second}
	if e.database != nil {
		n.prober.Cache = catalogpg.New(e.database)
	}
	n.guardrail = &reservations.Guardrail{
		Probers:    map[ecosystem.Ecosystem]reservations.Prober{ecosystem.PyPI: n.prober},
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
	e.deps.EverHostedPurgeCheck = reservations.PurgeCheckers{ecosystem.PyPI: e.handler}
	e.deps.HostedNameFinders = reservations.HostedNameFinders{ecosystem.PyPI: e.handler}
	e.deps.Audit = audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: n.audits})
	e.namespace = n
	return n
}

var slugCounter atomic.Int64

func uniqueSlug(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, slugCounter.Add(1))
}

// newHosted creates another hosted PyPI registry of the env's tenant, with
// strict mode off.
func (e *env) newHosted(t *testing.T, slug string) registries.Registry {
	t.Helper()
	if e.database == nil {
		return e.addHosted(e.tenant, slug)
	}
	off := false
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: e.tenant, Ecosystem: ecosystem.PyPI, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &off,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r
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
	e.namespace.gov.mu.Lock()
	defer e.namespace.gov.mu.Unlock()
	var out []string
	for _, ev := range e.namespace.gov.events {
		if ev.Action == action {
			meta, _ := json.Marshal(ev.Metadata)
			out = append(out, ev.Name+" "+string(meta))
		}
	}
	return out
}

// recordCachedFile makes kurra's own cache records say the mirror once
// fetched a file of name.
func (e *env) recordCachedFile(t *testing.T, name string) {
	t.Helper()
	n := e.namespace
	key := registries.MirrorPrefix(n.mirror) + "pypi/" + name + "/" + name + "-1.0.0.tar.gz"
	if e.database != nil {
		art := registry.Artifact{Ecosystem: "pypi", Name: name, Path: name + "-1.0.0.tar.gz"}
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
