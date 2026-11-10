package rpmhosted_test

import (
	"bytes"
	"compress/gzip"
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

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/rpmhosted"
)

// fakeRepo is a fake yum repository: a repomd.xml naming a checksum-named
// primary listing of the configured package names, and a package file for any
// name-1.0-1.noarch.rpm request. It counts and records its requests and can be
// made to fail.
type fakeRepo struct {
	*httptest.Server
	mu      sync.Mutex
	names   []string
	extra   map[string][]string // package name -> names it provides
	failing bool
	// unhashed names the listing without its checksum, so it can change in
	// place and is never cached.
	unhashed bool
	hits     []string
}

func newFakeRepo(t testing.TB, names ...string) *fakeRepo {
	t.Helper()
	r := &fakeRepo{names: names, extra: map[string][]string{}}
	r.Server = httptest.NewServer(http.HandlerFunc(r.handle))
	t.Cleanup(r.Close)
	return r
}

// primaryXML renders the listing; every package provides its own name and
// whatever extra provides were configured.
func (r *fakeRepo) primaryXML() []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&b, `<metadata xmlns="http://linux.duke.edu/metadata/common" xmlns:rpm="http://linux.duke.edu/metadata/rpm" packages="%d">`+"\n", len(r.names))
	for _, n := range r.names {
		fmt.Fprintf(&b, `<package type="rpm"><name>%s</name><arch>noarch</arch><location href="Packages/%s-1.0-1.noarch.rpm"/><format><rpm:provides><rpm:entry name="%s"/>`, n, n, n)
		for _, p := range r.extra[n] {
			fmt.Fprintf(&b, `<rpm:entry name="%s"/>`, p)
		}
		b.WriteString(`</rpm:provides></format></package>` + "\n")
	}
	b.WriteString(`</metadata>`)
	return []byte(b.String())
}

func (r *fakeRepo) primaryGz() ([]byte, string) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(r.primaryXML())
	_ = zw.Close()
	return buf.Bytes(), sha256Hex(buf.Bytes())
}

// primaryPath is the repository-relative path of the current listing.
func (r *fakeRepo) primaryPath() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, sum := r.primaryGz()
	return "repodata/" + sum + "-primary.xml.gz"
}

func (r *fakeRepo) handle(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.hits = append(r.hits, req.URL.Path)
	failing := r.failing
	r.mu.Unlock()
	if failing {
		http.Error(w, "down", http.StatusInternalServerError)
		return
	}
	gz, sum := r.primaryGz()
	primary := "/repodata/" + sum + "-primary.xml.gz"
	if r.unhashed {
		primary = "/repodata/primary.xml.gz"
	}
	switch {
	case req.URL.Path == "/repodata/repomd.xml":
		_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><repomd xmlns="http://linux.duke.edu/metadata/repo"><data type="primary"><location href="%s"/></data></repomd>`, strings.TrimPrefix(primary, "/"))
	case req.URL.Path == primary:
		_, _ = w.Write(gz)
	case strings.HasPrefix(req.URL.Path, "/Packages/") && strings.HasSuffix(req.URL.Path, ".rpm"):
		_, _ = w.Write([]byte("public rpm " + req.URL.Path))
	default:
		http.NotFound(w, req)
	}
}

func (r *fakeRepo) setNames(names ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.names = names
}

func (r *fakeRepo) setProvides(name string, provides ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.extra[name] = provides
}

func (r *fakeRepo) setFailing(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failing = on
}

func (r *fakeRepo) requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.hits...)
}

// auditSink forwards the audit logger's writes to the test's recorder; the
// store's read methods are not used.
type auditSink struct {
	audit.Store
	rec *recordingAudit
}

func (a auditSink) Record(ctx context.Context, e audit.Event) error { return a.rec.Record(ctx, e) }

// failingRecorder is an ever-hosted recorder that fails while failures > 0.
type failingRecorder struct {
	next     rpmhosted.EverHostedRecorder
	failures atomic.Int64
	calls    atomic.Int64
}

func (f *failingRecorder) RecordPublish(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, error) {
	f.calls.Add(1)
	if f.failures.Add(-1) >= 0 {
		return reservations.EverHosted{}, fmt.Errorf("record store down")
	}
	return f.next.RecordPublish(ctx, tenantID, ecosystem, name, registryID)
}

// namespaceWiring is what enableNamespace puts on the env.
type namespaceWiring struct {
	reservations reservations.Store
	everHosted   reservations.EverHostedStore
	overrides    reservations.OverrideStore
	denier       *reservations.Denier
	guardrail    *reservations.Guardrail
	prober       *rpmhosted.Prober
	repo         *fakeRepo
	// otherRepo lists the names the tests upload, and belongs to the second
	// tenant's mirror, which must never be asked about the first tenant's
	// uploads.
	otherRepo *fakeRepo
	// mirror is a mirror of the env's tenant over repo; otherMirror one of
	// the second tenant over otherRepo.
	mirror, otherMirror registries.Registry
}

// newMirror creates an RPM mirror of the tenant over upstreamURL.
func (e *env) newMirror(t *testing.T, tenantID, upstreamURL string) registries.Registry {
	t.Helper()
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem.RPM, Kind: registries.KindMirror, Slug: uniqueSlug("repo"), DisplayName: "repo", UpstreamURL: upstreamURL,
	})
	if err != nil {
		t.Fatalf("create mirror: %v", err)
	}
	return r
}

var slugCounter atomic.Int64

func uniqueSlug(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, slugCounter.Add(1))
}

// enableNamespace wires the stores the namespace rules read onto the handler
// and the router's dependencies, with the guardrail asking the tenant's
// mirror registries through the gateway, and gives the env's tenants a mirror
// each over a fake repository listing repoNames.
func (e *env) enableNamespace(t *testing.T, repoNames ...string) *namespaceWiring {
	t.Helper()
	n := &namespaceWiring{repo: newFakeRepo(t, repoNames...)}
	n.reservations, n.everHosted, n.overrides = reservationspg.New(e.database), reservationspg.NewEverHosted(e.database), reservationspg.NewOverrides(e.database)
	n.denier = reservations.NewDenier(n.reservations, n.everHosted, reservations.WithDenyTTL(0))
	n.prober = &rpmhosted.Prober{Registries: e.deps.Registries, Gateway: e.gateway, Client: http.DefaultClient}
	n.guardrail = &reservations.Guardrail{
		Probers:    map[ecosystem.Ecosystem]reservations.Prober{ecosystem.RPM: n.prober},
		Overrides:  n.overrides,
		EverHosted: n.everHosted,
	}
	// The env's own mirrors have no package listing to ask.
	for _, m := range []registries.Registry{e.mirror, e.privateMirror} {
		if _, err := e.deps.Registries.Remove(t.Context(), e.tenant, m.ID); err != nil {
			t.Fatalf("remove mirror %s: %v", m.Slug, err)
		}
	}
	n.otherRepo = newFakeRepo(t, "vfy-sup", "kurra-test", "vfy-rich")
	n.mirror, n.otherMirror = e.newMirror(t, e.tenant, n.repo.URL), e.newMirror(t, e.otherTenant, n.otherRepo.URL)

	e.handler.Reservations, e.handler.EverHosted, e.handler.Guardrail = n.reservations, n.denier, n.guardrail
	e.deps.Reservations = n.reservations
	e.deps.EverHosted = n.everHosted
	e.deps.ShadowOverrides = n.overrides
	e.deps.Guardrail = n.guardrail
	e.deps.MirrorDenier = n.denier
	e.deps.DenyInvalidator = n.denier
	e.deps.EverHostedPurgeCheck = reservations.PurgeCheckers{ecosystem.RPM: e.handler}
	e.deps.HostedNameFinders = reservations.HostedNameFinders{ecosystem.RPM: e.handler}
	e.deps.Audit = audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: e.audits})
	e.router = api.NewRouter(e.deps)
	e.namespace = n
	return n
}

// newHosted creates another hosted RPM registry of the env's tenant (or of
// tenantID), with strict mode as given.
func (e *env) newHosted(t *testing.T, tenantID string, strict bool) registries.Registry {
	t.Helper()
	slug := uniqueSlug("hosted")
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem.RPM, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &strict,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r
}

// setStrict turns strict mode of a hosted registry on or off.
func (e *env) setStrict(t *testing.T, reg registries.Registry, on bool) {
	t.Helper()
	updated, err := e.deps.Registries.Update(t.Context(), reg.TenantID, reg.ID, registries.Update{StrictMode: &on})
	if err != nil {
		t.Fatalf("set strict mode: %v", err)
	}
	e.deps.RegistryResolver.Invalidate(updated)
}

// apiCall calls the admin API of the env's tenant.
func (e *env) apiCall(method, path, token string, body any) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, "/api/v1/tenants/"+e.tenant+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return serve(e.router, req)
}

// reserveOn reserves pattern on a hosted registry of the env's tenant as an
// administrator.
func (e *env) reserveOn(reg registries.Registry, pattern string, extra map[string]any) *httptest.ResponseRecorder {
	body := map[string]any{"pattern": pattern}
	for k, v := range extra {
		body[k] = v
	}
	return e.apiCall(http.MethodPost, "/registries/"+reg.ID+"/reservations", tokenAdmin, body)
}

func (e *env) mustReserve(t *testing.T, reg registries.Registry, pattern string) {
	t.Helper()
	if rec := e.reserveOn(reg, pattern, nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve %q on %s: status = %d, body = %s", pattern, reg.Slug, rec.Code, rec.Body.String())
	}
}

// auditEvents returns the recorded audit events with the action.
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

func (e *env) auditEvents(action string) []audit.Event {
	e.audits.mu.Lock()
	defer e.audits.mu.Unlock()
	var out []audit.Event
	for _, ev := range e.audits.events {
		if ev.Action == action {
			out = append(out, ev)
		}
	}
	return out
}

func (e *env) everHostedHas(t *testing.T, tenantID, name string) bool {
	t.Helper()
	ok, err := e.namespace.everHosted.Has(t.Context(), tenantID, ecosystem.RPM, name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// hasPackage reports whether the registry has any package row named name.
func (e *env) hasPackage(t *testing.T, reg registries.Registry, name string) bool {
	t.Helper()
	pkgs, err := e.store.ListReady(t.Context(), reg.TenantID, reg.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if p.Name == name {
			return true
		}
	}
	return false
}

// mirrorGet reads a path of a mirror as a publisher in the env's tenant.
func (e *env) mirrorGet(path string) *httptest.ResponseRecorder {
	return e.getMember("/rpm/" + e.namespace.mirror.Slug + path)
}
