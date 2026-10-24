package osvingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/orgaccess/orgaccesstest"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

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

// TestOrgOSVRoutesRemoved: proactive OSV sync is operator configuration,
// so the old per-organization enable/disable routes no longer exist, even
// for an organization owner, and calling them changes nothing.
func TestOrgOSVRoutesRemoved(t *testing.T) {
	const user = "user-1"
	store := newFakeStore()
	store.syncStates["npm"] = osv.SyncState{Enabled: true}

	router := api.NewRouter(api.Deps{
		Registry: registry.NewManager(),
		Gateway:  cache.New(registry.NewManager(), storagetest.Shared{Store: memstore.New()}),
		Tokens: &fakeTokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: user, Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbactest.NewStore(), nil, api.WithOrgMemberships(orgaccesstest.Owner("org1", user))),
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		OSV:                  store,
	})

	for _, path := range []string{
		"/api/v1/organizations/org1/osv/ecosystems/npm/disable",
		"/api/v1/organizations/org1/osv/ecosystems/PyPI/enable",
	} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Authorization", "Bearer kurra_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d, want 404 (body: %s)", path, rec.Code, rec.Body.String())
		}
	}
	if !store.syncStates["npm"].Enabled || len(store.syncStates) != 1 {
		t.Fatalf("sync state changed: %+v", store.syncStates)
	}
}
