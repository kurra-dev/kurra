package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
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
// Gated the same way the real handlers are (organization membership via
// sameOrg — see its own doc for the OSS-default "any org member" vs.
// enterprise OrgAccessChecker split) minus their billing:read permission
// check, which doesn't resolve to anything meaningful here: this build
// has no billing feature for a role to be granted access to, only the
// fact that it doesn't exist, which every org member is equally allowed
// to be told.
func RegisterBillingNotAvailable(admin *gin.RouterGroup, deps Deps) {
	billing := admin.Group("/organizations/:org_id/billing")
	billing.GET("/plans", billingNotAvailableHandler(deps))
	billing.GET("/subscription", billingNotAvailableHandler(deps))
}

func billingNotAvailableHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleViewer) {
			return
		}
		c.JSON(http.StatusOK, notAvailable{
			Status: "not_available",
			Reason: "This deployment isn't running kurra's hosted billing.",
		})
	}
}
