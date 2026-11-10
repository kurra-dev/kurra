package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// fakeUpstreamCredStore is an in-memory upstreamcred.Store that applies the
// same validation and tenant scoping as the real one.
type fakeUpstreamCredStore struct {
	mu   sync.Mutex
	rows map[string]upstreamcred.Resolved // by id
	refs map[string][]string              // credential id -> registry ids
	// regURLs maps a registry id to its upstream url, for the narrowing check.
	regURLs map[string]string
	nextID  int
	// failWith, if set, is returned by every method (to exercise 500s).
	failWith error
	// lastFilter is the filter of the latest List call.
	lastFilter upstreamcred.ListFilter
}

func newFakeUpstreamCredStore() *fakeUpstreamCredStore {
	return &fakeUpstreamCredStore{rows: map[string]upstreamcred.Resolved{}, refs: map[string][]string{}, regURLs: map[string]string{}}
}

func (f *fakeUpstreamCredStore) nameTaken(tenantID, name, exceptID string) bool {
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.Name == name && r.ID != exceptID {
			return true
		}
	}
	return false
}

func (f *fakeUpstreamCredStore) Create(_ context.Context, tenantID string, in upstreamcred.New) (upstreamcred.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return upstreamcred.Credential{}, f.failWith
	}
	if err := upstreamcred.Validate(in.Name, in.Description, in.Scheme, in.Username); err != nil {
		return upstreamcred.Credential{}, err
	}
	if err := upstreamcred.ValidateSecret(in.Secret); err != nil {
		return upstreamcred.Credential{}, err
	}
	allowed, err := upstreamcred.NormalizeAllowed(in.AllowedUpstreams)
	if err != nil {
		return upstreamcred.Credential{}, err
	}
	if in.UpstreamRateLimit != nil {
		if err := in.UpstreamRateLimit.Validate(); err != nil {
			return upstreamcred.Credential{}, err
		}
	}
	if f.nameTaken(tenantID, in.Name, "") {
		return upstreamcred.Credential{}, upstreamcred.ErrNameTaken
	}
	f.nextID++
	now := time.Now()
	c := upstreamcred.Credential{
		ID: fmt.Sprintf("cred-%d", f.nextID), TenantID: tenantID, Name: in.Name, Description: in.Description,
		Scheme: in.Scheme, Username: in.Username, CreatedAt: now, UpdatedAt: now,
		SecretRotatedAt: now, Registries: []upstreamcred.RegistryRef{}, AllowedUpstreams: allowed,
		UpstreamRateLimit: in.UpstreamRateLimit,
	}
	f.rows[c.ID] = upstreamcred.Resolved{Credential: c, Secret: in.Secret}
	return c, nil
}

func (f *fakeUpstreamCredStore) get(tenantID, id string) (upstreamcred.Resolved, bool) {
	r, ok := f.rows[id]
	if !ok || r.TenantID != tenantID {
		return upstreamcred.Resolved{}, false
	}
	return r, true
}

func (f *fakeUpstreamCredStore) Get(_ context.Context, tenantID, id string) (upstreamcred.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return upstreamcred.Credential{}, f.failWith
	}
	r, ok := f.get(tenantID, id)
	if !ok {
		return upstreamcred.Credential{}, upstreamcred.ErrNotFound
	}
	return r.Credential, nil
}

func (f *fakeUpstreamCredStore) List(_ context.Context, tenantID string, filter upstreamcred.ListFilter) (upstreamcred.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return upstreamcred.Page{}, f.failWith
	}
	if filter.Cursor == "bad" {
		return upstreamcred.Page{}, pagination.ErrInvalidCursor
	}
	f.lastFilter = filter
	var page upstreamcred.Page
	for i := 1; i <= f.nextID; i++ {
		if r, ok := f.get(tenantID, fmt.Sprintf("cred-%d", i)); ok {
			page.Records = append(page.Records, r.Credential)
		}
	}
	// Plumbing check only: the real store's semantics are tested against
	// Postgres. Here: q is a name substring, schemes filter, name keyset.
	var kept []upstreamcred.Credential
	for _, c := range page.Records {
		if filter.Q != "" && !strings.Contains(strings.ToLower(c.Name), strings.ToLower(filter.Q)) {
			continue
		}
		if len(filter.Schemes) > 0 && !slices.Contains(filter.Schemes, c.Scheme) {
			continue
		}
		kept = append(kept, c)
	}
	slices.SortFunc(kept, func(a, b upstreamcred.Credential) int { return strings.Compare(a.Name, b.Name) })
	page.Total = len(kept)
	if filter.Cursor != "" {
		kept = slices.DeleteFunc(kept, func(c upstreamcred.Credential) bool { return c.Name <= filter.Cursor })
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if filter.All {
		limit = upstreamcred.AllCap
	}
	if len(kept) > limit {
		kept = kept[:limit]
		page.HasMore = true
		page.NextCursor = kept[len(kept)-1].Name
	}
	page.Records = kept
	return page, nil
}

func (f *fakeUpstreamCredStore) Update(_ context.Context, tenantID, id string, u upstreamcred.Update) (upstreamcred.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return upstreamcred.Credential{}, f.failWith
	}
	r, ok := f.get(tenantID, id)
	if !ok {
		return upstreamcred.Credential{}, upstreamcred.ErrNotFound
	}
	if u.Name != nil {
		r.Name = *u.Name
	}
	if u.Description != nil {
		r.Description = *u.Description
	}
	if u.Scheme != nil {
		r.Scheme = *u.Scheme
	}
	if u.Username != nil {
		r.Username = *u.Username
	}
	if u.UpstreamRateLimit != nil {
		r.UpstreamRateLimit = nil
		if u.UpstreamRateLimit.RequestsPerSecond != 0 {
			if err := u.UpstreamRateLimit.Validate(); err != nil {
				return upstreamcred.Credential{}, err
			}
			r.UpstreamRateLimit = u.UpstreamRateLimit
		}
	}
	if u.AllowedUpstreams != nil {
		next, err := upstreamcred.NormalizeAllowed(*u.AllowedUpstreams)
		if err != nil {
			return upstreamcred.Credential{}, err
		}
		if !upstreamcred.SameAllowed(next, r.AllowedUpstreams) {
			if upstreamcred.Widens(r.AllowedUpstreams, next) && u.Secret == nil {
				return upstreamcred.Credential{}, &upstreamcred.InvalidError{Field: "secret", Message: "is required when allowed_upstreams is widened"}
			}
			var outside []string
			for _, regID := range f.refs[id] {
				if reg, ok := f.regURLs[regID]; ok && !upstreamcred.BoundTo(next, reg) {
					outside = append(outside, regID)
				}
			}
			if len(outside) > 0 {
				return upstreamcred.Credential{}, &upstreamcred.BindingInUseError{RegistryIDs: outside}
			}
			r.AllowedUpstreams = next
		}
	}
	if u.Secret != nil {
		if err := upstreamcred.ValidateSecret(*u.Secret); err != nil {
			return upstreamcred.Credential{}, err
		}
		r.Secret = *u.Secret
		r.SecretRotatedAt = time.Now()
	}
	if err := upstreamcred.Validate(r.Name, r.Description, r.Scheme, r.Username); err != nil {
		return upstreamcred.Credential{}, err
	}
	if f.nameTaken(tenantID, r.Name, id) {
		return upstreamcred.Credential{}, upstreamcred.ErrNameTaken
	}
	r.UpdatedAt = time.Now()
	f.rows[id] = r
	out := r.Credential
	for _, regID := range f.refs[id] {
		out.Registries = append(out.Registries, upstreamcred.RegistryRef{ID: regID, State: upstreamcred.StateActive})
	}
	return out, nil
}

func (f *fakeUpstreamCredStore) Delete(_ context.Context, tenantID, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return f.failWith
	}
	if _, ok := f.get(tenantID, id); !ok {
		return upstreamcred.ErrNotFound
	}
	if ids := f.refs[id]; len(ids) > 0 {
		return &upstreamcred.InUseError{RegistryIDs: ids}
	}
	delete(f.rows, id)
	return nil
}

func (f *fakeUpstreamCredStore) Resolve(_ context.Context, tenantID, id string) (upstreamcred.Resolved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.get(tenantID, id)
	if !ok {
		return upstreamcred.Resolved{}, upstreamcred.ErrNotFound
	}
	return r, nil
}

var _ upstreamcred.Store = (*fakeUpstreamCredStore)(nil)

const testSecret = "tok-SUPER-SECRET-value-123"

type upstreamCredEnv struct {
	router http.Handler
	store  *fakeUpstreamCredStore
	regs   *fakeRegistryStore
	audit  *recordingAuditStore
	logs   *bytes.Buffer
}

// newUpstreamCredEnv wires the real router with one token per role, each
// scoped to tenant t1, plus an admin token for t2.
func newUpstreamCredEnv(t *testing.T) *upstreamCredEnv {
	t.Helper()
	tokens := newFakeTokenStore()
	for _, role := range []tenancy.Role{tenancy.RoleAdmin, tenancy.RolePublisher, tenancy.RoleReader, tenancy.RoleAuditor, tenancy.RoleSecurityManager} {
		tokens.tokens["tok-"+string(role)] = auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: role, RoleID: string(role), UserID: "u-" + string(role)}
	}
	tokens.tokens["tok-admin-t2"] = auth.Principal{TenantID: "t2", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), UserID: "u-t2"}

	logs := &bytes.Buffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	store := newFakeUpstreamCredStore()
	regs := newFakeRegistryStore()
	auditLogger, auditStore := newRecordingAudit()
	deps := Deps{
		Tokens:              tokens,
		PermissionResolver:  NewPermissionResolver(rbactest.NewStore(), nil),
		UpstreamCredentials: store,
		Registries:          regs,
		Audit:               auditLogger,

		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         1000,
		RateLimitDefaultBurst:       1000,
		RateLimitDefaultConcurrency: 100,
	}
	return &upstreamCredEnv{router: NewRouter(deps), store: store, regs: regs, audit: auditStore, logs: logs}
}

// testAllowedUpstream is the binding a credential created through do gets
// unless its body names allowed_upstreams itself (null included).
const testAllowedUpstream = "https://registry.example.com"

func (e *upstreamCredEnv) do(method, path, token string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if m, ok := body.(map[string]any); ok && method == http.MethodPost && path == credsPath {
		if _, set := m["allowed_upstreams"]; !set {
			withBinding := map[string]any{"allowed_upstreams": []string{testAllowedUpstream}}
			for k, v := range m {
				withBinding[k] = v
			}
			body = withBinding
		}
	}
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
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

const credsPath = "/api/v1/tenants/t1/upstream-credentials"

func (e *upstreamCredEnv) mustCreate(t *testing.T, name string) upstreamcred.Credential {
	t.Helper()
	return e.mustCreateBound(t, name, testAllowedUpstream)
}

// mustCreateBound creates a bearer credential bound to the given prefixes.
func (e *upstreamCredEnv) mustCreateBound(t *testing.T, name string, allowed ...string) upstreamcred.Credential {
	t.Helper()
	rec := e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": name, "scheme": "bearer", "secret": testSecret, "allowed_upstreams": allowed})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %s: status %d: %s", name, rec.Code, rec.Body.String())
	}
	var c upstreamcred.Credential
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return c
}

type errBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		} `json:"details"`
	} `json:"error"`
}

func decodeErr(t *testing.T, rec *httptest.ResponseRecorder) errBody {
	t.Helper()
	var b errBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return b
}

func TestUpstreamCredentials_CRUDLifecycle(t *testing.T) {
	e := newUpstreamCredEnv(t)

	c := e.mustCreate(t, "npm-ci")
	if c.TenantID != "t1" || c.Name != "npm-ci" || c.Scheme != "bearer" || c.ID == "" {
		t.Fatalf("created = %+v", c)
	}

	rec := e.do(http.MethodGet, credsPath+"/"+c.ID, "tok-auditor", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}

	rec = e.do(http.MethodGet, credsPath, "tok-auditor", nil)
	var list struct {
		Data []upstreamcred.Credential `json:"data"`
		Meta paginationMeta            `json:"meta"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Data) != 1 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	rec = e.do(http.MethodPatch, credsPath+"/"+c.ID, "tok-admin", map[string]any{"name": "renamed", "secret": "rotated-secret-456"})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	resolved, _ := e.store.Resolve(t.Context(), "t1", c.ID)
	if resolved.Name != "renamed" || resolved.Secret != "rotated-secret-456" {
		t.Fatalf("after patch: %+v", resolved)
	}

	rec = e.do(http.MethodDelete, credsPath+"/"+c.ID, "tok-admin", nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete: %d %q", rec.Code, rec.Body.String())
	}
	if rec = e.do(http.MethodGet, credsPath+"/"+c.ID, "tok-admin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", rec.Code)
	}
}

func TestUpstreamCredentials_Authz(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreate(t, "seed")

	// credentials:read is held by admin and auditor; credentials:write by
	// admin only.
	cases := []struct {
		role                string
		wantRead, wantWrite bool
	}{
		{"admin", true, true},
		{"publisher", false, false},
		{"reader", false, false},
		{"security_manager", false, false},
		{"auditor", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.role, func(t *testing.T) {
			tok := "tok-" + tc.role
			expect := func(label string, rec *httptest.ResponseRecorder, allowed bool, okStatus int) {
				t.Helper()
				if allowed {
					if rec.Code != okStatus {
						t.Errorf("%s: status %d, want %d (%s)", label, rec.Code, okStatus, rec.Body.String())
					}
					return
				}
				if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeForbidden {
					t.Errorf("%s: status %d body %s, want 403 forbidden", label, rec.Code, rec.Body.String())
				}
			}
			expect("list", e.do(http.MethodGet, credsPath, tok, nil), tc.wantRead, http.StatusOK)
			expect("get", e.do(http.MethodGet, credsPath+"/"+c.ID, tok, nil), tc.wantRead, http.StatusOK)
			expect("create", e.do(http.MethodPost, credsPath, tok, map[string]any{"name": "n-" + tc.role, "scheme": "bearer", "secret": "x"}), tc.wantWrite, http.StatusCreated)
			expect("patch", e.do(http.MethodPatch, credsPath+"/"+c.ID, tok, map[string]any{"description": "d"}), tc.wantWrite, http.StatusOK)
			// A forbidden delete must leave the credential in place; the
			// allowed case deletes a throwaway one instead.
			victim := c.ID
			if tc.wantWrite {
				victim = e.mustCreate(t, "victim-"+tc.role).ID
			}
			expect("delete", e.do(http.MethodDelete, credsPath+"/"+victim, tok, nil), tc.wantWrite, http.StatusNoContent)
		})
	}

	if rec := e.do(http.MethodGet, credsPath, "bogus-token", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("bad token: status %d, want 401", rec.Code)
	}
	if _, err := e.store.Get(t.Context(), "t1", c.ID); err != nil {
		t.Errorf("seed credential should survive forbidden deletes: %v", err)
	}
}

// A publisher's role must not create credentials; an admin may.
func TestUpstreamCredentials_CreateDeniedToMemberAllowedToAdmin(t *testing.T) {
	e := newUpstreamCredEnv(t)
	body := map[string]any{"name": "ci", "scheme": "bearer", "secret": testSecret}

	if rec := e.do(http.MethodPost, credsPath, "tok-publisher", body); rec.Code != http.StatusForbidden {
		t.Errorf("publisher create: status %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, credsPath, "tok-admin", body); rec.Code != http.StatusCreated {
		t.Errorf("admin create: status %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
}

func TestUpstreamCredentials_TenantIsolation(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreate(t, "t1-private")

	// t2's admin addressing t1's tenant path: tenant mismatch, 403.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, credsPath},
		{http.MethodGet, credsPath + "/" + c.ID},
		{http.MethodPatch, credsPath + "/" + c.ID},
		{http.MethodDelete, credsPath + "/" + c.ID},
		{http.MethodPost, credsPath},
	} {
		rec := e.do(tc.method, tc.path, "tok-admin-t2", map[string]any{"name": "x", "scheme": "bearer", "secret": "y", "description": "z"})
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as t2: status %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	// t2 under its own tenant path cannot see or touch t1's id: 404.
	own := "/api/v1/tenants/t2/upstream-credentials"
	if rec := e.do(http.MethodGet, own+"/"+c.ID, "tok-admin-t2", nil); rec.Code != http.StatusNotFound {
		t.Errorf("get foreign id: %d, want 404", rec.Code)
	}
	if rec := e.do(http.MethodPatch, own+"/"+c.ID, "tok-admin-t2", map[string]any{"name": "hijack"}); rec.Code != http.StatusNotFound {
		t.Errorf("patch foreign id: %d, want 404", rec.Code)
	}
	if rec := e.do(http.MethodDelete, own+"/"+c.ID, "tok-admin-t2", nil); rec.Code != http.StatusNotFound {
		t.Errorf("delete foreign id: %d, want 404", rec.Code)
	}
	rec := e.do(http.MethodGet, own, "tok-admin-t2", nil)
	var list struct {
		Data []upstreamcred.Credential `json:"data"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Data) != 0 {
		t.Errorf("t2 list = %d %s, want empty", rec.Code, rec.Body.String())
	}
	if got, err := e.store.Get(t.Context(), "t1", c.ID); err != nil || got.Name != "t1-private" {
		t.Errorf("t1 credential changed: %+v, %v", got, err)
	}
}

func TestUpstreamCredentials_Validation(t *testing.T) {
	e := newUpstreamCredEnv(t)
	e.mustCreate(t, "taken")

	cases := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"missing name", map[string]any{"scheme": "bearer", "secret": "x"}, "name"},
		{"blank name", map[string]any{"name": "   ", "scheme": "bearer", "secret": "x"}, "name"},
		{"overlong name", map[string]any{"name": strings.Repeat("a", 101), "scheme": "bearer", "secret": "x"}, "name"},
		{"unknown scheme", map[string]any{"name": "n", "scheme": "oauth", "secret": "x"}, "scheme"},
		{"missing scheme", map[string]any{"name": "n", "secret": "x"}, "scheme"},
		{"basic without username", map[string]any{"name": "n", "scheme": "basic", "secret": "x"}, "username"},
		{"missing secret", map[string]any{"name": "n", "scheme": "bearer"}, "secret"},
		{"overlong secret", map[string]any{"name": "n", "scheme": "bearer", "secret": strings.Repeat("s", 8193)}, "secret"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.do(http.MethodPost, credsPath, "tok-admin", tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d, want 422 (%s)", rec.Code, rec.Body.String())
			}
			b := decodeErr(t, rec)
			if b.Error.Code != CodeValidationError || len(b.Error.Details) != 1 || b.Error.Details[0].Field != tc.field {
				t.Fatalf("body = %+v, want validation_error on %q", b, tc.field)
			}
		})
	}

	req := httptest.NewRequest(http.MethodPost, credsPath, strings.NewReader("{not json"))
	req.Header.Set("Authorization", "Bearer tok-admin")
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("malformed JSON: %d, want 400", rec.Code)
	}

	rec = e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "taken", "scheme": "bearer", "secret": "x"})
	if rec.Code != http.StatusConflict || decodeErr(t, rec).Error.Code != CodeConflict {
		t.Errorf("duplicate name: %d %s, want 409 conflict", rec.Code, rec.Body.String())
	}

	other := e.mustCreate(t, "other")
	if rec = e.do(http.MethodPatch, credsPath+"/"+other.ID, "tok-admin", map[string]any{"name": "taken"}); rec.Code != http.StatusConflict {
		t.Errorf("rename to taken: %d, want 409", rec.Code)
	}
	if rec = e.do(http.MethodPatch, credsPath+"/"+other.ID, "tok-admin", map[string]any{}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("empty patch: %d, want 422", rec.Code)
	}
	if rec = e.do(http.MethodPatch, credsPath+"/"+other.ID, "tok-admin", map[string]any{"scheme": "basic"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("patch to basic without username: %d, want 422", rec.Code)
	}
	if rec = e.do(http.MethodPatch, credsPath+"/"+other.ID, "tok-admin", map[string]any{"secret": ""}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("patch with empty secret: %d, want 422", rec.Code)
	}
	if rec = e.do(http.MethodGet, credsPath+"?cursor=bad", "tok-admin", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad cursor: %d, want 400", rec.Code)
	}
}

func TestUpstreamCredentials_DeleteRefusedWhileReferenced(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreate(t, "shared")
	e.store.refs[c.ID] = []string{"reg-1", "reg-2"}

	rec := e.do(http.MethodDelete, credsPath+"/"+c.ID, "tok-admin", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	b := decodeErr(t, rec)
	if b.Error.Code != CodeConflict || len(b.Error.Details) != 2 ||
		b.Error.Details[0].Field != "registry_id" || b.Error.Details[0].Message != "reg-1" || b.Error.Details[1].Message != "reg-2" {
		t.Fatalf("body = %+v, want conflict listing reg-1 and reg-2", b)
	}
	if strings.Contains(rec.Body.String(), testSecret) {
		t.Error("409 body leaks the secret")
	}
	for _, ev := range e.audit.events {
		if ev.Action == audit.ActionUpstreamCredentialDelete {
			t.Errorf("refused delete must not audit a deletion: %+v", ev)
		}
	}
	if _, err := e.store.Get(t.Context(), "t1", c.ID); err != nil {
		t.Fatalf("credential should remain: %v", err)
	}

	e.store.refs[c.ID] = nil
	if rec = e.do(http.MethodDelete, credsPath+"/"+c.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete after detach: %d", rec.Code)
	}
}

func TestUpstreamCredentials_AuditEvents(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreate(t, "audited")
	e.do(http.MethodPatch, credsPath+"/"+c.ID, "tok-admin", map[string]any{"secret": "rotated-secret-456"})
	e.do(http.MethodDelete, credsPath+"/"+c.ID, "tok-admin", nil)
	// A failed request is not audited as a change.
	e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "", "scheme": "bearer", "secret": "x"})

	want := []string{audit.ActionUpstreamCredentialCreate, audit.ActionUpstreamCredentialUpdate, audit.ActionUpstreamCredentialDelete}
	if len(e.audit.events) != len(want) {
		t.Fatalf("events = %+v, want %v", e.audit.events, want)
	}
	for i, ev := range e.audit.events {
		if ev.Action != want[i] || ev.TenantID != "t1" || ev.Actor != "u-admin" || ev.Metadata["credential_id"] != c.ID || ev.Detail != "" {
			t.Errorf("event %d = %+v, want action %s for %s", i, ev, want[i], c.ID)
		}
		serialized, _ := json.Marshal(ev)
		for _, secret := range []string{testSecret, "rotated-secret-456"} {
			if strings.Contains(string(serialized), secret) {
				t.Errorf("event %d contains a secret: %s", i, serialized)
			}
		}
	}
	if got := auditFieldJSON(e.audit.events[1], "changes"); got != `{"secret":{"changed":true}}` {
		t.Errorf("update event should record only that the secret rotated: %s", got)
	}
	if e.audit.events[2].Metadata["name"] != c.Name {
		t.Errorf("delete event should name the credential: %v", e.audit.events[2].Metadata)
	}
}

func TestUpstreamCredentials_NoSecretInResponsesOrLogs(t *testing.T) {
	e := newUpstreamCredEnv(t)
	var bodies []string

	rec := e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "leak-check", "scheme": "basic", "username": "deploy", "secret": testSecret})
	bodies = append(bodies, rec.Body.String())
	var created upstreamcred.Credential
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	bodies = append(bodies,
		e.do(http.MethodGet, credsPath, "tok-admin", nil).Body.String(),
		e.do(http.MethodGet, credsPath+"/"+created.ID, "tok-admin", nil).Body.String(),
		e.do(http.MethodPatch, credsPath+"/"+created.ID, "tok-admin", map[string]any{"secret": testSecret + "-v2"}).Body.String(),
		// Error paths echo nothing back either.
		e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "leak-check", "scheme": "basic", "username": "deploy", "secret": testSecret}).Body.String(),
		e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "bad", "scheme": "nope", "secret": testSecret}).Body.String(),
	)
	e.store.failWith = errors.New("database unavailable")
	bodies = append(bodies, e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "boom", "scheme": "bearer", "secret": testSecret}).Body.String())

	for i, b := range bodies {
		if strings.Contains(b, testSecret) {
			t.Errorf("response %d contains the secret: %s", i, b)
		}
		if strings.Contains(b, `"secret"`) {
			t.Errorf("response %d has a secret field: %s", i, b)
		}
	}
	if strings.Contains(e.logs.String(), testSecret) {
		t.Errorf("logs contain the secret:\n%s", e.logs.String())
	}
	for _, ev := range e.audit.events {
		if s, _ := json.Marshal(ev); strings.Contains(string(s), testSecret) {
			t.Errorf("audit event contains the secret: %s", s)
		}
	}
}

func TestUpstreamCredentials_StoreFailureIs500(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreate(t, "x")
	e.store.failWith = errors.New("boom")
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, credsPath},
		{http.MethodGet, credsPath + "/" + c.ID},
		{http.MethodPatch, credsPath + "/" + c.ID},
		{http.MethodDelete, credsPath + "/" + c.ID},
	} {
		rec := e.do(tc.method, tc.path, "tok-admin", map[string]any{"description": "d"})
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "boom") {
			t.Errorf("%s %s: %d %s, want generic 500", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
