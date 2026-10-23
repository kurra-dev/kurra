package npmhosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// fakeReservations is an in-memory reservations.Store. Every tenant of the
// fake belongs to one organisation, so overlap is checked across all rows.
type fakeReservations struct {
	mu     sync.Mutex
	regs   registries.Store
	rows   []reservations.Reservation
	nextID int
}

func (f *fakeReservations) Add(ctx context.Context, tenantID, registryID, pattern, createdBy string) (reservations.Reservation, error) {
	return f.add(ctx, tenantID, registryID, pattern, createdBy, false)
}

func (f *fakeReservations) AddForTenant(ctx context.Context, tenantID, registryID, pattern, createdBy string) (reservations.Reservation, error) {
	return f.add(ctx, tenantID, registryID, pattern, createdBy, true)
}

func (f *fakeReservations) add(ctx context.Context, tenantID, registryID, pattern, createdBy string, tenantOnly bool) (reservations.Reservation, error) {
	reg, err := f.regs.GetAny(ctx, tenantID, registryID)
	if err != nil {
		return reservations.Reservation{}, reservations.ErrNotFound
	}
	if reg.Kind != registries.KindHosted {
		return reservations.Reservation{}, reservations.ErrNotHosted
	}
	normalized, err := reservations.NormalizePattern(reg.Ecosystem, pattern)
	if err != nil {
		return reservations.Reservation{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.rows {
		if e.TenantOnly && e.TenantID != tenantID {
			continue
		}
		if e.Ecosystem == reg.Ecosystem && reservations.Overlaps(reg.Ecosystem, normalized, e.NormalizedPattern) {
			return reservations.Reservation{}, &reservations.ConflictError{With: e}
		}
	}
	f.nextID++
	r := reservations.Reservation{
		ID: fmt.Sprintf("res-%d", f.nextID), RegistryID: registryID, TenantID: tenantID, OrganizationID: "org-1",
		Ecosystem: reg.Ecosystem, Pattern: pattern, NormalizedPattern: normalized, CreatedBy: createdBy, CreatedAt: time.Now(),
		TenantOnly: tenantOnly,
	}
	f.rows = append(f.rows, r)
	return r, nil
}

func (f *fakeReservations) List(_ context.Context, tenantID, registryID string) ([]reservations.Reservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []reservations.Reservation{}
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.RegistryID == registryID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeReservations) Remove(_ context.Context, tenantID, registryID, id string) (reservations.Reservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.rows {
		if r.ID == id && r.TenantID == tenantID && r.RegistryID == registryID {
			f.rows = append(f.rows[:i], f.rows[i+1:]...)
			return r, nil
		}
	}
	return reservations.Reservation{}, reservations.ErrNotFound
}

func (f *fakeReservations) ListForOrgOf(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]reservations.Reservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []reservations.Reservation
	for _, r := range f.rows {
		if r.Ecosystem == ecosystem && (!r.TenantOnly || r.TenantID == tenantID) {
			out = append(out, r)
		}
	}
	return out, nil
}

var _ reservations.Store = (*fakeReservations)(nil)

// fakeEverHosted is an in-memory reservations.EverHostedStore that can fail
// its next RecordPublish calls.
type fakeEverHosted struct {
	mu    sync.Mutex
	rows  map[[3]string]reservations.EverHosted
	fail  int
	calls int
	// created counts the RecordPublish calls that created a record.
	created int
}

func (f *fakeEverHosted) RecordPublish(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.EverHosted{}, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.fail > 0 {
		f.fail--
		return reservations.EverHosted{}, false, errors.New("database unavailable")
	}
	if f.rows == nil {
		f.rows = map[[3]string]reservations.EverHosted{}
	}
	k := [3]string{tenantID, string(ecosystem), key}
	if rec, ok := f.rows[k]; ok {
		return rec, false, nil
	}
	rec := reservations.EverHosted{TenantID: tenantID, Ecosystem: ecosystem, Name: key, FirstRegistryID: registryID, FirstPublishedAt: time.Now()}
	f.rows[k] = rec
	f.created++
	return rec, true, nil
}

func (f *fakeEverHosted) Has(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return false, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.rows[[3]string{tenantID, string(ecosystem), key}]
	return ok, nil
}

func (f *fakeEverHosted) List(_ context.Context, tenantID string, _ reservations.EverHostedFilter) (reservations.EverHostedPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var recs []reservations.EverHosted
	for _, r := range f.rows {
		if r.TenantID == tenantID {
			recs = append(recs, r)
		}
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
	return reservations.EverHostedPage{Records: recs}, nil
}

func (f *fakeEverHosted) Remove(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.EverHosted, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.EverHosted{}, reservations.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	k := [3]string{tenantID, string(ecosystem), key}
	rec, ok := f.rows[k]
	if !ok {
		return reservations.EverHosted{}, reservations.ErrNotFound
	}
	delete(f.rows, k)
	return rec, nil
}

var _ reservations.EverHostedStore = (*fakeEverHosted)(nil)

// fakeOverrides is an in-memory reservations.OverrideStore.
type fakeOverrides struct {
	mu   sync.Mutex
	rows map[[3]string]reservations.Override
}

func (f *fakeOverrides) Set(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, by string) (reservations.Override, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.Override{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rows == nil {
		f.rows = map[[3]string]reservations.Override{}
	}
	k := [3]string{tenantID, string(ecosystem), key}
	if o, ok := f.rows[k]; ok {
		return o, nil
	}
	o := reservations.Override{TenantID: tenantID, Ecosystem: ecosystem, Name: key, OverrideBy: by, OverrideAt: time.Now()}
	f.rows[k] = o
	return o, nil
}

func (f *fakeOverrides) Get(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.Override, bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.Override{}, false, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.rows[[3]string{tenantID, string(ecosystem), key}]
	return o, ok, nil
}

func (f *fakeOverrides) Remove(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.Override, error) {
	key, _ := reservations.NameKey(ecosystem, name)
	f.mu.Lock()
	defer f.mu.Unlock()
	k := [3]string{tenantID, string(ecosystem), key}
	o, ok := f.rows[k]
	if !ok {
		return reservations.Override{}, reservations.ErrNotFound
	}
	delete(f.rows, k)
	return o, nil
}

func (f *fakeOverrides) List(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]reservations.Override, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []reservations.Override
	for _, o := range f.rows {
		if o.TenantID == tenantID && (ecosystem == "" || o.Ecosystem == ecosystem) {
			out = append(out, o)
		}
	}
	return out, nil
}

var _ reservations.OverrideStore = (*fakeOverrides)(nil)

// upstreamHit is one request a fake upstream received.
type upstreamHit struct {
	Path, Authorization, Accept string
}

// fakeNpmUpstream is a fake npm registry upstream: it serves a packument
// (200) for the names marked public, answers a configured status for others
// and 404 for everything else, and records the requests it received.
type fakeNpmUpstream struct {
	*httptest.Server
	mu     sync.Mutex
	public map[string]bool
	status map[string]int
	delay  map[string]time.Duration
	hits   []upstreamHit
	// posts are the bodies of the POSTs received (audit requests).
	posts []string
}

func newFakeNpmUpstream(t testing.TB) *fakeNpmUpstream {
	t.Helper()
	u := &fakeNpmUpstream{public: map[string]bool{}, status: map[string]int{}, delay: map[string]time.Duration{}}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			u.mu.Lock()
			u.posts = append(u.posts, string(body))
			u.mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/")
		name, tarball := path, false
		if i := strings.Index(path, "/-/"); i >= 0 {
			name, tarball = path[:i], true
		}
		u.mu.Lock()
		u.hits = append(u.hits, upstreamHit{Path: r.URL.EscapedPath(), Authorization: r.Header.Get("Authorization"), Accept: r.Header.Get("Accept")})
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
		case isPublic && tarball:
			_, _ = w.Write([]byte("public-tarball-bytes"))
		case isPublic:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"` + name + `","versions":{}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *fakeNpmUpstream) setDelay(name string, d time.Duration) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.delay[name] = d
}

func (u *fakeNpmUpstream) auditBodies() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.posts...)
}

func (u *fakeNpmUpstream) setPublic(names ...string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, n := range names {
		u.public[n] = true
	}
}

func (u *fakeNpmUpstream) setStatus(name string, code int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if code == 0 {
		delete(u.status, name)
		return
	}
	u.status[name] = code
}

func (u *fakeNpmUpstream) requests() []upstreamHit {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]upstreamHit(nil), u.hits...)
}

// List makes the fake serve the mirror listing the probe reads.
func (f *fakeRegistries) List(_ context.Context, tenantID string, filter registries.ListFilter) (registries.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var page registries.Page
	for _, r := range f.rows {
		if r.TenantID != tenantID || r.State != registries.StateActive {
			continue
		}
		if (filter.Ecosystem != "" && r.Ecosystem != filter.Ecosystem) || (filter.Kind != "" && r.Kind != filter.Kind) {
			continue
		}
		page.Records = append(page.Records, r)
	}
	return page, nil
}

// wireNamespace puts the stores the namespace and trust rules read on the
// handler and the router's dependencies, with the guardrail asking the
// tenant's real mirror registries through the gateway.
func (e *npmEnv) wireNamespace(res reservations.Store, eh reservations.EverHostedStore, ov reservations.OverrideStore) {
	e.reservations, e.everHosted, e.overrides = res, eh, ov
	e.denier = reservations.NewDenier(res, eh, reservations.WithDenyTTL(0))
	h := e.deps.NpmHosted.(*npmhosted.Handler)
	e.prober = &npmhosted.Prober{Registries: e.deps.Registries, Gateway: e.deps.Gateway, Client: http.DefaultClient, Timeout: 2 * time.Second}
	e.guardrail = &reservations.Guardrail{
		Probers:    map[ecosystem.Ecosystem]reservations.Prober{registries.NPM: e.prober},
		Overrides:  ov,
		EverHosted: eh,
	}
	h.Reservations, h.EverHosted, h.Guardrail = res, e.denier, e.guardrail

	e.deps.Reservations = res
	e.deps.EverHosted = eh
	e.deps.ShadowOverrides = ov
	e.deps.Guardrail = e.guardrail
	e.deps.MirrorDenier = e.denier
	e.deps.DenyInvalidator = e.denier
	e.deps.EverHostedPurgeCheck = reservations.PurgeCheckers{registries.NPM: h}
	e.deps.HostedNameFinders = reservations.HostedNameFinders{registries.NPM: h}
	e.deps.Entitlement = e.ent
	e.deps.Audit = audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: e.audits})
}

// auditSink forwards the audit logger's writes to the test's recorder; the
// store's read methods are not used.
type auditSink struct {
	audit.Store
	rec *recordingAudit
}

func (a auditSink) Record(ctx context.Context, e audit.Event) error { return a.rec.Record(ctx, e) }

var slugCounter atomic.Int64

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(slugCounter.Add(1), 10)
}

// newHosted creates another hosted npm registry of the env's tenant, with
// strict mode off.
func (e *npmEnv) newHosted(t *testing.T, slug string) registries.Registry {
	t.Helper()
	if e.pgStore == nil {
		return e.addHosted(e.tenant(), slug)
	}
	off := false
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: e.tenantID, Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &off,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r
}

// newMirror creates an npm mirror of the env's tenant over upstreamURL.
func (e *npmEnv) newMirror(t *testing.T, slug, upstreamURL string) registries.Registry {
	t.Helper()
	if e.pgStore == nil {
		return e.regs.add(registries.Registry{TenantID: e.tenant(), Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: upstreamURL})
	}
	r, err := e.deps.Registries.Create(t.Context(), registries.Registry{
		TenantID: e.tenantID, Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: upstreamURL,
	})
	if err != nil {
		t.Fatalf("create mirror registry: %v", err)
	}
	return r
}

// setStrict turns strict mode of a hosted registry on or off.
func (e *npmEnv) setStrict(t *testing.T, regID string, on bool) {
	t.Helper()
	var updated registries.Registry
	if e.pgStore != nil {
		var err error
		if updated, err = e.deps.Registries.Update(t.Context(), e.tenantID, regID, registries.Update{StrictMode: &on}); err != nil {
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

// publishTo publishes name@version to the hosted registry at slug.
func publishTo(router http.Handler, slug, name, version, token string) *httptest.ResponseRecorder {
	return doNpmRequest(router, http.MethodPut, "/npm/"+slug+"/"+name, token, buildNpmPublishBody(name, version, name+"@"+version))
}

// apiCall calls the admin API of the env's tenant.
func (e *npmEnv) apiCall(router http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, "/api/v1/tenants/"+e.tenant()+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// reserveOn reserves pattern on the hosted registry regID as an administrator.
func (e *npmEnv) reserveOn(router http.Handler, regID, pattern string, extra map[string]any) *httptest.ResponseRecorder {
	body := map[string]any{"pattern": pattern}
	for k, v := range extra {
		body[k] = v
	}
	return e.apiCall(router, http.MethodPost, "/registries/"+regID+"/reservations", tokenAdmin, body)
}

// auditActions lists the actions recorded so far.
func (e *npmEnv) auditActions() []string {
	var out []string
	for _, ev := range e.audits.all() {
		out = append(out, ev.Action)
	}
	return out
}

// auditEvents returns the recorded events with the action.
func (e *npmEnv) auditEvents(action string) []audit.Event {
	var out []audit.Event
	for _, ev := range e.audits.all() {
		if ev.Action == action {
			out = append(out, ev)
		}
	}
	return out
}

// errorCode is the "code" of an npm write response's JSON error body.
func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("not a JSON body: %q", rec.Body.String())
	}
	return body.Code
}
