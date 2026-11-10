package mavenhosted_test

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
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
)

// publicJarBytes are the bytes the fake upstream serves for every public
// artifact's jar.
const publicJarBytes = "public-jar-bytes"

// upstreamHit is one request a fake upstream received.
type upstreamHit struct {
	Path, Authorization string
}

// fakeUpstream is a fake Maven repository: maven-metadata.xml and a jar for the
// "groupId:artifactId" pairs marked public, a configured status for others,
// and a record of the requests it received. org.public:lib is public from the
// start.
type fakeUpstream struct {
	*httptest.Server
	mu     sync.Mutex
	public map[string]bool
	status map[string]int
	delay  map[string]time.Duration
	hits   []upstreamHit
}

func newFakeUpstream() *fakeUpstream {
	return &fakeUpstream{public: map[string]bool{"org.public:lib": true}, status: map[string]int{}, delay: map[string]time.Duration{}}
}

// newFakeUpstreamServer starts a fake repository of its own, for a second
// mirror.
func newFakeUpstreamServer(t testing.TB) *fakeUpstream {
	t.Helper()
	u := newFakeUpstream()
	u.Server = httptest.NewServer(u)
	t.Cleanup(u.Close)
	return u
}

// ServeHTTP answers a layout path: the artifact is the last directory above
// the file (or, for a version file, two above).
func (u *fakeUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	u.hits = append(u.hits, upstreamHit{Path: r.URL.Path, Authorization: r.Header.Get("Authorization")})
	u.mu.Unlock()

	segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	file := segs[len(segs)-1]
	dirs := segs[:len(segs)-1]
	var ga string
	switch {
	case file == "maven-metadata.xml" && len(dirs) >= 2:
		ga = strings.Join(dirs[:len(dirs)-1], ".") + ":" + dirs[len(dirs)-1]
	case len(dirs) >= 3:
		ga = strings.Join(dirs[:len(dirs)-2], ".") + ":" + dirs[len(dirs)-2]
	default:
		http.NotFound(w, r)
		return
	}
	u.mu.Lock()
	code, forced := u.status[ga]
	isPublic := u.public[ga]
	wait := u.delay[ga]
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
	case isPublic && file == "maven-metadata.xml":
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte("<metadata><versioning><versions><version>1.0.0</version></versions></versioning></metadata>"))
	case isPublic && strings.HasSuffix(file, ".jar"):
		_, _ = w.Write([]byte(publicJarBytes))
	default:
		http.NotFound(w, r)
	}
}

func (u *fakeUpstream) setPublic(gas ...string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, ga := range gas {
		u.public[ga] = true
	}
}

func (u *fakeUpstream) setStatus(ga string, code int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if code == 0 {
		delete(u.status, ga)
		return
	}
	u.status[ga] = code
}

func (u *fakeUpstream) setDelay(ga string, d time.Duration) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.delay[ga] = d
}

func (u *fakeUpstream) requests() []upstreamHit {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]upstreamHit(nil), u.hits...)
}

// probesFor counts the maven-metadata.xml requests for the artifact
// ("groupId:artifactId").
func (u *fakeUpstream) probesFor(ga string) int {
	group, artifact, _ := strings.Cut(ga, ":")
	want := "/" + strings.ReplaceAll(group, ".", "/") + "/" + artifact + "/maven-metadata.xml"
	n := 0
	for _, h := range u.requests() {
		if h.Path == want {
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
	prober       *mavenhosted.Prober
	gov          *recordingGovernance
	// fakeEverHosted is set for the in-memory stores only.
	fakeEverHosted *reservationstest.EverHosted
	// audits are the admin API's events.
	audits *apiAudit
	mirror registries.Registry
}

// enableNamespace wires the stores the namespace and trust rules read onto
// the handler and the router's dependencies, with the guardrail asking the
// tenant's mirror registries through the gateway, and replaces the fake
// upstream with one the test controls.
func (e *env) enableNamespace(t *testing.T) *namespaceWiring {
	t.Helper()
	n := &namespaceWiring{audits: &apiAudit{}, gov: withGovernance(e)}
	e.upstream = newFakeUpstream()
	h := http.Handler(e.upstream)
	e.upstreamOverride.Store(&h)
	if e.database != nil {
		n.reservations, n.everHosted, n.overrides = reservationspg.New(e.database), reservationspg.NewEverHosted(e.database), reservationspg.NewOverrides(e.database)
	} else {
		n.fakeEverHosted = &reservationstest.EverHosted{}
		n.reservations, n.everHosted, n.overrides = &reservationstest.Reservations{Regs: e.regs}, n.fakeEverHosted, &reservationstest.Overrides{}
	}
	mirror, err := e.deps.Registries.FindBySlug(t.Context(), e.tenant, ecosystem.Maven, mirrorSlug)
	if err != nil {
		t.Fatalf("find the mirror: %v", err)
	}
	n.mirror = mirror
	n.denier = reservations.NewDenier(n.reservations, n.everHosted, reservations.WithDenyTTL(0))
	n.prober = &mavenhosted.Prober{Registries: e.deps.Registries, Gateway: e.deps.Gateway, Client: http.DefaultClient, Timeout: 2 * time.Second}
	if e.database != nil {
		n.prober.Cache = catalogpg.New(e.database)
	}
	n.guardrail = &reservations.Guardrail{
		Probers:    map[ecosystem.Ecosystem]reservations.Prober{ecosystem.Maven: n.prober},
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
	e.deps.EverHostedPurgeCheck = reservations.PurgeCheckers{ecosystem.Maven: e.handler}
	e.deps.HostedNameFinders = reservations.HostedNameFinders{ecosystem.Maven: e.handler}
	e.deps.Audit = audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: n.audits})
	e.namespace = n
	return n
}

var slugCounter atomic.Int64

func uniqueSlug(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, slugCounter.Add(1))
}

// addHosted creates another hosted Maven registry of the env's tenant, with
// strict mode off, and returns it.
func (e *env) addHosted(t *testing.T, slug string) registries.Registry {
	t.Helper()
	return e.newHosted(slug, nil)
}

// addMirror adds a Maven mirror of the env's tenant: to the in-memory
// registries, or to the database.
func (e *env) addMirror(t *testing.T, slug, upstream, credentialID string) registries.Registry {
	t.Helper()
	reg := registries.Registry{TenantID: e.tenant, Ecosystem: ecosystem.Maven, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: upstream, UpstreamCredentialID: credentialID}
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
	for _, ev := range e.namespace.gov.all() {
		if ev.Action == action {
			meta, _ := json.Marshal(ev.Metadata)
			out = append(out, ev.Name+" "+string(meta))
		}
	}
	return out
}

// recordCachedFile makes kurra's own cache records say the mirror once cached
// a jar of the artifact.
func (e *env) recordCachedFile(t *testing.T, group, artifact string) {
	t.Helper()
	n := e.namespace
	ga := group + ":" + artifact
	path := strings.ReplaceAll(group, ".", "/") + "/" + artifact + "/1.0.0/" + artifact + "-1.0.0.jar"
	key := registries.MirrorPrefix(n.mirror) + registry.Artifact{Ecosystem: "maven", Name: ga, Version: "1.0.0", Path: path}.CacheKey()
	if e.database != nil {
		art := registry.Artifact{Ecosystem: "maven", RegistryID: n.mirror.ID, Name: ga, Version: "1.0.0", Path: path}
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
