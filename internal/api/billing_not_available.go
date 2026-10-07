package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// RegisterBillingNotAvailable registers OSS/unlicensed-build fallbacks
// for GET .../billing/plans and GET .../billing/subscription — routes
// that otherwise wouldn't exist at all outside a -tags saas build (see
// enterprise/saas/billing.go's own RegisterAdminRoutes, and
// the SaaS startup hook/saas_hook_oss.go, exactly one of which
// ever runs). Without this, the web console's own billing.tsx correctly
// renders a "not available" notice either way, but only by treating a
// raw 404 as that signal — a real error status the browser's own
// console/network tab flags red, for a state that isn't actually an
// error. Responding 200 with the same notAvailable shape used elsewhere
// in this API (artifacts.go, sbom.go, ...) is the honest version of the
// same fact: this deployment simply doesn't have hosted billing built
// in, same posture as any other unlicensed/unbuilt capability.
//
// Gated on organizations:read, which every organization role holds, rather
// than the real handlers' billing:read: this build has no billing for a
// role to be granted, only the fact that it doesn't exist, which every
// org member is equally allowed to be told.
func RegisterBillingNotAvailable(admin *gin.RouterGroup, deps Deps) {
	billing := admin.Group("/organizations/:org_id/billing", RequireAdminPermission(rbac.PermissionOrganizationsRead))
	billing.GET("/plans", billingNotAvailableHandler(deps))
	billing.GET("/subscription", billingNotAvailableHandler(deps))
}

func billingNotAvailableHandler(_ Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrganizationsRead) {
			return
		}
		c.JSON(http.StatusOK, notAvailable{
			Status: "not_available",
			Reason: "This deployment isn't running kurra's hosted billing.",
		})
	}
}
