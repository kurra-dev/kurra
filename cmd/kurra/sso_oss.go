//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newSSOExtension is nil in the OSS build — arbitrary-IdP SSO is an
// enterprise-only capability (see the enterprise-tagged twin of this
// file); the OSS build's own human login is internal/githubauth's
// "Sign in with GitHub", wired unconditionally in main.go regardless of
// this file's build tag — see github_auth.go.
func newSSOExtension(database *bun.DB, tokens auth.TokenStore, tenancyStore tenancy.Store, entitlementChecker entitlement.Checker, baseURL string) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return nil
}
