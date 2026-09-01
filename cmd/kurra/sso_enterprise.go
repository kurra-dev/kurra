//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/sso"
	ssopg "github.com/kurra-dev/kurra/enterprise/sso/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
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
// sessions must be non-nil for a login to complete (see
// the session auth design D7) — same requirement
// newGitHubAuthExtension already enforces for GitHub login, mirrored
// here rather than silently registering routes that would fail every
// request.
func newSSOExtension(cfg config.Config, database *bun.DB, sessions session.Store, tenancyStore tenancy.Store, orgStore org.Store, entitlementChecker entitlement.Checker, auditLogger *audit.Logger, baseURL string) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	if sessions == nil {
		return nil
	}
	h := &sso.Handler{
		Store:              ssopg.New(database),
		Tenancy:            tenancyStore,
		Org:                orgStore,
		Entitlement:        entitlementChecker,
		Sessions:           sessions,
		SessionMaxLifetime: cfg.SessionMaxLifetime,
		SessionIdleTimeout: cfg.SessionIdleTimeout,
		Audit:              auditLogger,
	}
	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		sso.RegisterRoutes(engine, admin, h, baseURL)
	}
}
