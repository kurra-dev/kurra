package nugethosted_test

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
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
)

// publicNupkgBytes are the bytes the fake upstream serves for every public
// package's .nupkg.
const publicNupkgBytes = "public-nupkg-bytes"

// upstreamHit is one request a fake upstream received.
type upstreamHit struct {
	Path, Authorization string
}

// fakeUpstream is a fake nuget.org: a service index naming its flat container
// on the same host, the flat container's version list and .nupkg for the ids
// marked public (lowercase, as clients ask), a configured status for others,
// and it records the requests it received. Newtonsoft.Json is public from the
// start.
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
	u := &fakeUpstream{public: map[string]bool{"newtonsoft.json": true}, status: map[string]int{}, delay: map[string]time.Duration{}}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		total.Add(1)
		u.mu.Lock()
		u.hits = append(u.hits, upstreamHit{Path: r.URL.Path, Authorization: r.Header.Get("Authorization")})
		u.mu.Unlock()
		if r.URL.Path == "/v3/index.json" {
			_, _ = w.Write([]byte(`{"version":"3.0.0","resources":[` +
				`{"@id":"http://` + r.Host + `/flat/","@type":"PackageBaseAddress/3.0.0"},` +
				`{"@id":"https://www.nuget.org/api/v2/package","@type":"PackagePublish/2.0.0"},` +
				`{"@id":"https://api.nuget.org/v3-index/repository-signatures/5.0.0/index.json","@type":"RepositorySignatures/5.0.0"},` +
				`{"@id":"https://api.nuget.org/v3/registration5-gz-semver2/","@type":"RegistrationsBaseUrl/3.6.0"}]}`))
			return
		}
		rest, ok := strings.CutPrefix(r.URL.Path, "/flat/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		id, file, _ := strings.Cut(rest, "/")
		u.mu.Lock()
		code, forced := u.status[id]
		isPublic := u.public[id]
		wait := u.delay[id]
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
		case isPublic && file == "index.json":
			if id == "newtonsoft.json" {
				_, _ = w.Write([]byte(`{"versions":["13.0.3"]}`))
				return
			}
			_, _ = w.Write([]byte(`{"versions":["1.0.0"]}`))
		case isPublic && strings.HasSuffix(file, ".nupkg"):
			_, _ = w.Write([]byte(publicNupkgBytes))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.Close)
	return u
}

// indexURL is the service index, the upstream_url of a mirror.
func (u *fakeUpstream) indexURL() string { return u.URL + "/v3/index.json" }

func (u *fakeUpstream) setPublic(ids ...string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, id := range ids {
		u.public[strings.ToLower(id)] = true
	}
}

func (u *fakeUpstream) setStatus(id string, code int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if code == 0 {
		delete(u.status, strings.ToLower(id))
		return
	}
	u.status[strings.ToLower(id)] = code
}

func (u *fakeUpstream) setDelay(id string, d time.Duration) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.delay[strings.ToLower(id)] = d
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

// probesFor counts the flat-container version list requests for the id.
func (u *fakeUpstream) probesFor(id string) int {
	return u.hitsFor("/flat/" + strings.ToLower(id) + "/index.json")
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

// last returns the most recent event, failing when there is none.
func (r *recordingGovernance) last(t *testing.T) hosted.Event {
	t.Helper()
	evs := r.all()
	if len(evs) == 0 {
		t.Fatal("no governance event was recorded")
	}
	return evs[len(evs)-1]
}

// namespaceWiring is what enableNamespace puts on the env.
type namespaceWiring struct {
	reservations reservations.Store
	everHosted   reservations.EverHostedStore
	overrides    reservations.OverrideStore
	denier       *reservations.Denier
	guardrail    *reservations.Guardrail
	prober       *nugethosted.Prober
	// fakeEverHosted is set for the in-memory stores only.
	fakeEverHosted *reservationstest.EverHosted
	// audits are the admin API's events.
	audits *apiAudit
	mirror registries.Registry
}

// enableNamespace wires the stores the namespace and trust rules read onto
// the handler and the router's dependencies, with the guardrail asking the
// tenant's mirror registries through the gateway.
func (e *env) enableNamespace(t *testing.T) *namespaceWiring {
	t.Helper()
	n := &namespaceWiring{audits: &apiAudit{}}
	if e.database != nil {
		n.reservations, n.everHosted, n.overrides = reservationspg.New(e.database), reservationspg.NewEverHosted(e.database), reservationspg.NewOverrides(e.database)
	} else {
		n.fakeEverHosted = &reservationstest.EverHosted{}
		n.reservations, n.everHosted, n.overrides = &reservationstest.Reservations{Regs: e.regs}, n.fakeEverHosted, &reservationstest.Overrides{}
	}
	mirror, err := e.deps.Registries.FindBySlug(t.Context(), e.tenant, ecosystem.NuGet, mirrorSlug)
	if err != nil {
		t.Fatalf("find the mirror: %v", err)
	}
	n.mirror = mirror
	n.denier = reservations.NewDenier(n.reservations, n.everHosted, reservations.WithDenyTTL(0))
	n.prober = &nugethosted.Prober{Registries: e.deps.Registries, Gateway: e.deps.Gateway, Client: http.DefaultClient, Timeout: 2 * time.Second}
	if e.database != nil {
		n.prober.Cache = catalogpg.New(e.database)
	}
	n.guardrail = &reservations.Guardrail{
		Probers:    map[ecosystem.Ecosystem]reservations.Prober{ecosystem.NuGet: n.prober},
		Overrides:  n.overrides,
		EverHosted: n.everHosted,
	}
	e.handler.Reservations, e.handler.EverHosted, e.handler.Guardrail = n.reservations, n.denier, n.guardrail

	e.deps.Reservations = n.reservations
	e.deps.EverHosted = n.everHosted
	e.deps.ShadowOverrides = n.overrides
	e.deps.Guardrail = n.guardrail
	e.deps.MirrorDenier = n.denier
	e.deps.DenyInvalidator = n.denier
	e.deps.EverHostedPurgeCheck = reservations.PurgeCheckers{ecosystem.NuGet: e.handler}
	e.deps.HostedNameFinders = reservations.HostedNameFinders{ecosystem.NuGet: e.handler}
	e.deps.Audit = audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: n.audits})
	e.namespace = n
	return n
}

var slugCounter atomic.Int64

func uniqueSlug(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, slugCounter.Add(1))
}

// newHosted creates another hosted NuGet registry of the env's tenant, with
// strict mode off.
func (e *env) newHosted(t *testing.T, slug string) registries.Registry {
	t.Helper()
	if e.database == nil {
		// The admin routes take registry ids that are UUIDs.
		id := fmt.Sprintf("00000000-0000-0000-0000-%012d", slugCounter.Add(1)+1000)
		return e.regs.add(registries.Registry{ID: id, TenantID: e.tenant, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
	}
	off := false
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: e.tenant, Ecosystem: ecosystem.NuGet, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &off,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r
}

// addMirror adds a NuGet mirror of the env's tenant: to the in-memory
// registries, or to the database.
func (e *env) addMirror(t *testing.T, slug, upstreamIndex, credentialID string) registries.Registry {
	t.Helper()
	reg := registries.Registry{TenantID: e.tenant, Ecosystem: ecosystem.NuGet, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: upstreamIndex, UpstreamCredentialID: credentialID}
	if e.database == nil {
		return e.regs.add(reg)
	}
	r, err := e.deps.Registries.Create(t.Context(), reg)
	if err != nil {
		t.Fatalf("create mirror: %v", err)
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
	var out []string
	for _, ev := range e.gov.all() {
		if ev.Action == action {
			meta, _ := json.Marshal(ev.Metadata)
			out = append(out, ev.Name+" "+string(meta))
		}
	}
	return out
}

// recordCachedPackage makes kurra's own cache records say the mirror once
// cached a .nupkg of the id.
func (e *env) recordCachedPackage(t *testing.T, id string) {
	t.Helper()
	n := e.namespace
	id = strings.ToLower(id)
	art := registry.Artifact{Ecosystem: "nuget", RegistryID: n.mirror.ID, Name: id, Version: "1.0.0", Path: "1.0.0/" + id + ".1.0.0.nupkg"}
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
