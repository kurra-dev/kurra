package app

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apkhosted"
	"github.com/kurra-dev/kurra/internal/registries"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
)

// wireApk builds the handler for a tenant's own hosted apk registries.
// Uploads and signature activation check the hosted-registry entitlement per
// request; reads never do. apk has no push protocol, so the write side is an
// admin-API route.
func wireApk(e *hostedEnv) hostedWiring {
	h := &apkhosted.Handler{
		Store:          e.Stores.Apk,
		Gateway:        e.Gateway,
		Usage:          e.Usage,
		Keys:           signingkeyspg.New(e.Database),
		Entitlement:    e.Entitlement,
		Governance:     e.governance(),
		Reservations:   e.Reservations,
		EverHosted:     e.MirrorDenier,
		Guardrail:      e.guardrail,
		MaxUploadBytes: e.Cfg.PublishLimits.Apk,
	}

	// Deletes the .apk files of hosted apk registries that no package
	// references. No entitlement check.
	newApkReaperExtension(e.Jobs, e.Stores.Apk, e.Gateway.TenantStorage, e.Audit, e.Cfg.ApkPoolGrace, e.Cfg.ApkReaperInterval, e.Meter)

	return hostedWiring{
		Eco:     registries.Apk,
		Handler: h,
		Prober:  &apkhosted.Prober{Registries: e.Registries, Gateway: e.Gateway, Client: e.UpstreamClient},
		Routes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			h.RegisterRoutes(admin, d.Registries)
		},
		Attach: func(d *api.Deps) { d.ApkHosted = h },
	}
}
