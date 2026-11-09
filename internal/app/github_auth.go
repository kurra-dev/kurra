package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/uptrace/bun"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/githubauth"
	githubauthpg "github.com/kurra-dev/kurra/internal/githubauth/postgres"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newGitHubAuthExtension wires up "Sign in with GitHub" — see
// internal/githubauth's package doc. Unlike every other
// new<Feature>Extension in this file, this one is core behavior in every
// edition, not an enterprise-only capability —
// it's nil only when it isn't configured (KURRA_GITHUB_CLIENT_ID/
// KURRA_GITHUB_CLIENT_SECRET unset, the default for a fresh deployment),
// misconfigured (KURRA_GITHUB_DEFAULT_ROLE not a recognized role,
// KURRA_GITHUB_DEFAULT_TENANT_ID not an existing tenant — see the
// GetTenant check below, or an invalid KURRA_GITHUB_JOIN_* entry), or
// sessions is nil — a login can no longer complete without somewhere to
// create one. With no join rule the login is invite-only. With
// singleOrganization (every edition but SaaS) self-signup is off whatever
// KURRA_GITHUB_ALLOW_SIGNUP says, since it would create an organization,
// and the first new account to sign in claims the organization while it
// has no owner.
func newGitHubAuthExtension(ctx context.Context, cfg config.Config, singleOrganization bool, baseURL string, database *bun.DB, sessions session.Store, tenancyStore tenancy.Store, orgStore org.Store, auditLogger *audit.Logger, tp trace.TracerProvider) *githubauth.Handler {
	policy, err := githubauth.ParseJoinPolicy(cfg.GitHubJoinAny, cfg.GitHubJoinOrgs, cfg.GitHubJoinEmailDomains, cfg.GitHubJoinUsers)
	if err != nil {
		slog.Error("invalid KURRA_GITHUB_JOIN_* setting — GitHub login stays disabled", "error", err)
		return nil
	}
	defaultTenantID := cfg.GitHubDefaultTenantID
	// The single-tenant convenience only picks WHICH tenant admitted accounts
	// join; it never admits anyone, so it runs only when a join rule exists.
	if defaultTenantID == "" && policy.Configured() {
		defaultTenantID = resolveDefaultTenant(ctx, tenancyStore)
	}
	ghConfig := githubauth.Config{
		ClientID:           cfg.GitHubClientID,
		ClientSecret:       cfg.GitHubClientSecret,
		DefaultTenantID:    defaultTenantID,
		DefaultRole:        tenancy.Role(cfg.GitHubDefaultRole),
		Join:               policy,
		AllowSignup:        cfg.GitHubAllowSignup && !singleOrganization,
		BaseURL:            baseURL,
		SessionMaxLifetime: cfg.SessionMaxLifetime,
		SessionIdleTimeout: cfg.SessionIdleTimeout,
	}
	if !ghConfig.Enabled() {
		return nil
	}
	if singleOrganization {
		ghConfig.OwnerClaimTenantID = ownerClaimTenant(ctx, tenancyStore, defaultTenantID)
	}
	if cfg.GitHubAllowSignup && singleOrganization {
		slog.Warn("KURRA_GITHUB_ALLOW_SIGNUP is ignored: self-signup creates an organization, and this deployment runs exactly one. GitHub accounts need an invite or a KURRA_GITHUB_JOIN_* rule")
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
	// against bootstrap() creating its own default tenant: this
	// runs after bootstrap(), which is called first in Run precisely so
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
	warnGitHubJoinPosture(ghConfig)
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

// warnGitHubJoinPosture logs, at startup, who can join through GitHub login
// and the join settings that deserve a second look.
func warnGitHubJoinPosture(cfg githubauth.Config) {
	p := cfg.Join
	switch {
	case p.Any:
		slog.Warn("GitHub login admits EVERY GitHub account with a verified email as a member of the default tenant (KURRA_GITHUB_JOIN_ANY)",
			"default_tenant_id", cfg.DefaultTenantID, "default_role", cfg.DefaultRole)
	case !p.Configured():
		slog.Warn("GitHub login is invite-only: set KURRA_GITHUB_JOIN_ORGS, KURRA_GITHUB_JOIN_EMAIL_DOMAINS or KURRA_GITHUB_JOIN_USERS to admit accounts without an invite, or KURRA_GITHUB_JOIN_ANY=true to admit every GitHub account")
		if cfg.DefaultTenantID != "" {
			slog.Warn("KURRA_GITHUB_DEFAULT_TENANT_ID is set but no KURRA_GITHUB_JOIN_* rule admits accounts into it; only invited and returning accounts can sign in")
		}
	case cfg.DefaultTenantID == "":
		slog.Warn("KURRA_GITHUB_JOIN_* rules are set but no default tenant could be resolved, so they admit nobody; set KURRA_GITHUB_DEFAULT_TENANT_ID")
	}
	if cfg.AllowSignup && cfg.DefaultTenantID != "" && !p.Any {
		slog.Warn("KURRA_GITHUB_ALLOW_SIGNUP is set: GitHub accounts that no join rule admits are offered self-signup in their own organization, not the default tenant")
	}
	orgs, users := p.LoginEntries()
	for _, login := range orgs {
		slog.Warn("KURRA_GITHUB_JOIN_ORGS names an organization by login; GitHub lets anyone claim a released name, so prefer id:<number>", "org", login)
	}
	for _, login := range users {
		slog.Warn("KURRA_GITHUB_JOIN_USERS names a user by login; GitHub lets anyone claim a released name, so prefer id:<number>", "login", login)
	}
}

// deploymentTenantLimit is the live-tenant ceiling a new organization must
// fit: none when a license sets a tenant limit for the deployment, else the
// edition's ceiling.
func deploymentTenantLimit(checker entitlement.Checker, ceilings entitlement.Ceilings) func(context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		// The organization does not exist yet, so only a license for every
		// organization ("*") answers for it.
		limits, err := checker.LimitsFor(ctx, "")
		if err != nil {
			return 0, err
		}
		if limits.MaxTenants > 0 {
			return 0, nil
		}
		return ceilings.MaxTenants, nil
	}
}

// resolveDefaultTenant picks the tenant that GitHub accounts admitted by a
// join rule join when KURRA_GITHUB_DEFAULT_TENANT_ID is unset. A deployment
// starts with the one tenant bootstrap seeds on first run, so this looks that
// tenant up by its known slug. Once a second tenant exists, which tenant
// admitted accounts should land in stops being unambiguous, so this backs off
// and returns "", leaving KURRA_GITHUB_DEFAULT_TENANT_ID required.
func resolveDefaultTenant(ctx context.Context, tenancyStore tenancy.Store) string {
	if count, err := tenancyStore.CountTenants(ctx); err != nil || count != 1 {
		return ""
	}
	tenant, err := tenancyStore.GetTenantBySlug(ctx, seededTenantSlug)
	if err != nil {
		return ""
	}
	slog.Info("KURRA_GITHUB_DEFAULT_TENANT_ID not set — admitted GitHub accounts join the seeded tenant of this single-tenant deployment",
		"tenant_id", tenant.ID)
	return tenant.ID
}

// ownerClaimTenant is the tenant the first GitHub sign-in administers while
// the organization has no owner: the join tenant if one is set, else the
// tenant bootstrap seeded.
func ownerClaimTenant(ctx context.Context, tenancyStore tenancy.Store, defaultTenantID string) string {
	if defaultTenantID != "" {
		return defaultTenantID
	}
	tenant, err := tenancyStore.GetTenantBySlug(ctx, seededTenantSlug)
	if err != nil {
		slog.Warn("no seeded tenant — the first GitHub sign-in cannot claim the organization's owner", "error", err)
		return ""
	}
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
