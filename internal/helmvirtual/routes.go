package helmvirtual

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// RegisterAdminRoutes adds the virtual-Helm-registry admin CRUD endpoints
// to admin (kurra's existing "/api/v1" group, already carrying
// api.WithAdminAuth + api.AdminTenantRateLimit) — called from cmd/kurra's
// api.Deps.ExtendRoutes hook. The :tenant_id param name matters: gin's
// route tree requires every route sharing this path prefix to use the same
// wildcard name, and router.go's own /tenants/:tenant_id group (registered
// first) is the one every other admin route already matches.
//
// Each route is gated by api.RequireAdminPermission with its own
// permission.
func RegisterAdminRoutes(admin *gin.RouterGroup, deps Deps) {
	tenants := admin.Group("/tenants/:tenant_id")
	tenants.POST("/helm-registries", api.RequireAdminPermission(rbac.PermissionHelmRegistriesWrite), CreateRegistryHandler(deps))
	tenants.GET("/helm-registries", api.RequireAdminPermission(rbac.PermissionHelmRegistriesRead), ListRegistriesHandler(deps))
	tenants.GET("/helm-registries/:registry_id", api.RequireAdminPermission(rbac.PermissionHelmRegistriesRead), GetRegistryHandler(deps))
	tenants.DELETE("/helm-registries/:registry_id", api.RequireAdminPermission(rbac.PermissionHelmRegistriesWrite), DeleteRegistryHandler(deps))
	tenants.GET("/helm-registries/:registry_id/charts", api.RequireAdminPermission(rbac.PermissionHelmRegistriesRead), ListChartsHandler(deps))
	tenants.POST("/helm-registries/:registry_id/charts", api.RequireAdminPermission(rbac.PermissionHelmRegistriesChartsWrite), UploadChartHandler(deps))
}
