package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/uptrace/bun"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/githubauth"
	githubauthpg "github.com/kurra-dev/kurra/internal/githubauth/postgres"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newGitHubAuthExtension wires up "Sign in with GitHub" — see
// internal/githubauth's package doc. Unlike every other
// new<Feature>Extension in this file, this one has no
// _oss.go/_enterprise.go split: it's core behavior compiled into every
// build (OSS and enterprise alike), not an enterprise-only capability —
// it's nil only when it isn't configured (KURRA_GITHUB_CLIENT_ID/
// KURRA_GITHUB_CLIENT_SECRET unset, the default for a fresh deployment;
// KURRA_GITHUB_DEFAULT_TENANT_ID is optional — see resolveDefaultTenant),
// misconfigured (KURRA_GITHUB_DEFAULT_ROLE not a recognized role,
// KURRA_GITHUB_DEFAULT_TENANT_ID not an existing tenant — see the
// GetTenant check below), or sessions is nil — a login can no longer
// complete without somewhere to create one, see
// the session auth design D7.
func newGitHubAuthExtension(ctx context.Context, cfg config.Config, baseURL string, database *bun.DB, sessions session.Store, tenancyStore tenancy.Store, orgStore org.Store, auditLogger *audit.Logger, tp trace.TracerProvider) *githubauth.Handler {
	defaultTenantID := cfg.GitHubDefaultTenantID
	// resolveDefaultTenant's "exactly one tenant exists" heuristic is an
	// OSS single-tenant-deployment convenience — skip it when
	// GitHubAllowSignup is explicitly set, or a fresh SaaS deployment's
	// very first self-signup would otherwise get silently hijacked into
	// bootstrap()'s own seeded "Default" tenant (the one tenant that
	// exists at that point) instead of creating its own organization.
	if defaultTenantID == "" && !cfg.GitHubAllowSignup {
		defaultTenantID = resolveDefaultTenant(ctx, tenancyStore)
	}
	ghConfig := githubauth.Config{
		ClientID:           cfg.GitHubClientID,
		ClientSecret:       cfg.GitHubClientSecret,
		DefaultTenantID:    defaultTenantID,
		DefaultRole:        tenancy.Role(cfg.GitHubDefaultRole),
		AllowSignup:        cfg.GitHubAllowSignup,
		BaseURL:            baseURL,
		SessionMaxLifetime: cfg.SessionMaxLifetime,
		SessionIdleTimeout: cfg.SessionIdleTimeout,
	}
	if !ghConfig.Enabled() {
		return nil
	}
	if sessions == nil {
		slog.Error("GitHub login is configured but no session store is available — staying disabled until session auth is wired up")
		return nil
	}
	switch ghConfig.DefaultRole {
	case tenancy.RoleAdmin, tenancy.RoleSecurityManager, tenancy.RolePublisher, tenancy.RoleReader:
	default:
		slog.Error("KURRA_GITHUB_DEFAULT_ROLE is not a recognized role — GitHub login stays disabled until it's admin, security_manager, publisher, or reader",
			"value", cfg.GitHubDefaultRole)
		return nil
	}
	// Fail fast on a stale/wrong tenant id rather than leaving the
	// extension enabled to hit provision()'s users_tenant_id_fkey
	// violation on someone's first real login attempt — that surfaced a
	// raw SQL error to the browser before githubauth.writeInternalErrorPage
	// existed to hide it, and even hidden, a login that can never succeed
	// belongs caught here, at startup, with a log line naming the actual
	// misconfiguration, not through end-user login attempts. Not a race
	// against bootstrap() (main.go) creating its own default tenant: this
	// runs after bootstrap(), which is called first in main() precisely so
	// resolveDefaultTenant above can see the seeded tenant already exists.
	// resolveDefaultTenant's own result always passes this (it already did
	// its own lookup); this only ever catches an explicitly-configured
	// KURRA_GITHUB_DEFAULT_TENANT_ID that's wrong (or a dev DB reset
	// without it). Skipped entirely when DefaultTenantID is empty — a
	// pure self-signup deployment (AllowSignup, no fixed tenant) has
	// nothing to validate here.
	if ghConfig.DefaultTenantID != "" {
		if _, err := tenancyStore.GetTenant(ctx, ghConfig.DefaultTenantID); err != nil {
			slog.Error("KURRA_GITHUB_DEFAULT_TENANT_ID does not reference an existing tenant — GitHub login stays disabled until it does",
				"tenant_id", ghConfig.DefaultTenantID, "error", err)
			return nil
		}
	}
	slog.Info("GitHub login enabled", "default_tenant_id", ghConfig.DefaultTenantID, "default_role", ghConfig.DefaultRole, "allow_signup", ghConfig.AllowSignup)
	return &githubauth.Handler{
		Store:    githubauthpg.New(database),
		Tenancy:  tenancyStore,
		Org:      orgStore,
		Config:   ghConfig,
		Sessions: sessions,
		Audit:    auditLogger,
		Tracer:   tp.Tracer("kurra/githubauth"),
	}
}

// resolveDefaultTenant fills in KURRA_GITHUB_DEFAULT_TENANT_ID when an
// operator leaves it unset. More than one tenant is an enterprise-only
// capability (Organization.MaxTenants, internal/entitlement — see
// the architecture doc): the open-source edition only ever has the one
// tenant bootstrap (main.go) seeds on first run, so there's nothing for
// an operator to configure in that case — this looks that tenant up by
// its known slug and uses it. Once a second tenant exists (only possible
// under an enterprise license), which tenant new GitHub logins should
// land in stops being unambiguous, so this backs off and returns "",
// leaving KURRA_GITHUB_DEFAULT_TENANT_ID required, same as before this
// existed.
func resolveDefaultTenant(ctx context.Context, tenancyStore tenancy.Store) string {
	if count, err := tenancyStore.CountTenants(ctx); err != nil || count != 1 {
		return ""
	}
	tenant, err := tenancyStore.GetTenantBySlug(ctx, seededTenantSlug)
	if err != nil {
		return ""
	}
	slog.Info("KURRA_GITHUB_DEFAULT_TENANT_ID not set — defaulting GitHub login to the seeded tenant of this single-tenant deployment",
		"tenant_id", tenant.ID)
	return tenant.ID
}

// newGitHubProfileResolver wires up api.Deps.Profile's GitHub half —
// unlike newGitHubAuthExtension above, this is never nil: the
// github_identities table (and so a row to look up) can exist
// regardless of whether GitHub login is currently configured/enabled,
// so this doesn't gate on ghConfig.Enabled() the way the login flow
// itself does.
func newGitHubProfileResolver(database *bun.DB) api.ProfileResolver {
	return githubProfileResolver{store: githubauthpg.New(database)}
}

type githubProfileResolver struct{ store githubauth.Store }

func (r githubProfileResolver) ResolveProfile(ctx context.Context, userID string) (api.Profile, bool, error) {
	identity, err := r.store.GetIdentityByUserID(ctx, userID)
	if errors.Is(err, githubauth.ErrNotFound) {
		return api.Profile{}, false, nil
	}
	if err != nil {
		return api.Profile{}, false, err
	}
	return api.Profile{Login: identity.ExternalLogin, Name: identity.Name, AvatarURL: identity.AvatarURL}, true, nil
}

// resolveBaseURL is this instance's own externally-reachable base URL,
// shared by every login flow that has to register a fixed redirect_uri/
// callback ahead of time with a third party (see config.Config.BaseURL's
// doc). Left unset, callers fall back to a localhost default — fine for
// local dev, but a real deployment offering GitHub login or enterprise
// SSO must set KURRA_BASE_URL, so usedDefault is reported back for the
// caller to log loudly rather than fail silently.
func resolveBaseURL(configured string) (baseURL string, usedDefault bool) {
	if configured != "" {
		return configured, false
	}
	return "http://localhost:8080", true
}
