//go:build enterprise

package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/enterprise/sso"
	ssopg "github.com/kurra-dev/kurra/enterprise/sso/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newSSOExtension wires up SSO — see the OSS-tagged twin of this file.
// baseURL (resolveBaseURL's result, computed once in main.go and shared
// with internal/githubauth's wiring — see github_auth.go) must be this
// instance's real externally-reachable base URL: it's baked into the
// OIDC redirect_uri/SAML ACS URL a browser is sent through, so an IdP
// configured against the wrong value simply won't be able to complete a
// login. A defaulted baseURL still lets SSO routes register, just with
// a login that won't work against a real IdP — resolveBaseURL's caller
// is the one that logs that loudly, not this function.
//
// sessions must be non-nil for a login to complete (a login creates a
// session) — same requirement
// newGitHubAuthExtension already enforces for GitHub login, mirrored
// here rather than silently registering routes that would fail every
// request.
func newSSOExtension(cfg config.Config, database *bun.DB, sessions session.Store, tenancyStore tenancy.Store, orgStore org.Store, entitlementChecker entitlement.Checker, auditLogger *audit.Logger, baseURL string, rbacStore rbac.Store, tp trace.TracerProvider) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	if sessions == nil {
		return nil
	}
	store := ssopg.New(database)
	// Client secrets stored in plaintext by earlier versions are sealed now.
	if n, err := store.SealPlaintextSecrets(context.Background()); err != nil {
		slog.Error("sealing sso client secrets failed", "error", err)
	} else if n > 0 {
		slog.Info("sealed sso client secrets", "count", n)
	}
	h := &sso.Handler{
		Store:              store,
		Tenancy:            tenancyStore,
		Org:                orgStore,
		Entitlement:        entitlementChecker,
		Sessions:           sessions,
		SessionMaxLifetime: cfg.SessionMaxLifetime,
		SessionIdleTimeout: cfg.SessionIdleTimeout,
		Audit:              auditLogger,
		RBAC:               rbacStore,
		Tracer:             tp.Tracer("kurra/sso"),
	}
	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		sso.RegisterRoutes(engine, admin, h, baseURL)
	}
}

// newSSOProfileResolver wires up api.Deps.Profile's enterprise SSO
// half — see the OSS-tagged twin of this file, and
// newGitHubProfileResolver's doc for why this doesn't gate on whether
// any sso.Connection is actually configured: the sso_identities table
// (and so a row to look up) can still hold rows from before a
// connection was deleted, or simply exist with none configured yet.
func newSSOProfileResolver(database *bun.DB) api.ProfileResolver {
	return ssoProfileResolver{store: ssopg.New(database)}
}

type ssoProfileResolver struct{ store sso.Store }

func (r ssoProfileResolver) ResolveProfile(ctx context.Context, userID string) (api.Profile, bool, error) {
	identity, err := r.store.GetIdentityByUserID(ctx, userID)
	if errors.Is(err, sso.ErrNotFound) {
		return api.Profile{}, false, nil
	}
	if err != nil {
		return api.Profile{}, false, err
	}
	return api.Profile{Login: identity.ExternalLogin, Name: identity.Name, AvatarURL: identity.AvatarURL}, true, nil
}
