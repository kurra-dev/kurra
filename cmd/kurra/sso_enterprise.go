//go:build enterprise

package main

import (
	"log/slog"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/sso"
	ssopg "github.com/kurra-dev/kurra/enterprise/sso/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newSSOExtension wires up SSO — see the OSS-tagged twin of this file.
// KURRA_BASE_URL, read directly from the environment (same posture as
// KURRA_VALKEY_*/KURRA_LICENSE_FILE — an enterprise-only setting has no
// reason to exist in the shared OSS Config struct), must be this
// instance's real externally-reachable base URL: it's baked into the
// OIDC redirect_uri/SAML ACS URL a browser is sent through, so an IdP
// configured against the wrong value simply won't be able to complete a
// login. Left unset, SSO routes still register but a login will not
// work — logged loudly here so that's never a silent surprise.
func newSSOExtension(database *bun.DB, tokens auth.TokenStore, tenancyStore tenancy.Store, entitlementChecker entitlement.Checker) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	baseURL := os.Getenv("KURRA_BASE_URL")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
		slog.Warn("KURRA_BASE_URL not set — SSO redirect/callback URLs will use a default; a real deployment must set this to its own externally-reachable base URL",
			"default", baseURL)
	}
	h := &sso.Handler{
		Store:       ssopg.New(database),
		Tokens:      tokens,
		Tenancy:     tenancyStore,
		Entitlement: entitlementChecker,
	}
	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		sso.RegisterRoutes(engine, admin, h, baseURL)
	}
}
