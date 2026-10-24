package netallowlist

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/orgaccess/orgaccesstest"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeTokenStore is a minimal auth.TokenStore.
type fakeTokenStore struct {
	validToken string
	principal  auth.Principal
}

func (f *fakeTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	return auth.Token{}, nil
}
func (f *fakeTokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	if plaintext != f.validToken {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return f.principal, nil
}
func (f *fakeTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error { return nil }
func (f *fakeTokenStore) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}
func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

// fakeStore is an in-memory Store, real (not dumb) enough to exercise
// conflict/not-found behavior.
type fakeStore struct {
	byOrg map[string][]Entry
	next  int
}

func newFakeStore() *fakeStore { return &fakeStore{byOrg: make(map[string][]Entry)} }

func (f *fakeStore) AddEntry(ctx context.Context, orgID, prefix, description, createdBy string) (Entry, error) {
	if n := len(f.byOrg[orgID]); n >= MaxEntriesPerOrganization {
		return Entry{}, &planlimit.Error{Resource: Resource, Limit: MaxEntriesPerOrganization, Used: n}
	}
	for _, e := range f.byOrg[orgID] {
		if e.Prefix == prefix {
			return Entry{}, ErrPrefixTaken
		}
	}
	f.next++
	entry := Entry{
		ID:             "entry-" + string(rune('0'+f.next)),
		OrganizationID: orgID,
		Prefix:         prefix,
		Description:    description,
		CreatedBy:      createdBy,
		CreatedAt:      time.Now(),
	}
	f.byOrg[orgID] = append(f.byOrg[orgID], entry)
	return entry, nil
}

func (f *fakeStore) ListEntries(ctx context.Context, orgID string) ([]Entry, error) {
	return f.byOrg[orgID], nil
}

func (f *fakeStore) RemoveEntry(ctx context.Context, orgID, entryID string) (Entry, error) {
	entries := f.byOrg[orgID]
	for i, e := range entries {
		if e.ID == entryID {
			f.byOrg[orgID] = append(entries[:i], entries[i+1:]...)
			return e, nil
		}
	}
	return Entry{}, ErrNotFound
}

// testUser is the user the test server's token is attributed to.
const testUser = "user-1"

// newTestServer wires RegisterAdminRoutes via ExtendRoutes the way the app
// does in production — role resolves through rbactest's fixture, so
// RequireAdminPermission enforces for real rather than fail-closed on "no
// resolver wired." The token's user owns orgID.
func newTestServer(store Store, orgID string) http.Handler {
	return newTestServerWithOrgRoles(store, orgID, orgaccesstest.Owner(orgID, testUser))
}

// newTestServerWithOrgRoles is newTestServer with the token's user, a
// tenant admin, holding the organization roles in memberships.
func newTestServerWithOrgRoles(store Store, orgID string, memberships orgaccess.Reader) http.Handler {
	return newServer(store, orgID, memberships, nil, nil)
}

// newServer is the fully parameterised test server.
func newServer(store Store, orgID string, memberships orgaccess.Reader, profile api.ProfileResolver, logger *audit.Logger) http.Handler {
	rbacStore := rbactest.NewStore()
	deps := api.Deps{
		Gateway: cache.New(storagetest.Shared{Store: memstore.New()}),
		Tokens: &fakeTokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: orgID, UserID: testUser, Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbacStore, nil, api.WithOrgMemberships(memberships)),
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			RegisterAdminRoutes(admin, store, nil, profile, logger)
		},
	}
	return api.NewRouter(deps)
}

func doRequest(t *testing.T, router http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Authorization", "Bearer kurra_test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestRegisterAdminRoutes_CreateListDelete(t *testing.T) {
	store := newFakeStore()
	router := newTestServer(store, "org1")

	rec := doRequest(t, router, http.MethodPost, "/api/v1/organizations/org1/network-allowlist",
		createEntryRequest{Prefix: "10.20.0.0/16", Description: "internal artifactory"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	var created entryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}
	if created.Prefix != "10.20.0.0/16" || created.OrganizationID != "org1" {
		t.Fatalf("unexpected created entry: %+v", created)
	}

	rec = doRequest(t, router, http.MethodGet, "/api/v1/organizations/org1/network-allowlist", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var listBody struct {
		Data []entryResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listBody); err != nil {
		t.Fatalf("unmarshal list response: %v", err)
	}
	if len(listBody.Data) != 1 {
		t.Fatalf("want 1 entry listed, got %d", len(listBody.Data))
	}

	rec = doRequest(t, router, http.MethodDelete, "/api/v1/organizations/org1/network-allowlist/"+created.ID, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, router, http.MethodGet, "/api/v1/organizations/org1/network-allowlist", nil)
	json.Unmarshal(rec.Body.Bytes(), &listBody) //nolint:errcheck
	if len(listBody.Data) != 0 {
		t.Fatalf("want 0 entries after delete, got %d", len(listBody.Data))
	}
}

func TestRegisterAdminRoutes_InvalidPrefixRejected(t *testing.T) {
	store := newFakeStore()
	router := newTestServer(store, "org1")

	rec := doRequest(t, router, http.MethodPost, "/api/v1/organizations/org1/network-allowlist",
		createEntryRequest{Prefix: "0.0.0.0/0"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(store.byOrg["org1"]) != 0 {
		t.Fatalf("an invalid prefix must never be persisted, got %+v", store.byOrg["org1"])
	}
}

func TestRegisterAdminRoutes_DuplicatePrefixConflict(t *testing.T) {
	store := newFakeStore()
	router := newTestServer(store, "org1")

	req := createEntryRequest{Prefix: "10.20.0.0/16"}
	rec := doRequest(t, router, http.MethodPost, "/api/v1/organizations/org1/network-allowlist", req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first create status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, router, http.MethodPost, "/api/v1/organizations/org1/network-allowlist", req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("second create status = %d, want 409 (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestRegisterAdminRoutes_CrossOrgRejected is the regression test for
// api.RequireOrgPermission's organization check: without it, any
// org's own admin token could read/write another organization's
// allowlist just by naming a different :org_id in the path, since
// RequireAdminPermission alone only checks the caller's own permission
// bundle, never that org_id names the caller's own organization.
func TestRegisterAdminRoutes_CrossOrgRejected(t *testing.T) {
	store := newFakeStore()
	store.byOrg["org2"] = []Entry{{ID: "e1", OrganizationID: "org2", Prefix: "10.0.0.0/8"}}
	router := newTestServer(store, "org1") // token belongs to org1

	rec := doRequest(t, router, http.MethodGet, "/api/v1/organizations/org2/network-allowlist", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-org list status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, router, http.MethodPost, "/api/v1/organizations/org2/network-allowlist", createEntryRequest{Prefix: "172.16.0.0/12"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-org create status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(store.byOrg["org2"]) != 1 {
		t.Fatalf("org2's allowlist got a write it never should have: %+v", store.byOrg["org2"])
	}

	rec = doRequest(t, router, http.MethodDelete, "/api/v1/organizations/org2/network-allowlist/e1", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-org delete status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(store.byOrg["org2"]) != 1 {
		t.Fatalf("org2's entry must survive a rejected cross-org delete, got %+v", store.byOrg["org2"])
	}
}

func TestRegisterAdminRoutes_RemoveNonexistentEntry(t *testing.T) {
	store := newFakeStore()
	router := newTestServer(store, "org1")

	rec := doRequest(t, router, http.MethodDelete, "/api/v1/organizations/org1/network-allowlist/does-not-exist", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestRegisterAdminRoutes_RequiresOrgOwner: a caller holding only a
// tenant-scoped `admin` role, with no organization role, must never read
// or change the org-wide SSRF allowlist, whatever the licence; an auditor
// or viewer must never change it.
func TestRegisterAdminRoutes_RequiresOrgOwner(t *testing.T) {
	for name, tc := range map[string]struct {
		memberships orgaccess.Reader
		listStatus  int
	}{
		"tenant admin without an org membership": {orgaccesstest.Owner("org1", "someone-else"), http.StatusForbidden},
		"no memberships wired":                   {nil, http.StatusForbidden},
		"viewer":                                 {orgaccesstest.Role("org1", testUser, tenancy.OrgRoleViewer), http.StatusForbidden},
		"auditor":                                {orgaccesstest.Role("org1", testUser, tenancy.OrgRoleAuditor), http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			store := newFakeStore()
			router := newTestServerWithOrgRoles(store, "org1", tc.memberships)

			rec := doRequest(t, router, http.MethodPost, "/api/v1/organizations/org1/network-allowlist",
				createEntryRequest{Prefix: "10.20.0.0/16"})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("create status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
			}
			if len(store.byOrg["org1"]) != 0 {
				t.Fatalf("a non-owner's write must never be persisted, got %+v", store.byOrg["org1"])
			}

			rec = doRequest(t, router, http.MethodGet, "/api/v1/organizations/org1/network-allowlist", nil)
			if rec.Code != tc.listStatus {
				t.Fatalf("list status = %d, want %d (body: %s)", rec.Code, tc.listStatus, rec.Body.String())
			}
		})
	}
}

// TestRegisterAdminRoutes_OrgOwnerAllowed is the positive case.
func TestRegisterAdminRoutes_OrgOwnerAllowed(t *testing.T) {
	store := newFakeStore()
	router := newTestServer(store, "org1")

	rec := doRequest(t, router, http.MethodPost, "/api/v1/organizations/org1/network-allowlist",
		createEntryRequest{Prefix: "10.20.0.0/16"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
}
