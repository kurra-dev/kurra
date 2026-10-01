package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// stubOrgStore is a minimal org.Store, only implementing what bootstrap
// calls — any other method panics, so a future bootstrap change that
// starts calling something else gets caught here too (same convention
// as github_auth_test.go's stubTenancy).
type stubOrgStore struct {
	org.Store
	created org.Organization
	err     error
}

func (s stubOrgStore) CreateOrganization(ctx context.Context, name string) (org.Organization, error) {
	if s.err != nil {
		return org.Organization{}, s.err
	}
	return s.created, nil
}

type stubBootstrapTenancy struct {
	tenancy.Store
	tenantCount int
	countErr    error
	created     tenancy.Tenant
	createErr   error
}

func (s stubBootstrapTenancy) CountTenants(ctx context.Context) (int, error) {
	return s.tenantCount, s.countErr
}

func (s stubBootstrapTenancy) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	if s.createErr != nil {
		return tenancy.Tenant{}, s.createErr
	}
	return s.created, nil
}

// stubTokenStore only implements auth.TokenStore — used to prove
// bootstrap falls back to a never-expiring token when the store it's
// handed doesn't support auth.TokenExpirer (see bootstrap's own doc on
// why that fallback must never turn into a hard failure).
type stubTokenStore struct {
	auth.TokenStore
	calls int
}

func (s *stubTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	s.calls++
	return auth.Token{TenantID: tenantID, Name: name, Role: role, CreatedBy: createdBy, Plaintext: "plain-no-expiry"}, nil
}

// stubExpiringTokenStore additionally implements auth.TokenExpirer —
// the real-world case (authpg.Store, and cmd/kurra's actual
// instrumentedTokenStore, always do).
type stubExpiringTokenStore struct {
	stubTokenStore
	gotExpiresAt time.Time
}

func (s *stubExpiringTokenStore) CreateTokenWithExpiry(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt time.Time) (auth.Token, error) {
	s.gotExpiresAt = expiresAt
	return auth.Token{TenantID: tenantID, Name: name, Role: role, CreatedBy: createdBy, Plaintext: "plain-with-expiry", ExpiresAt: &expiresAt}, nil
}

func TestBootstrap_SkipsWhenTenantsExist(t *testing.T) {
	tenancyStore := stubBootstrapTenancy{tenantCount: 1}
	tokenStore := &stubExpiringTokenStore{}
	tokenFile := filepath.Join(t.TempDir(), "token")

	if err := bootstrap(context.Background(), stubOrgStore{}, tenancyStore, tokenStore, tokenFile, time.Hour); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if tokenStore.calls != 0 {
		t.Fatalf("CreateToken called %d times, want 0 — a non-empty database must never re-bootstrap", tokenStore.calls)
	}
	if _, err := os.Stat(tokenFile); !os.IsNotExist(err) {
		t.Fatalf("token file was written for a database that already had tenants")
	}
}

func TestBootstrap_FreshDatabase_WritesExpiringToken(t *testing.T) {
	orgStore := stubOrgStore{created: org.Organization{ID: "org1"}}
	tenancyStore := stubBootstrapTenancy{tenantCount: 0, created: tenancy.Tenant{ID: "tenant1", Slug: seededTenantSlug}}
	tokenStore := &stubExpiringTokenStore{}
	tokenFile := filepath.Join(t.TempDir(), "token")
	ttl := 24 * time.Hour

	before := time.Now()
	if err := bootstrap(context.Background(), orgStore, tenancyStore, tokenStore, tokenFile, ttl); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	info, err := os.Stat(tokenFile)
	if err != nil {
		t.Fatalf("stat token file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("token file mode = %o, want 0600", perm)
	}
	contents, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatalf("read token file: %v", err)
	}
	if string(contents) != "plain-with-expiry" {
		t.Fatalf("token file contents = %q, want the minted token's plaintext", contents)
	}

	wantExpiresAt := before.Add(ttl)
	if tokenStore.gotExpiresAt.Before(wantExpiresAt) || tokenStore.gotExpiresAt.After(wantExpiresAt.Add(time.Minute)) {
		t.Fatalf("CreateTokenWithExpiry's expiresAt = %v, want ~%v", tokenStore.gotExpiresAt, wantExpiresAt)
	}
}

func TestBootstrap_FreshDatabase_FallsBackWithoutTokenExpirer(t *testing.T) {
	orgStore := stubOrgStore{created: org.Organization{ID: "org1"}}
	tenancyStore := stubBootstrapTenancy{tenantCount: 0, created: tenancy.Tenant{ID: "tenant1", Slug: seededTenantSlug}}
	tokenStore := &stubTokenStore{}
	tokenFile := filepath.Join(t.TempDir(), "token")

	if err := bootstrap(context.Background(), orgStore, tenancyStore, tokenStore, tokenFile, time.Hour); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if tokenStore.calls != 1 {
		t.Fatalf("CreateToken called %d times, want 1 — must fall back rather than fail when TokenExpirer isn't implemented", tokenStore.calls)
	}
	contents, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatalf("read token file: %v", err)
	}
	if string(contents) != "plain-no-expiry" {
		t.Fatalf("token file contents = %q, want the fallback token's plaintext", contents)
	}
}

func TestBootstrap_TokenFileWriteFailure(t *testing.T) {
	orgStore := stubOrgStore{created: org.Organization{ID: "org1"}}
	tenancyStore := stubBootstrapTenancy{tenantCount: 0, created: tenancy.Tenant{ID: "tenant1", Slug: seededTenantSlug}}
	tokenStore := &stubExpiringTokenStore{}
	// A path under a nonexistent directory can never be written.
	tokenFile := filepath.Join(t.TempDir(), "no-such-dir", "token")

	if err := bootstrap(context.Background(), orgStore, tenancyStore, tokenStore, tokenFile, time.Hour); err == nil {
		t.Fatalf("bootstrap: got nil error, want one — the token file write should have failed")
	}
}
