//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/netallowlist"
	netallowlistpg "github.com/kurra-dev/kurra/enterprise/netallowlist/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/netguard"
)

// newNetAllowlistExtension wires up the organization-scoped
// private-network SSRF allowlist — see the OSS-tagged twin of this file,
// netallowlist.Resolver's doc, and
// the private network allowlist design. Like newUpstreamAccessChecker,
// always wired in here — the license gate lives inside
// netallowlist.Resolver.IsAllowed itself (and, for kurra's own SaaS
// build, inside enterprise/saas.Checker.HasFeature's own unconditional
// override — see that method's doc).
//
// Unlike every other extension in this file, this one has no Deps field
// of its own: internal/netguard's dial-time/redirect-time checks
// (internal/registry/transport.go) are the actual enforcement point, and
// they consult a package-level resolver registered once here via
// netguard.SetPrivateNetworkAllowlistResolver — not a Deps.* seam
// internal/api branches on. Returning just the extendRoutes closure
// (registering the admin CRUD) is enough.
func newNetAllowlistExtension(database *bun.DB, entitlementChecker entitlement.Checker, auditLogger *audit.Logger) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	store := netallowlistpg.New(database)
	resolver := &netallowlist.Resolver{Store: store, Entitlement: entitlementChecker}
	netguard.SetPrivateNetworkAllowlistResolver(resolver)
	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		netallowlist.RegisterAdminRoutes(admin, store, resolver, entitlementChecker, auditLogger)
	}
}
