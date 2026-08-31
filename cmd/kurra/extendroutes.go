package main

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
)

// composeExtendRoutes folds several api.Deps.ExtendRoutes-shaped
// closures into one — needed once more than one enterprise-only feature
// (Helm registries, org-level RBAC's membership CRUD, per-upstream
// access CRUD, SSO) wants to attach through that single field. nil
// entries (an OSS build's no-op twins) are skipped, so this is safe to
// call unconditionally regardless of which features are actually
// compiled in.
func composeExtendRoutes(fns ...func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		for _, fn := range fns {
			if fn != nil {
				fn(engine, admin, deps)
			}
		}
	}
}
