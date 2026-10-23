package apthosted_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"github.com/kurra-dev/kurra/internal/apthosted"
	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
)

const (
	repoPackages   = "dists/stable/main/binary-amd64/Packages"
	repoPackagesGz = "dists/stable/main/binary-amd64/Packages.gz"
	repoInRelease  = "dists/stable/InRelease"
)

// fakeRepo is a fake Debian repository with one suite, stable: an InRelease, a
// Packages index (also gzipped and under its by-hash name) listing the
// configured package names, and a .deb for any name. It counts and records its
// requests and can be made to fail or to lose its suite.
type fakeRepo struct {
	*httptest.Server
	mu      sync.Mutex
	names   []string
	extra   map[string][]string // package name -> names it provides
	failing bool
	// noSuite answers 404 for the suite's Release files.
	noSuite bool
	hits    []string
}

func newFakeRepo(t testing.TB, names ...string) *fakeRepo {
	t.Helper()
	r := &fakeRepo{names: names, extra: map[string][]string{}}
	r.Server = httptest.NewServer(http.HandlerFunc(r.handle))
	t.Cleanup(r.Close)
	return r
}

func (r *fakeRepo) packagesText() []byte {
	var b strings.Builder
	for _, n := range r.names {
		fmt.Fprintf(&b, "Package: %s\nVersion: 1.0\nArchitecture: amd64\n", n)
		if p := r.extra[n]; len(p) > 0 {
			fmt.Fprintf(&b, "Provides: %s\n", strings.Join(p, ", "))
		}
		fmt.Fprintf(&b, "Filename: pool/main/%s/%s/%s_1.0_amd64.deb\nSize: 100\nDescription: a package\n a continuation line\n\n", n[:1], n, n)
	}
	return []byte(b.String())
}

func (r *fakeRepo) packagesGz() ([]byte, string) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(r.packagesText())
	_ = zw.Close()
	return buf.Bytes(), sha256Hex(buf.Bytes())
}

// byHashPath is the by-hash path of the current gzipped index.
func (r *fakeRepo) byHashPath() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, sum := r.packagesGz()
	return "dists/stable/main/binary-amd64/by-hash/SHA256/" + sum
}

// byHash512Path is the by-hash path of the current gzipped index under its
// SHA512 name, which is long enough for the mirror's cache key to keep only a
// hash of it.
func (r *fakeRepo) byHash512Path() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	gz, _ := r.packagesGz()
	sum := sha512.Sum512(gz)
	return "dists/stable/main/binary-amd64/by-hash/SHA512/" + hex.EncodeToString(sum[:])
}

func (r *fakeRepo) handle(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.hits = append(r.hits, req.URL.Path)
	failing, noSuite := r.failing, r.noSuite
	gz, sum := r.packagesGz()
	text := r.packagesText()
	r.mu.Unlock()
	if failing {
		http.Error(w, "down", http.StatusInternalServerError)
		return
	}
	p := strings.TrimPrefix(req.URL.Path, "/")
	switch {
	case p == repoInRelease && !noSuite:
		_, _ = w.Write([]byte("Suite: stable\n"))
	case p == repoPackages:
		_, _ = w.Write(text)
	case p == repoPackagesGz:
		_, _ = w.Write(gz)
	case p == "dists/stable/main/binary-amd64/by-hash/SHA256/"+sum:
		_, _ = w.Write(gz)
	case strings.Contains(p, "/by-hash/SHA512/"):
		_, _ = w.Write(gz)
	case strings.HasPrefix(p, "pool/") && strings.HasSuffix(p, ".deb"):
		base := p[strings.LastIndex(p, "/")+1:]
		name, _, _ := strings.Cut(base, "_")
		_, _ = w.Write(debfiletest.Build(debfiletest.Options{Package: name, Version: "1.0", Arch: "amd64"}))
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

func (r *fakeRepo) setNoSuite(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.noSuite = on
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
	next     apthosted.EverHostedRecorder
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
	prober       *apthosted.Prober
}

var slugCounter atomic.Int64

func uniqueSlug(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, slugCounter.Add(1))
}

// newMirror creates an apt mirror of the tenant over upstreamURL.
func (e *env) newMirror(t *testing.T, tenantID, upstreamURL string) registries.Registry {
	t.Helper()
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: tenantID, Ecosystem: registries.Apt, Kind: registries.KindMirror, Slug: uniqueSlug("repo"), DisplayName: "repo", UpstreamURL: upstreamURL,
	})
	if err != nil {
		t.Fatalf("create mirror: %v", err)
	}
	return r
}

// enableNamespace wires the stores the namespace rules read onto the handler
// and the router's dependencies, with the guardrail asking the tenant's
// mirror registries through the gateway.
func (e *env) enableNamespace(t *testing.T) *namespaceWiring {
	t.Helper()
	n := &namespaceWiring{}
	n.reservations, n.everHosted, n.overrides = reservationspg.New(e.database), reservationspg.NewEverHosted(e.database), reservationspg.NewOverrides(e.database)
	n.denier = reservations.NewDenier(n.reservations, n.everHosted, reservations.WithDenyTTL(0))
	n.prober = &apthosted.Prober{Registries: e.deps.Registries, Gateway: e.gateway, Client: http.DefaultClient}
	n.guardrail = &reservations.Guardrail{
		Probers:    map[ecosystem.Ecosystem]reservations.Prober{registries.Apt: n.prober},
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
	e.deps.EverHostedPurgeCheck = reservations.PurgeCheckers{registries.Apt: e.handler}
	e.deps.HostedNameFinders = reservations.HostedNameFinders{registries.Apt: e.handler}
	e.deps.Entitlement = e.ent
	e.deps.Audit = audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: e.audits})
	e.router = api.NewRouter(e.deps)
	e.namespace = n
	return n
}

// newHosted creates another hosted apt registry of the env's tenant (or of
// tenantID), with strict mode as given.
func (e *env) newHosted(t *testing.T, tenantID string, strict bool) registries.Registry {
	t.Helper()
	slug := uniqueSlug("hosted")
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: tenantID, Ecosystem: registries.Apt, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &strict,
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
	ok, err := e.namespace.everHosted.Has(t.Context(), tenantID, registries.Apt, name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// hasPackage reports whether the registry has the package name 1.0 amd64 that
// uploadNamed uploads.
func (e *env) hasPackage(t *testing.T, reg registries.Registry, name string) bool {
	t.Helper()
	_, err := e.store.GetPackage(t.Context(), reg.TenantID, reg.ID, name, "1.0", "amd64")
	if errors.Is(err, aptpackage.ErrNotFound) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true
}

// uploadNamed uploads version 1.0 of the package called name to stable.
func (e *env) uploadNamed(t *testing.T, reg registries.Registry, name string) *httptest.ResponseRecorder {
	t.Helper()
	return e.upload(t, reg, uploadForm{data: deb{name: name, version: "1.0", arch: "amd64"}.bytes(), suite: "stable"})
}

func (e *env) mustUploadNamed(t *testing.T, reg registries.Registry, name string) {
	t.Helper()
	requireStatus(t, e.uploadNamed(t, reg, name), http.StatusCreated)
}

// hostedPoolFile is the path of a hosted registry's .deb of the package name
// that uploadNamed uploads.
func hostedPoolFile(slug, name string) string {
	return "/apt/" + slug + "/pool/" + name[:1] + "/" + name + "/" + name + "_1.0_amd64.deb"
}

// poolFile is the path of a mirror's .deb of the package name.
func poolFile(slug, name string) string {
	return "/apt/" + slug + "/pool/main/" + name[:1] + "/" + name + "/" + name + "_1.0_amd64.deb"
}

// cacheIndex makes the mirror fetch a Packages index, the way a client
// refreshing its lists does: the gzipped file in memory, or the one named by
// its checksum into the tenant's bucket.
func (e *env) cacheIndex(t *testing.T, mirror registries.Registry, path string) {
	t.Helper()
	requireStatus(t, e.getMember("/apt/"+mirror.Slug+"/"+path), http.StatusOK)
}
