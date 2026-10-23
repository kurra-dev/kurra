package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// fakeRegistryStore is an in-memory registries.Store with the real store's
// tenant scoping, slug uniqueness (slugs are held by removed rows too) and
// state rules.
type fakeRegistryStore struct {
	mu     sync.Mutex
	rows   map[string]registries.Registry
	order  []string
	nextID int
	// failWith, if set, is returned by every method (to exercise 500s).
	failWith error
}

func newFakeRegistryStore() *fakeRegistryStore {
	return &fakeRegistryStore{rows: map[string]registries.Registry{}}
}

func (f *fakeRegistryStore) Create(_ context.Context, r registries.Registry) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.createLocked(r)
}

// activeMirrorsLocked counts the tenant's active mirrors; f.mu is held.
func (f *fakeRegistryStore) activeMirrorsLocked(tenantID string) int {
	n := 0
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.Kind == registries.KindMirror && r.State == registries.StateActive {
			n++
		}
	}
	return n
}

// CreateWithinLimit counts and inserts under one lock, as the Postgres store
// does in one transaction.
func (f *fakeRegistryStore) CreateWithinLimit(_ context.Context, r registries.Registry, maxMirrors int) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	if used := f.activeMirrorsLocked(r.TenantID); r.Kind == registries.KindMirror && maxMirrors > 0 && used >= maxMirrors {
		return registries.Registry{}, &planlimit.Error{Resource: planlimit.Upstreams, Limit: maxMirrors, Used: used}
	}
	return f.createLocked(r)
}

func (f *fakeRegistryStore) createLocked(r registries.Registry) (registries.Registry, error) {
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	addressing, _ := registries.AddressingFor(r.Ecosystem, r.Settings)
	for _, o := range f.rows {
		if o.Slug != r.Slug {
			continue
		}
		if addressing == registries.AddressingHostname && o.Addressing == addressing ||
			o.TenantID == r.TenantID && o.Ecosystem == r.Ecosystem {
			return registries.Registry{}, registries.ErrConflict
		}
	}
	f.nextID++
	r.ID = fmt.Sprintf("reg-%d", f.nextID)
	r.Addressing = addressing
	if addressing == registries.AddressingHostname {
		r.Hostname = r.Slug + ".registry.example.com"
	}
	if r.Settings == nil {
		r.Settings = map[string]any{}
	}
	if r.RetentionDays == 0 {
		r.RetentionDays = registries.DefaultRetentionDays
	}
	for _, o := range f.rows {
		if r.SeedKey != "" && o.TenantID == r.TenantID && o.SeedKey == r.SeedKey {
			return registries.Registry{}, registries.ErrConflict
		}
	}
	if r.Kind != registries.KindHosted {
		r.StrictMode = nil
	} else if r.StrictMode == nil {
		on := true
		r.StrictMode = &on
	}
	r.State = registries.StateActive
	r.CreatedAt = time.Now()
	r.UpdatedAt = r.CreatedAt
	f.rows[r.ID] = r
	f.order = append(f.order, r.ID)
	return r, nil
}

func (f *fakeRegistryStore) find(tenantID, id string, liveOnly bool) (registries.Registry, error) {
	r, ok := f.rows[id]
	if !ok || r.TenantID != tenantID || (liveOnly && r.State != registries.StateActive) {
		return registries.Registry{}, registries.ErrNotFound
	}
	return r, nil
}

func (f *fakeRegistryStore) Get(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	return f.find(tenantID, id, true)
}

func (f *fakeRegistryStore) GetAny(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	return f.find(tenantID, id, false)
}

func (f *fakeRegistryStore) GetBySlug(context.Context, string, ecosystem.Ecosystem, string) (registries.Registry, error) {
	panic("not used by the admin API")
}

func (f *fakeRegistryStore) GetByHostname(context.Context, string) (registries.Registry, error) {
	panic("not used by the admin API")
}

func (f *fakeRegistryStore) FindBySlug(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, slug string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.Ecosystem == ecosystem && r.Slug == slug {
			return r, nil
		}
	}
	return registries.Registry{}, registries.ErrNotFound
}

func (f *fakeRegistryStore) FindByHostname(_ context.Context, hostname string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.Addressing == registries.AddressingHostname && r.Hostname == hostname {
			return r, nil
		}
	}
	return registries.Registry{}, registries.ErrNotFound
}

func (f *fakeRegistryStore) CountMirrors(ctx context.Context, tenantID string) (int, error) {
	return f.CountActive(ctx, tenantID, registries.KindMirror)
}

func (f *fakeRegistryStore) CountActive(_ context.Context, tenantID string, kind registries.Kind) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return 0, f.failWith
	}
	n := 0
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.Kind == kind && r.State == registries.StateActive {
			n++
		}
	}
	return n, nil
}

func (f *fakeRegistryStore) ListSeedKeys(_ context.Context, tenantID string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return nil, f.failWith
	}
	var keys []string
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.SeedKey != "" {
			keys = append(keys, r.SeedKey)
		}
	}
	return keys, nil
}

func (f *fakeRegistryStore) List(_ context.Context, tenantID string, filter registries.ListFilter) (registries.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Page{}, f.failWith
	}
	if filter.Cursor == "bad" {
		return registries.Page{}, pagination.ErrInvalidCursor
	}
	state := filter.State
	if state == "" {
		state = registries.StateActive
	}
	var page registries.Page
	for _, id := range f.order {
		r := f.rows[id]
		if r.TenantID != tenantID || r.State != state ||
			filter.Ecosystem != "" && r.Ecosystem != filter.Ecosystem ||
			filter.Kind != "" && r.Kind != filter.Kind {
			continue
		}
		page.Records = append(page.Records, r)
	}
	return page, nil
}

func (f *fakeRegistryStore) Update(_ context.Context, tenantID, id string, u registries.Update) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	r, err := f.find(tenantID, id, true)
	if err != nil {
		return registries.Registry{}, err
	}
	if u.DisplayName != nil {
		r.DisplayName = *u.DisplayName
	}
	if u.Settings != nil {
		if a, _ := registries.AddressingFor(r.Ecosystem, u.Settings); a != r.Addressing {
			return registries.Registry{}, registries.ErrAddressingChange
		}
		r.Settings = u.Settings
	}
	if u.UpstreamURL != nil {
		r.UpstreamURL = *u.UpstreamURL
	}
	if u.UpstreamCredentialID != nil {
		r.UpstreamCredentialID = *u.UpstreamCredentialID
	}
	if u.RetentionDays != nil {
		r.RetentionDays = *u.RetentionDays
	}
	if u.StrictMode != nil {
		if r.Kind != registries.KindHosted {
			return registries.Registry{}, registries.ErrInvalid
		}
		r.StrictMode = u.StrictMode
	}
	r.UpdatedAt = time.Now()
	f.rows[id] = r
	return r, nil
}

func (f *fakeRegistryStore) Remove(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	r, err := f.find(tenantID, id, false)
	if err != nil {
		return registries.Registry{}, err
	}
	if r.State != registries.StateActive {
		return registries.Registry{}, registries.ErrState
	}
	now := time.Now()
	r.State, r.DeletedAt, r.UpdatedAt = registries.StateRemoved, &now, now
	f.rows[id] = r
	return r, nil
}

func (f *fakeRegistryStore) Restore(ctx context.Context, tenantID, id string, now time.Time) (registries.Registry, error) {
	return f.RestoreWithinLimit(ctx, tenantID, id, now, 0)
}

// RestoreWithinLimit checks state, then retention, then the limit, in the
// Postgres store's order.
func (f *fakeRegistryStore) RestoreWithinLimit(_ context.Context, tenantID, id string, now time.Time, maxMirrors int) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	r, err := f.find(tenantID, id, false)
	if err != nil {
		return registries.Registry{}, err
	}
	if r.State != registries.StateRemoved {
		return registries.Registry{}, registries.ErrState
	}
	if registries.PastRetention(r, now) {
		return registries.Registry{}, registries.ErrRetentionExpired
	}
	if used := f.activeMirrorsLocked(tenantID); r.Kind == registries.KindMirror && maxMirrors > 0 && used >= maxMirrors {
		return registries.Registry{}, &planlimit.Error{Resource: planlimit.Upstreams, Limit: maxMirrors, Used: used}
	}
	r.State, r.DeletedAt = registries.StateActive, nil
	f.rows[id] = r
	return r, nil
}

func (f *fakeRegistryStore) MarkPurged(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return registries.Registry{}, f.failWith
	}
	r, err := f.find(tenantID, id, false)
	if err != nil {
		return registries.Registry{}, err
	}
	switch r.State {
	case registries.StateActive:
		return registries.Registry{}, registries.ErrState
	case registries.StateRemoved:
		now := time.Now()
		r.State, r.PurgedAt = registries.StatePurged, &now
		f.rows[id] = r
	}
	return r, nil
}

func (f *fakeRegistryStore) MarkContentDeleted(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, err := f.find(tenantID, id, false)
	if err != nil {
		return registries.Registry{}, err
	}
	if r.State != registries.StatePurged {
		return registries.Registry{}, registries.ErrState
	}
	if r.ContentDeletedAt == nil {
		now := time.Now()
		r.ContentDeletedAt = &now
		f.rows[id] = r
	}
	return r, nil
}

func (f *fakeRegistryStore) ListPurgeDue(context.Context, time.Time, int) ([]registries.Registry, error) {
	return nil, nil
}

// ageRemoval pretends the registry was removed d ago.
func (f *fakeRegistryStore) ageRemoval(id string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.rows[id]
	past := time.Now().Add(-d)
	r.DeletedAt = &past
	f.rows[id] = r
}

var _ registries.Store = (*fakeRegistryStore)(nil)

// fakeEntitlement grants FeatureHostedRegistry according to licensed.
type fakeEntitlement struct {
	licensed bool
	err      error
}

func (f *fakeEntitlement) LimitsFor(context.Context, string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}

func (f *fakeEntitlement) HasFeature(_ context.Context, _ string, feature entitlement.Feature) (bool, error) {
	return f.licensed && feature == entitlement.FeatureHostedRegistry, f.err
}

// upstreamCredNew is a bearer credential bound to the origin publicUpstream
// lives on (and the other 93.184.216.34 paths the tests repoint to).
func upstreamCredNew(name string) upstreamcred.New {
	return upstreamcred.New{
		Name: name, Scheme: upstreamcred.SchemeBearer, Secret: testSecret,
		AllowedUpstreams: []string{"https://93.184.216.34"},
	}
}

type registryEnv struct {
	router http.Handler
	store  *fakeRegistryStore
	creds  *fakeUpstreamCredStore
	ent    *fakeEntitlement
	rs     *fakeReservationStore
	sk     *fakeSigningKeyStore
	eh     *fakeEverHostedStore
	purge  *fakePurgeCheck
	deny   *recordingDenyInvalidator
	audit  *recordingAuditStore
	// content is the tenant blob store purge deletes from. A test can swap
	// in a store without the prefix seam or one that fails.
	content    storage.Store
	contentErr error
	// cache says which registries' prefixes hold catalogued content.
	cache *fakeMirrorCache
}

// fakeMirrorCache is a MirrorCache over a set of prefixes holding content.
type fakeMirrorCache struct {
	prefixes  map[string]bool
	forgotten []string
}

func (f *fakeMirrorCache) HasPrefix(_ context.Context, _, prefix string) (bool, error) {
	return f.prefixes[prefix], nil
}

func (f *fakeMirrorCache) ForgetPrefix(_ context.Context, _, prefix string) (int, error) {
	f.forgotten = append(f.forgotten, prefix)
	delete(f.prefixes, prefix)
	return 1, nil
}

func (e *registryEnv) contentStore() (storage.Store, error) {
	return e.content, e.contentErr
}

// noPrefixStore hides the PrefixStore methods of the store it wraps.
type noPrefixStore struct{ storage.Store }

// failingPrefixStore fails DeletePrefix after counting the call.
type failingPrefixStore struct {
	*memstore.Store
	calls *int
}

func (f failingPrefixStore) DeletePrefix(context.Context, string) (int, error) {
	*f.calls++
	return 0, errors.New("s3 unavailable")
}

// newRegistryEnv wires the real router with one token per role for tenant
// t1, plus an admin token for t2. The organization is licensed for hosted
// registries unless a test flips ent.licensed.
// A mutate function may change the Deps before the router is built.
func newRegistryEnv(t *testing.T, mutate ...func(*Deps)) *registryEnv {
	t.Helper()
	tokens := newFakeTokenStore()
	for _, role := range []tenancy.Role{tenancy.RoleAdmin, tenancy.RolePublisher, tenancy.RoleReader, tenancy.RoleAuditor, tenancy.RoleSecurityManager} {
		tokens.tokens["tok-"+string(role)] = auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: role, RoleID: string(role), UserID: "u-" + string(role)}
	}
	tokens.tokens["tok-admin-t2"] = auth.Principal{TenantID: "t2", OrganizationID: "o1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), UserID: "u-t2"}

	// Custom roles that split registries:admin from registries:hard_delete,
	// and npm:publish from npm:delete.
	rbacStore := rbactest.NewStore()
	for token, perms := range map[string][]string{
		"tok-admin-no-purge": rbactest.Keys(rbac.PermissionRegistriesAdmin, rbac.PermissionRegistriesRead),
		"tok-purge-only":     rbactest.Keys(rbac.PermissionRegistriesHardDelete, rbac.PermissionRegistriesRead),
		"tok-npm-publish":    rbactest.Keys(rbac.PermissionNPMPublish, rbac.PermissionNPMPull, rbac.PermissionRegistriesRead),
		"tok-npm-delete":     rbactest.Keys(rbac.PermissionNPMDelete, rbac.PermissionRegistriesRead),
	} {
		role, err := rbacStore.CreateRole(t.Context(), "t1", token, "", perms)
		if err != nil {
			t.Fatalf("CreateRole: %v", err)
		}
		tokens.tokens[token] = auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: role.ID, UserID: "u-" + token}
	}

	tokens.tokens["tok-admin-o2"] = auth.Principal{TenantID: "t3", OrganizationID: "o2", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), UserID: "u-o2"}

	e := &registryEnv{
		store: newFakeRegistryStore(), creds: newFakeUpstreamCredStore(),
		ent: &fakeEntitlement{licensed: true}, content: memstore.New(),
		cache: &fakeMirrorCache{prefixes: map[string]bool{}},
	}
	// t1 and t2 share an organization; t3 is in another.
	e.rs = newFakeReservationStore(e.store, map[string]string{"t1": "o1", "t2": "o1", "t3": "o2"})
	e.sk = newFakeSigningKeyStore(e.store)
	e.eh, e.purge, e.deny = newFakeEverHostedStore(), &fakePurgeCheck{}, &recordingDenyInvalidator{}
	auditLogger, auditStore := newRecordingAudit()
	e.audit = auditStore
	deps := Deps{
		Tokens:               tokens,
		PermissionResolver:   NewPermissionResolver(rbacStore, nil),
		Registries:           e.store,
		Reservations:         e.rs,
		SigningKeys:          e.sk,
		EverHosted:           e.eh,
		EverHostedPurgeCheck: e.purge,
		DenyInvalidator:      e.deny,
		UpstreamCredentials:  e.creds,
		Entitlement:          e.ent,
		Audit:                auditLogger,
		MirrorCache:          e.cache,
		RegistryContent: func(context.Context, string) (storage.Store, error) {
			return e.contentStore()
		},

		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         1000,
		RateLimitDefaultBurst:       1000,
		RateLimitDefaultConcurrency: 100,
	}
	for _, m := range mutate {
		m(&deps)
	}
	e.router = NewRouter(deps)
	return e
}

func (e *registryEnv) do(method, path, token string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	switch b := body.(type) {
	case nil:
	case string:
		buf.WriteString(b)
	default:
		if err := json.NewEncoder(&buf).Encode(b); err != nil {
			panic(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

const (
	registriesPath = "/api/v1/tenants/t1/registries"
	// A literal public address: validation needs no DNS lookup.
	publicUpstream = "https://93.184.216.34/npm"
)

func mirrorBody(slug string) map[string]any {
	return map[string]any{"ecosystem": "npm", "kind": "mirror", "slug": slug, "upstream_url": publicUpstream}
}

func (e *registryEnv) mustCreate(t *testing.T, body map[string]any) registries.Registry {
	t.Helper()
	rec := e.do(http.MethodPost, registriesPath, "tok-admin", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %v: status %d: %s", body["slug"], rec.Code, rec.Body.String())
	}
	var r registries.Registry
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return r
}

func (e *registryEnv) auditActions() []string {
	var out []string
	for _, ev := range e.audit.events {
		out = append(out, ev.Action)
	}
	return out
}

func TestRegistries_CRUDLifecycle(t *testing.T) {
	e := newRegistryEnv(t)

	r := e.mustCreate(t, mirrorBody("npmjs"))
	if r.TenantID != "t1" || r.Slug != "npmjs" || r.DisplayName != "npmjs" || r.Kind != registries.KindMirror ||
		r.State != registries.StateActive || r.Addressing != registries.AddressingPath || r.ID == "" {
		t.Fatalf("created = %+v", r)
	}

	if rec := e.do(http.MethodGet, registriesPath+"/"+r.ID, "tok-reader", nil); rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	rec := e.do(http.MethodGet, registriesPath, "tok-reader", nil)
	var list struct {
		Data []registries.Registry `json:"data"`
		Meta paginationMeta        `json:"meta"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Data) != 1 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	rec = e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{
		"display_name": "Public npm", "settings": map[string]any{}, "upstream_url": "https://93.184.216.35/",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	got, _ := e.store.GetAny(t.Context(), "t1", r.ID)
	if got.DisplayName != "Public npm" || got.UpstreamURL != "https://93.184.216.35/" || len(got.Settings) != 0 || got.Slug != "npmjs" {
		t.Fatalf("after patch: %+v", got)
	}

	rec = e.do(http.MethodDelete, registriesPath+"/"+r.ID, "tok-admin", nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete: %d %q", rec.Code, rec.Body.String())
	}
	got, _ = e.store.GetAny(t.Context(), "t1", r.ID)
	if got.State != registries.StateRemoved || got.DeletedAt == nil {
		t.Fatalf("after delete: %+v", got)
	}

	// Removed: gone from the default list, visible with state=removed and by id.
	rec = e.do(http.MethodGet, registriesPath, "tok-admin", nil)
	list.Data = nil
	if _ = json.Unmarshal(rec.Body.Bytes(), &list); len(list.Data) != 0 {
		t.Fatalf("removed registry still listed: %s", rec.Body.String())
	}
	rec = e.do(http.MethodGet, registriesPath+"?state=removed", "tok-admin", nil)
	list.Data = nil
	if _ = json.Unmarshal(rec.Body.Bytes(), &list); len(list.Data) != 1 || list.Data[0].State != registries.StateRemoved {
		t.Fatalf("state=removed list: %s", rec.Body.String())
	}
	if rec = e.do(http.MethodGet, registriesPath+"/"+r.ID, "tok-admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("get removed: %d", rec.Code)
	}
	// Removing again is a no-op, and a removed registry can no longer be patched.
	if rec = e.do(http.MethodDelete, registriesPath+"/"+r.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("second delete: %d", rec.Code)
	}
	if rec = e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"display_name": "x"}); rec.Code != http.StatusNotFound {
		t.Fatalf("patch removed: %d", rec.Code)
	}

	// The slug stays taken after removal.
	if rec = e.do(http.MethodPost, registriesPath, "tok-admin", mirrorBody("npmjs")); rec.Code != http.StatusConflict {
		t.Fatalf("recreate removed slug: %d %s", rec.Code, rec.Body.String())
	}

	want := []string{audit.ActionRegistryCreate, audit.ActionRegistryUpdate, audit.ActionRegistryDelete}
	if got := e.auditActions(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("audit actions = %v, want %v", got, want)
	}
}

func TestRegistries_Authz(t *testing.T) {
	e := newRegistryEnv(t)
	seed := e.mustCreate(t, mirrorBody("seed"))

	// Reads are gated by registries:read, held by every system role;
	// writes need registries:admin, held by admin only.
	for _, role := range []string{"admin", "publisher", "reader", "auditor", "security_manager"} {
		t.Run(role, func(t *testing.T) {
			tok := "tok-" + role
			wantWrite := role == "admin"
			for _, p := range []string{registriesPath, registriesPath + "/" + seed.ID} {
				want := http.StatusOK
				if rec := e.do(http.MethodGet, p, tok, nil); rec.Code != want {
					t.Errorf("GET %s as %s: %d, want %d", p, role, rec.Code, want)
				}
			}
			writes := []struct {
				method, path string
				body         any
			}{
				{http.MethodPost, registriesPath, mirrorBody("authz-" + role)},
				{http.MethodPatch, registriesPath + "/" + seed.ID, map[string]any{"display_name": "n"}},
				{http.MethodDelete, registriesPath + "/does-not-exist", nil},
			}
			for _, w := range writes {
				rec := e.do(w.method, w.path, tok, w.body)
				if wantWrite && rec.Code == http.StatusForbidden {
					t.Errorf("%s %s as %s: forbidden", w.method, w.path, role)
				}
				if !wantWrite && rec.Code != http.StatusForbidden {
					t.Errorf("%s %s as %s: %d, want 403", w.method, w.path, role, rec.Code)
				}
			}
		})
	}
	if rec := e.do(http.MethodGet, registriesPath, "bogus", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token: %d", rec.Code)
	}
}

func TestRegistries_TenantIsolation(t *testing.T) {
	e := newRegistryEnv(t)
	r := e.mustCreate(t, mirrorBody("npmjs"))

	// t2's admin on t1's path: 403.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, registriesPath},
		{http.MethodGet, registriesPath + "/" + r.ID},
		{http.MethodDelete, registriesPath + "/" + r.ID},
	} {
		if rec := e.do(tc.method, tc.path, "tok-admin-t2", nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d, want 403", tc.method, tc.path, rec.Code)
		}
	}
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin-t2", mirrorBody("other")); rec.Code != http.StatusForbidden {
		t.Errorf("create on t1 as t2: %d", rec.Code)
	}

	// t1's registry id on t2's own path: 404, and it is untouched.
	t2 := "/api/v1/tenants/t2/registries/" + r.ID
	for _, m := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		if rec := e.do(m, t2, "tok-admin-t2", map[string]any{"display_name": "hijack"}); rec.Code != http.StatusNotFound {
			t.Errorf("%s via t2: %d, want 404", m, rec.Code)
		}
	}
	got, _ := e.store.GetAny(t.Context(), "t1", r.ID)
	if got.State != registries.StateActive || got.DisplayName != "npmjs" {
		t.Fatalf("t1 registry modified: %+v", got)
	}
	// t2 sees none of t1's registries.
	rec := e.do(http.MethodGet, "/api/v1/tenants/t2/registries", "tok-admin-t2", nil)
	var list struct {
		Data []registries.Registry `json:"data"`
	}
	if _ = json.Unmarshal(rec.Body.Bytes(), &list); len(list.Data) != 0 {
		t.Fatalf("t2 list: %s", rec.Body.String())
	}
	// Same slug in another tenant is fine.
	if rec := e.do(http.MethodPost, "/api/v1/tenants/t2/registries", "tok-admin-t2", mirrorBody("npmjs")); rec.Code != http.StatusCreated {
		t.Fatalf("t2 create same slug: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistries_CreateStrictMode(t *testing.T) {
	e := newRegistryEnv(t)

	// Default: strict, and no strict_mode audit entry.
	def := e.mustCreate(t, map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "default"})
	if def.StrictMode == nil || !*def.StrictMode {
		t.Fatalf("default strict_mode = %v, want true", def.StrictMode)
	}
	if slices.Contains(e.auditActions(), audit.ActionRegistryStrictMode) {
		t.Fatalf("a create without strict_mode was audited as a strict mode change: %v", e.auditActions())
	}

	// Off in the same request, and audited.
	loose := e.mustCreate(t, map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "loose", "strict_mode": false})
	if loose.StrictMode == nil || *loose.StrictMode {
		t.Fatalf("strict_mode = %v, want false", loose.StrictMode)
	}
	var detail string
	for _, ev := range e.audit.events {
		if ev.Action == audit.ActionRegistryStrictMode {
			detail = ev.Detail
		}
	}
	if !strings.Contains(detail, "strict_mode=false") {
		t.Fatalf("strict_mode audit detail = %q, want strict_mode=false", detail)
	}

	// An explicit true is accepted and audited too.
	strict := e.mustCreate(t, map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "strict", "strict_mode": true})
	if strict.StrictMode == nil || !*strict.StrictMode {
		t.Fatalf("strict_mode = %v, want true", strict.StrictMode)
	}

	// A mirror has no strict mode.
	body := mirrorBody("mirror-strict")
	body["strict_mode"] = false
	rec := e.do(http.MethodPost, registriesPath, "tok-admin", body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mirror with strict_mode: status %d: %s", rec.Code, rec.Body.String())
	}
	if b := decodeErr(t, rec); len(b.Error.Details) == 0 || b.Error.Details[0].Field != "strict_mode" {
		t.Fatalf("error = %+v, want field strict_mode", b.Error)
	}

	// An unlicensed organization cannot create a hosted registry, strict or not.
	e.ent.licensed = false
	rec = e.do(http.MethodPost, registriesPath, "tok-admin", map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "nope", "strict_mode": false})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed create: status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRegistries_CreateValidation(t *testing.T) {
	e := newRegistryEnv(t)
	cred, _ := e.creds.Create(t.Context(), "t1", upstreamCredNew("c1"))
	otherCred, _ := e.creds.Create(t.Context(), "t2", upstreamCredNew("c2"))

	with := func(kv ...any) map[string]any {
		b := mirrorBody("ok-slug")
		for i := 0; i < len(kv); i += 2 {
			b[kv[i].(string)] = kv[i+1]
		}
		return b
	}
	cases := []struct {
		name      string
		body      map[string]any
		wantField string
	}{
		{"unknown ecosystem", with("ecosystem", "oci"), "ecosystem"},
		{"missing ecosystem", with("ecosystem", ""), "ecosystem"},
		{"bad kind", with("kind", "virtual"), "kind"},
		{"uppercase slug", with("slug", "NpmJS"), "slug"},
		{"leading hyphen slug", with("slug", "-a"), "slug"},
		{"empty slug", with("slug", ""), "slug"},
		{"reserved hostname slug", with("ecosystem", "docker", "slug", "www"), "slug"},
		{"long display name", with("display_name", strings.Repeat("x", 101)), "display_name"},
		{"mirror without upstream", with("upstream_url", ""), "upstream_url"},
		{"relative upstream", with("upstream_url", "registry.npmjs.org"), "upstream_url"},
		{"ftp upstream", with("upstream_url", "ftp://93.184.216.34/"), "upstream_url"},
		{"upstream with userinfo", with("upstream_url", "https://u:p@93.184.216.34/"), "upstream_url"},
		{"loopback upstream", with("upstream_url", "http://127.0.0.1:4873"), "upstream_url"},
		{"private upstream", with("upstream_url", "http://10.1.2.3/"), "upstream_url"},
		{"metadata upstream", with("upstream_url", "http://169.254.169.254/latest"), "upstream_url"},
		{"azure wireserver upstream", with("upstream_url", "http://168.63.129.16/machine"), "upstream_url"},
		{"localhost upstream", with("upstream_url", "http://localhost:8080/"), "upstream_url"},
		{"unknown credential", with("upstream_credential_id", "nope"), "upstream_credential_id"},
		{"other tenant's credential", with("upstream_credential_id", otherCred.ID), "upstream_credential_id"},
		{"hosted with upstream", map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "h", "upstream_url": publicUpstream}, "kind"},
		{"hosted with credential", map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "h", "upstream_credential_id": cred.ID}, "kind"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.do(http.MethodPost, registriesPath, "tok-admin", tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			b := decodeErr(t, rec)
			if b.Error.Code != CodeValidationError || len(b.Error.Details) == 0 || b.Error.Details[0].Field != tc.wantField {
				t.Fatalf("error = %+v, want field %q", b.Error, tc.wantField)
			}
		})
	}
	if len(e.store.rows) != 0 {
		t.Fatalf("invalid creates stored %d rows", len(e.store.rows))
	}

	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", "{not json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body: %d", rec.Code)
	}

	// Valid ones: a credential of the tenant, and a hostname-addressed ecosystem.
	r := e.mustCreate(t, with("upstream_credential_id", cred.ID, "display_name", " Mine "))
	if r.UpstreamCredentialID != cred.ID || r.DisplayName != "Mine" {
		t.Fatalf("created = %+v", r)
	}
	d := e.mustCreate(t, map[string]any{"ecosystem": "docker", "kind": "mirror", "slug": "hub", "upstream_url": "https://93.184.216.34"})
	if d.Addressing != registries.AddressingHostname || d.Hostname != "hub.registry.example.com" {
		t.Fatalf("docker registry = %+v", d)
	}
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", with()); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate slug: %d", rec.Code)
	}
}

func TestRegistries_UpdateValidation(t *testing.T) {
	e := newRegistryEnv(t)
	r := e.mustCreate(t, mirrorBody("npmjs"))
	otherCred, _ := e.creds.Create(t.Context(), "t2", upstreamCredNew("c2"))
	p := registriesPath + "/" + r.ID

	for _, field := range []string{"slug", "ecosystem", "kind", "addressing"} {
		t.Run("immutable "+field, func(t *testing.T) {
			rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{field: "x", "display_name": "n"})
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			b := decodeErr(t, rec)
			if b.Error.Details[0].Field != field || !strings.Contains(b.Error.Message, "cannot be changed") {
				t.Fatalf("error = %+v", b.Error)
			}
		})
	}
	cases := []struct {
		name string
		body any
		code int
	}{
		{"no fields", map[string]any{}, http.StatusUnprocessableEntity},
		{"empty display name", map[string]any{"display_name": " "}, http.StatusUnprocessableEntity},
		{"loopback upstream", map[string]any{"upstream_url": "http://127.0.0.1/"}, http.StatusUnprocessableEntity},
		{"empty upstream", map[string]any{"upstream_url": ""}, http.StatusUnprocessableEntity},
		{"foreign credential", map[string]any{"upstream_credential_id": otherCred.ID}, http.StatusUnprocessableEntity},
		{"malformed", "{oops", http.StatusBadRequest},
		{"not an object", "[1]", http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if rec := e.do(http.MethodPatch, p, "tok-admin", tc.body); rec.Code != tc.code {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.code, rec.Body.String())
			}
		})
	}
	t.Run("oversized body", func(t *testing.T) {
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"display_name": strings.Repeat("a", DefaultJSONBodyLimit)})
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status %d, want 413: %.200s", rec.Code, rec.Body.String())
		}
	})
	got, _ := e.store.GetAny(t.Context(), "t1", r.ID)
	if got.DisplayName != "npmjs" || got.UpstreamURL != publicUpstream {
		t.Fatalf("rejected updates changed the row: %+v", got)
	}

	// A credential can be attached and detached again.
	cred, _ := e.creds.Create(t.Context(), "t1", upstreamCredNew("mine"))
	if rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"upstream_credential_id": cred.ID}); rec.Code != http.StatusOK {
		t.Fatalf("attach: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"upstream_credential_id": ""}); rec.Code != http.StatusOK {
		t.Fatalf("detach: %d %s", rec.Code, rec.Body.String())
	}
	if got, _ = e.store.GetAny(t.Context(), "t1", r.ID); got.UpstreamCredentialID != "" {
		t.Fatalf("credential still attached: %+v", got)
	}

	// Settings may not move a registry between addressing schemes.
	h := e.mustCreate(t, map[string]any{"ecosystem": "helm", "kind": "mirror", "slug": "charts", "upstream_url": publicUpstream})
	rec := e.do(http.MethodPatch, registriesPath+"/"+h.ID, "tok-admin", map[string]any{"settings": map[string]any{"oci": true}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("addressing change: %d %s", rec.Code, rec.Body.String())
	}

	// A hosted registry has no upstream to change.
	hosted := e.mustCreate(t, map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "internal"})
	rec = e.do(http.MethodPatch, registriesPath+"/"+hosted.ID, "tok-admin", map[string]any{"upstream_url": publicUpstream})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("hosted upstream: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistries_ListFilters(t *testing.T) {
	e := newRegistryEnv(t)
	e.mustCreate(t, mirrorBody("a"))
	e.mustCreate(t, map[string]any{"ecosystem": "pypi", "kind": "mirror", "slug": "p", "upstream_url": publicUpstream})
	e.mustCreate(t, map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "h"})
	gone := e.mustCreate(t, mirrorBody("gone"))
	e.do(http.MethodDelete, registriesPath+"/"+gone.ID, "tok-admin", nil)

	count := func(q string) int {
		t.Helper()
		rec := e.do(http.MethodGet, registriesPath+q, "tok-admin", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list %s: %d %s", q, rec.Code, rec.Body.String())
		}
		var list struct {
			Data []registries.Registry `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &list)
		return len(list.Data)
	}
	for q, want := range map[string]int{
		"": 3, "?ecosystem=npm": 2, "?kind=hosted": 1, "?kind=mirror": 2,
		"?ecosystem=npm&kind=mirror": 1, "?state=removed": 1, "?state=active": 3,
	} {
		if got := count(q); got != want {
			t.Errorf("list %q = %d, want %d", q, got, want)
		}
	}
	for _, q := range []string{"?ecosystem=oci", "?kind=virtual", "?state=bogus", "?cursor=bad"} {
		if rec := e.do(http.MethodGet, registriesPath+q, "tok-admin", nil); rec.Code != http.StatusBadRequest {
			t.Errorf("list %q: %d, want 400", q, rec.Code)
		}
	}
}

func TestRegistries_HostedEntitlement(t *testing.T) {
	hosted := map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "internal"}

	t.Run("licensed", func(t *testing.T) {
		e := newRegistryEnv(t)
		if r := e.mustCreate(t, hosted); r.Kind != registries.KindHosted || r.UpstreamURL != "" {
			t.Fatalf("created = %+v", r)
		}
	})
	t.Run("lapsed entitlement blocks create only", func(t *testing.T) {
		e := newRegistryEnv(t)
		r := e.mustCreate(t, hosted) // created while licensed
		e.ent.licensed = false

		rec := e.do(http.MethodPost, registriesPath, "tok-admin", map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "second"})
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeQuotaExceeded {
			t.Fatalf("create while lapsed: %d %s", rec.Code, rec.Body.String())
		}
		if len(e.store.rows) != 1 {
			t.Fatalf("lapsed create stored a row")
		}
		// Reads, updates and removal keep working.
		if rec := e.do(http.MethodGet, registriesPath+"/"+r.ID, "tok-reader", nil); rec.Code != http.StatusOK {
			t.Fatalf("get while lapsed: %d", rec.Code)
		}
		if rec := e.do(http.MethodGet, registriesPath, "tok-reader", nil); rec.Code != http.StatusOK {
			t.Fatalf("list while lapsed: %d", rec.Code)
		}
		if rec := e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"display_name": "renamed"}); rec.Code != http.StatusOK {
			t.Fatalf("patch while lapsed: %d", rec.Code)
		}
		if rec := e.do(http.MethodDelete, registriesPath+"/"+r.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
			t.Fatalf("delete while lapsed: %d", rec.Code)
		}
		// Mirrors are never gated.
		if rec := e.do(http.MethodPost, registriesPath, "tok-admin", mirrorBody("mirror")); rec.Code != http.StatusCreated {
			t.Fatalf("mirror while lapsed: %d", rec.Code)
		}
	})
	t.Run("static checker never grants", func(t *testing.T) {
		if ok, _ := (entitlement.Static{}).HasFeature(t.Context(), "o1", entitlement.FeatureHostedRegistry); ok {
			t.Fatal("Static grants hosted registries")
		}
		e := newRegistryEnv(t)
		e.router = NewRouter(Deps{
			Tokens:             e.tokenStoreForStatic(),
			PermissionResolver: NewPermissionResolver(rbactest.NewStore(), nil),
			Registries:         e.store, UpstreamCredentials: e.creds, Entitlement: entitlement.Static{},

			RateLimitTokens: ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
			RateLimitDefaultRPS: 1000, RateLimitDefaultBurst: 1000, RateLimitDefaultConcurrency: 100,
		})
		if rec := e.do(http.MethodPost, registriesPath, "tok-admin", hosted); rec.Code != http.StatusForbidden {
			t.Fatalf("status %d", rec.Code)
		}
	})
	t.Run("lookup failure fails closed", func(t *testing.T) {
		e := newRegistryEnv(t)
		e.ent.err = errors.New("license service down")
		if rec := e.do(http.MethodPost, registriesPath, "tok-admin", hosted); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d", rec.Code)
		}
		if len(e.store.rows) != 0 {
			t.Fatal("created despite lookup failure")
		}
	})
}

func (e *registryEnv) tokenStoreForStatic() *fakeTokenStore {
	tokens := newFakeTokenStore()
	tokens.tokens["tok-admin"] = auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), UserID: "u-admin"}
	return tokens
}

func TestRegistries_AuditEventsCarryNoSecrets(t *testing.T) {
	e := newRegistryEnv(t)
	credNew := upstreamCredNew("c")
	credNew.AllowedUpstreams = append(credNew.AllowedUpstreams, "https://93.184.216.40")
	cred, _ := e.creds.Create(t.Context(), "t1", credNew)
	body := mirrorBody("npmjs")
	body["upstream_credential_id"] = cred.ID
	r := e.mustCreate(t, body)
	e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"upstream_url": "https://93.184.216.40/private-path"})
	e.do(http.MethodDelete, registriesPath+"/"+r.ID, "tok-admin", nil)

	if len(e.audit.events) != 3 {
		t.Fatalf("events = %d", len(e.audit.events))
	}
	for _, ev := range e.audit.events {
		if ev.TenantID != "t1" || ev.Actor != "u-admin" {
			t.Errorf("event scope = %+v", ev)
		}
		for _, want := range []string{"registry_id=" + r.ID, `slug="npmjs"`, "ecosystem=npm", "kind=mirror"} {
			if !strings.Contains(ev.Detail, want) {
				t.Errorf("%s detail %q lacks %q", ev.Action, ev.Detail, want)
			}
		}
		if strings.Contains(ev.Detail, "private-path") || strings.Contains(ev.Detail, testSecret) {
			t.Errorf("%s detail leaks a value: %q", ev.Action, ev.Detail)
		}
	}
	if !strings.Contains(e.audit.events[1].Detail, "changed=upstream_url") {
		t.Errorf("update detail = %q", e.audit.events[1].Detail)
	}
}

func TestRegistries_StoreFailuresAre500(t *testing.T) {
	e := newRegistryEnv(t)
	r := e.mustCreate(t, mirrorBody("npmjs"))
	e.store.failWith = errors.New("db down: connection string postgres://secret")

	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, registriesPath, mirrorBody("b")},
		{http.MethodGet, registriesPath, nil},
		{http.MethodGet, registriesPath + "/" + r.ID, nil},
		{http.MethodPatch, registriesPath + "/" + r.ID, map[string]any{"display_name": "x"}},
		{http.MethodDelete, registriesPath + "/" + r.ID, nil},
	} {
		rec := e.do(tc.method, tc.path, "tok-admin", tc.body)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
