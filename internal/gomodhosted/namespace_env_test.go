package gomodhosted_test

import (
	"bytes"
	"context"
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

	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodhosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	gomodreg "github.com/kurra-dev/kurra/internal/registry/gomod"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
)

// publicZipBytes are the bytes the fake upstream serves for the zip of every
// public module.
const publicZipBytes = "public-module-zip-bytes"

// upstreamHit is one request a fake upstream received.
type upstreamHit struct {
	Path, Authorization string
}

// fakeUpstream is a fake module proxy: it serves the version list and the
// version files of the modules marked public (looked up by their escaped path,
// as a real proxy does), a configured status for others, the fixed
// example.com/mirrored module the older tests read, and records the requests
// it received.
type fakeUpstream struct {
	*httptest.Server
	mu     sync.Mutex
	public map[string]bool
	status map[string]int
	delay  map[string]time.Duration
	hits   []upstreamHit
}

// proxyModule returns the escaped module path of a proxy request path and
// whether the path is a module file or listing.
func proxyModule(path string) (string, bool) {
	name, _, ok := strings.Cut(strings.TrimPrefix(path, "/"), "/@")
	return name, ok && name != ""
}

func newFakeUpstream(t testing.TB, total *atomic.Int64) *fakeUpstream {
	t.Helper()
	u := &fakeUpstream{public: map[string]bool{"example.com/mirrored": true}, status: map[string]int{}, delay: map[string]time.Duration{}}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		total.Add(1)
		name, isModule := proxyModule(r.URL.Path)
		u.mu.Lock()
		u.hits = append(u.hits, upstreamHit{Path: r.URL.Path, Authorization: r.Header.Get("Authorization")})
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
		file := strings.TrimPrefix(r.URL.Path, "/"+name+"/")
		switch {
		case isModule && forced:
			w.WriteHeader(code)
		case !isModule || !isPublic:
			http.NotFound(w, r)
		case file == "@v/list":
			_, _ = w.Write([]byte("v1.0.0\n"))
		case file == "@latest", file == "@v/v1.0.0.info":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Version":"v1.0.0","Time":"2026-01-01T00:00:00Z"}`))
		case file == "@v/v1.0.0.mod":
			_, _ = w.Write([]byte("module " + name + "\n"))
		case file == "@v/v1.0.0.zip":
			_, _ = w.Write([]byte(publicZipBytes))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.Close)
	return u
}

// setPublic marks module paths (unescaped) as served by the upstream; the
// upstream looks them up by their escaped form.
func (u *fakeUpstream) setPublic(paths ...string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, p := range paths {
		escaped, err := module.EscapePath(p)
		if err != nil {
			panic(err)
		}
		u.public[escaped] = true
	}
}

func (u *fakeUpstream) setStatus(path string, code int) {
	escaped, err := module.EscapePath(path)
	if err != nil {
		panic(err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if code == 0 {
		delete(u.status, escaped)
		return
	}
	u.status[escaped] = code
}

func (u *fakeUpstream) setDelay(path string, d time.Duration) {
	escaped, err := module.EscapePath(path)
	if err != nil {
		panic(err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.delay[escaped] = d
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

// listPaths returns the sorted version-list paths the upstream was asked for.
func (u *fakeUpstream) listPaths() []string {
	var out []string
	for _, h := range u.requests() {
		if strings.HasSuffix(h.Path, "/@v/list") {
			out = append(out, h.Path)
		}
	}
	sort.Strings(out)
	return out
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
	prober       *gomodhosted.Prober
	// fakeEverHosted is set for the in-memory stores only.
	fakeEverHosted *reservationstest.EverHosted
	// audits are the admin API's events; gov the handler's.
	audits *apiAudit
	gov    *recorder
	mirror registries.Registry
}

// enableNamespace wires the stores the namespace and trust rules read onto
// the handler and the router's dependencies, with the guardrail asking the
// tenant's mirror registries through the gateway.
func (e *env) enableNamespace(t *testing.T) *namespaceWiring {
	t.Helper()
	n := &namespaceWiring{audits: &apiAudit{}, gov: &recorder{}}
	if e.database != nil {
		n.reservations, n.everHosted, n.overrides = reservationspg.New(e.database), reservationspg.NewEverHosted(e.database), reservationspg.NewOverrides(e.database)
	} else {
		n.fakeEverHosted = &reservationstest.EverHosted{}
		n.reservations, n.everHosted, n.overrides = &reservationstest.Reservations{Regs: e.regs}, n.fakeEverHosted, &reservationstest.Overrides{}
	}
	mirror, err := e.deps.Registries.FindBySlug(t.Context(), e.tenant, ecosystem.Go, mirrorSlug)
	if err != nil {
		t.Fatalf("find the mirror: %v", err)
	}
	n.mirror = mirror
	n.denier = reservations.NewDenier(n.reservations, n.everHosted, reservations.WithDenyTTL(0))
	n.prober = &gomodhosted.Prober{Registries: e.deps.Registries, Gateway: e.deps.Gateway, Client: http.DefaultClient, Timeout: 2 * time.Second}
	if e.database != nil {
		n.prober.Cache = catalogpg.New(e.database)
	}
	n.guardrail = &reservations.Guardrail{
		Probers:    map[ecosystem.Ecosystem]reservations.Prober{ecosystem.Go: n.prober},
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
	e.deps.EverHostedPurgeCheck = reservations.PurgeCheckers{ecosystem.Go: e.handler}
	e.deps.HostedNameFinders = reservations.HostedNameFinders{ecosystem.Go: e.handler}
	e.deps.Audit = audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: n.audits})
	e.namespace = n
	return n
}

var slugCounter atomic.Int64

func uniqueSlug(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, slugCounter.Add(1))
}

// newHosted creates another hosted Go registry of the env's tenant, with
// strict mode off.
func (e *env) newHosted(t *testing.T, slug string) registries.Registry {
	t.Helper()
	if e.database == nil {
		return e.regs.add(registries.Registry{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", slugCounter.Add(1)), TenantID: e.tenant, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
	}
	off := false
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: e.tenant, Ecosystem: ecosystem.Go, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &off,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r
}

// addMirror adds a Go mirror of the env's tenant to the in-memory registries.
func (e *env) addMirror(slug, upstream string) registries.Registry {
	return e.regs.add(registries.Registry{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", slugCounter.Add(1)), TenantID: e.tenant, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: upstream})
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

// govEvents returns the name and JSON metadata of the handler's events with
// the action.
func (e *env) govEvents(action string) []string {
	r := e.namespace.gov
	var out []string
	for _, ev := range r.all() {
		if ev.Action == action {
			meta, _ := json.Marshal(ev.Metadata)
			out = append(out, ev.Name+" "+string(meta))
		}
	}
	return out
}

// recordCachedModule makes kurra's own cache records say the mirror once cached
// the v1.0.0 zip of the module path.
func (e *env) recordCachedModule(t *testing.T, modulePath string) {
	t.Helper()
	n := e.namespace
	art := registry.Artifact{Ecosystem: "go", Name: modulePath, Version: "v1.0.0", Path: "zip", RegistryID: n.mirror.ID}
	key := registries.MirrorPrefix(n.mirror) + gomodreg.ObjectKey(n.mirror.ID, modulePath, "v1.0.0", "zip")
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

// errMessage decodes the message of the admin API's error envelope.
func errMessage(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env api.ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return env.Error.Message
}
