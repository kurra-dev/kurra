package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// stubOrgStore supplies the organization bootstrap puts its tenant in.
type stubOrgStore struct {
	created org.Organization
	err     error
}

func (s stubOrgStore) newOrg(ctx context.Context) (org.Organization, error) {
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

	if err := bootstrap(context.Background(), stubOrgStore{}.newOrg, tenancyStore, tokenStore, tokenFile, time.Hour); err != nil {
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
	if err := bootstrap(context.Background(), orgStore.newOrg, tenancyStore, tokenStore, tokenFile, ttl); err != nil {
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

	if err := bootstrap(context.Background(), orgStore.newOrg, tenancyStore, tokenStore, tokenFile, time.Hour); err != nil {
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

// bootstrapCalls counts the rows bootstrap tried to create.
type bootstrapCalls struct{ orgs, tenants, tokens int }

type countingOrgStore struct {
	stubOrgStore
	c *bootstrapCalls
}

func (s countingOrgStore) newOrg(ctx context.Context) (org.Organization, error) {
	s.c.orgs++
	return s.stubOrgStore.newOrg(ctx)
}

type countingTenancy struct {
	stubBootstrapTenancy
	c *bootstrapCalls
}

func (s countingTenancy) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	s.c.tenants++
	return s.stubBootstrapTenancy.CreateTenant(ctx, organizationID, name, slug)
}

type countingTokenStore struct {
	stubExpiringTokenStore
	c   *bootstrapCalls
	err error
}

func (s *countingTokenStore) CreateTokenWithExpiry(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt time.Time) (auth.Token, error) {
	s.c.tokens++
	if s.err != nil {
		return auth.Token{}, s.err
	}
	return s.stubExpiringTokenStore.CreateTokenWithExpiry(ctx, tenantID, name, role, createdBy, expiresAt)
}

func newCountingStores() (*bootstrapCalls, func(context.Context) (org.Organization, error), tenancy.Store, *countingTokenStore) {
	c := &bootstrapCalls{}
	return c,
		countingOrgStore{stubOrgStore{created: org.Organization{ID: "org1"}}, c}.newOrg,
		countingTenancy{stubBootstrapTenancy{created: tenancy.Tenant{ID: "tenant1", Slug: seededTenantSlug}}, c},
		&countingTokenStore{c: c}
}

// An unwritable token path fails before anything is created, so the next
// start can bootstrap cleanly.
func TestBootstrap_TokenFileWriteFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	readOnly := t.TempDir()
	if err := os.Chmod(readOnly, 0o500); err != nil { //nolint:gosec // read-only directory fixture
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o700) }) //nolint:gosec // let TempDir cleanup remove it

	paths := map[string]string{"parent is a file": filepath.Join(blocker, "token")}
	if os.Geteuid() != 0 {
		paths["read-only directory"] = filepath.Join(readOnly, "token")
	}
	for name, tokenFile := range paths {
		t.Run(name, func(t *testing.T) {
			c, orgStore, tenancyStore, tokenStore := newCountingStores()
			err := bootstrap(context.Background(), orgStore, tenancyStore, tokenStore, tokenFile, time.Hour)
			if err == nil || !strings.Contains(err.Error(), "KURRA_BOOTSTRAP_TOKEN_FILE") {
				t.Fatalf("err = %v, want one naming KURRA_BOOTSTRAP_TOKEN_FILE", err)
			}
			if *c != (bootstrapCalls{}) {
				t.Fatalf("created rows before failing: %+v", *c)
			}
		})
	}
}

func TestBootstrap_CreatesMissingTokenDirectory(t *testing.T) {
	_, orgStore, tenancyStore, tokenStore := newCountingStores()
	dir := filepath.Join(t.TempDir(), "a", "b")
	tokenFile := filepath.Join(dir, "token")
	if err := bootstrap(context.Background(), orgStore, tenancyStore, tokenStore, tokenFile, time.Hour); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	info, err := os.Stat(tokenFile)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("token file: %v, %v; want mode 0600", info, err)
	}
	if d, err := os.Stat(dir); err != nil || d.Mode().Perm() != 0o700 {
		t.Fatalf("token directory: %v, %v; want mode 0700", d, err)
	}
}

// A file left at a wider mode is narrowed before the token is written to it.
func TestBootstrap_ExistingTokenFileEndsUp0600(t *testing.T) {
	_, orgStore, tenancyStore, tokenStore := newCountingStores()
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("stale"), 0o644); err != nil { //nolint:gosec // exercising a too-wide existing file
		t.Fatal(err)
	}
	if err := bootstrap(context.Background(), orgStore, tenancyStore, tokenStore, tokenFile, time.Hour); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	info, _ := os.Stat(tokenFile)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode = %o, want 0600", info.Mode().Perm())
	}
	if got, _ := os.ReadFile(tokenFile); string(got) != "plain-with-expiry" { //nolint:gosec // test path
		t.Fatalf("token file contents = %q, want the minted token", got)
	}
}

type stubSole struct {
	sole  org.Organization
	found []org.Organization
	err   error
}

func (s stubSole) SoleOrganization(ctx context.Context, name string) (org.Organization, []org.Organization, error) {
	return s.sole, s.found, s.err
}

// More than one organization refuses to start with an error naming each.
func TestSoleOrganization_RefusesNamingTheOrganizations(t *testing.T) {
	_, err := soleOrganization(context.Background(), stubSole{
		found: []org.Organization{{ID: "o1", Name: "Default"}, {ID: "o2", Name: "Acme"}},
		err:   org.ErrMultipleOrganizations,
	})
	if err == nil || !strings.Contains(err.Error(), `"Default" (o1), "Acme" (o2)`) || !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("err = %v, want one naming both organizations", err)
	}

	got, err := soleOrganization(context.Background(), stubSole{sole: org.Organization{ID: "o1"}})
	if err != nil || got.ID != "o1" {
		t.Fatalf("got %+v, %v; want o1", got, err)
	}
}

func TestBootstrap_PartialFailuresPointToRecovery(t *testing.T) {
	t.Run("tenant", func(t *testing.T) {
		c, orgStore, _, tokenStore := newCountingStores()
		tenancyStore := countingTenancy{stubBootstrapTenancy{createErr: errors.New("db down")}, c}
		err := bootstrap(context.Background(), orgStore, tenancyStore, tokenStore, filepath.Join(t.TempDir(), "token"), time.Hour)
		if err == nil || !strings.Contains(err.Error(), "bootstrapreset") {
			t.Fatalf("err = %v, want a recovery hint", err)
		}
	})
	t.Run("token", func(t *testing.T) {
		_, orgStore, tenancyStore, tokenStore := newCountingStores()
		tokenStore.err = errors.New("db down")
		err := bootstrap(context.Background(), orgStore, tenancyStore, tokenStore, filepath.Join(t.TempDir(), "token"), time.Hour)
		if err == nil || !strings.Contains(err.Error(), "bootstrapreset") {
			t.Fatalf("err = %v, want a recovery hint", err)
		}
	})
}
