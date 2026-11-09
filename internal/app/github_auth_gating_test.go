package app

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type getTenancy struct{ stubTenancy }

func (g getTenancy) GetTenant(ctx context.Context, id string) (tenancy.Tenant, error) {
	return tenancy.Tenant{ID: id, Slug: seededTenantSlug}, nil
}

type nopSessionStore struct{ session.Store }

func singleTenantStore() getTenancy {
	return getTenancy{stubTenancy{
		tenantCount: 1,
		bySlug:      map[string]tenancy.Tenant{seededTenantSlug: {ID: "t1", Slug: seededTenantSlug}},
	}}
}

func newGitHubHandler(t *testing.T, cfg config.Config, store tenancy.Store) *githubauth.Handler {
	t.Helper()
	return newGitHubHandlerFor(t, cfg, true, store)
}

func newGitHubHandlerFor(t *testing.T, cfg config.Config, singleOrganization bool, store tenancy.Store) *githubauth.Handler {
	t.Helper()
	cfg.GitHubClientID, cfg.GitHubClientSecret = "id", "secret"
	if cfg.GitHubDefaultRole == "" {
		cfg.GitHubDefaultRole = "reader"
	}
	var sessions session.Store = nopSessionStore{}
	return newGitHubAuthExtension(context.Background(), cfg, singleOrganization, "https://kurra.example", nil, sessions, store, nil, nil, noop.NewTracerProvider())
}

// Self-signup creates an organization, so only SaaS honours it.
func TestGitHubSelfSignupOnlyInSaaS(t *testing.T) {
	cfg := config.Config{GitHubAllowSignup: true}
	if h := newGitHubHandlerFor(t, cfg, true, singleTenantStore()); h == nil || h.Config.AllowSignup {
		t.Fatalf("single organization: handler = %+v, want self-signup off", h)
	}
	if h := newGitHubHandlerFor(t, cfg, false, singleTenantStore()); h == nil || !h.Config.AllowSignup {
		t.Fatalf("SaaS: handler = %+v, want self-signup on", h)
	}
}

// Outside SaaS the first sign-in may claim the seeded tenant's organization.
func TestGitHubOwnerClaimOnlyOutsideSaaS(t *testing.T) {
	if h := newGitHubHandlerFor(t, config.Config{}, true, singleTenantStore()); h == nil || h.Config.OwnerClaimTenantID != "t1" {
		t.Fatalf("single organization: handler = %+v, want owner claim into t1", h)
	}
	if h := newGitHubHandlerFor(t, config.Config{}, false, singleTenantStore()); h == nil || h.Config.OwnerClaimTenantID != "" {
		t.Fatalf("SaaS: handler = %+v, want no owner claim", h)
	}
}

// With only a GitHub client id/secret configured (no join rule, default tenant
// or self-signup) on a single seeded tenant, an unknown GitHub account must
// not be joined to that tenant: the login is invite-only.
func TestGitHubClientOnlyIsInviteOnly(t *testing.T) {
	h := newGitHubHandler(t, config.Config{}, singleTenantStore())
	if h == nil {
		t.Fatal("an invite-only deployment must still enable the login")
	}
	if h.Config.DefaultTenantID != "" || h.Config.Join.Configured() {
		t.Fatalf("DefaultTenantID=%q join=%+v, want neither", h.Config.DefaultTenantID, h.Config.Join)
	}
}

func TestGitHubJoinRuleResolvesTheSeededTenant(t *testing.T) {
	for name, cfg := range map[string]config.Config{
		"users":                    {GitHubJoinUsers: []string{"octocat"}},
		"users with self-signup":   {GitHubJoinUsers: []string{"octocat"}, GitHubAllowSignup: true},
		"email domains":            {GitHubJoinEmailDomains: []string{"acme.com"}},
		"orgs":                     {GitHubJoinOrgs: []string{"id:7"}},
		"any":                      {GitHubJoinAny: true},
		"explicit tenant and rule": {GitHubDefaultTenantID: "t1", GitHubJoinUsers: []string{"octocat"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newGitHubHandler(t, cfg, singleTenantStore())
			if h == nil || h.Config.DefaultTenantID != "t1" || !h.Config.Join.Configured() {
				t.Fatalf("handler = %+v, want tenant t1 with a configured join rule", h)
			}
		})
	}
}

func TestGitHubExplicitTenantWithoutRuleAdmitsNobody(t *testing.T) {
	h := newGitHubHandler(t, config.Config{GitHubDefaultTenantID: "t1"}, singleTenantStore())
	if h == nil || h.Config.DefaultTenantID != "t1" || h.Config.Join.Configured() {
		t.Fatalf("handler = %+v, want tenant t1 and no join rule", h)
	}
}

func TestGitHubJoinRuleWithSeveralTenantsResolvesNone(t *testing.T) {
	store := singleTenantStore()
	store.tenantCount = 2
	h := newGitHubHandler(t, config.Config{GitHubJoinUsers: []string{"octocat"}}, store)
	if h == nil || h.Config.DefaultTenantID != "" {
		t.Fatalf("handler = %+v, want no resolved tenant", h)
	}
}

func TestGitHubInvalidJoinEntryDisablesTheLogin(t *testing.T) {
	if h := newGitHubHandler(t, config.Config{GitHubJoinEmailDomains: []string{"gmail.com"}}, singleTenantStore()); h != nil {
		t.Fatal("a public mail domain must not enable the login")
	}
}
