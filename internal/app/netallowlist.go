package app

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/netallowlist"
	netallowlistpg "github.com/kurra-dev/kurra/internal/netallowlist/postgres"
	"github.com/kurra-dev/kurra/internal/netguard"
)

// newNetAllowlistExtension registers the organization-scoped private-network
// allowlist with the SSRF guard and returns the admin routes that edit it.
// The guard's dial-time and redirect-time checks consult the resolver, so it
// takes effect for every outbound fetch, not only the config-time checks.
func newNetAllowlistExtension(database *bun.DB, auditLogger *audit.Logger) RouteFunc {
	store := netallowlistpg.New(database)
	resolver := &netallowlist.Resolver{Store: store}
	netguard.SetPrivateNetworkAllowlistResolver(resolver)
	return func(_ *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		netallowlist.RegisterAdminRoutes(admin, store, resolver, deps.Profile, auditLogger)
	}
}
