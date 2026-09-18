//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newSSOExtension is nil in the OSS build — arbitrary-IdP SSO is an
// enterprise-only capability (see the enterprise-tagged twin of this
// file); the OSS build's own human login is internal/githubauth's
// "Sign in with GitHub", wired unconditionally in main.go regardless of
// this file's build tag — see github_auth.go.
func newSSOExtension(cfg config.Config, database *bun.DB, sessions session.Store, tenancyStore tenancy.Store, orgStore org.Store, entitlementChecker entitlement.Checker, auditLogger *audit.Logger, baseURL string, rbacStore rbac.Store, tp trace.TracerProvider) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return nil
}

// newSSOProfileResolver is nil in the OSS build — see the
// enterprise-tagged twin of this file, and newGitHubProfileResolver's
// doc for why the GitHub half of api.Deps.Profile has no such split.
func newSSOProfileResolver(database *bun.DB) api.ProfileResolver {
	return nil
}
