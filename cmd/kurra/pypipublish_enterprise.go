//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/provenance"
	pypipackagepg "github.com/kurra-dev/kurra/enterprise/pypipackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/pypipublish"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newPyPIPublishExtension wires up a tenant's own uploaded PyPI
// releases — see the OSS-tagged twin of this file and
// api.PyPIPublishExtension's doc. entitlementChecker is always wired in
// regardless of license — see entitlement.Checker's own doc — since it's
// pypipublish.Extension's own HasFeature check
// (entitlement.FeaturePrivateRegistry, gating only upload/delete) that
// decides per-organization, not this constructor.
//
// provenanceIngester is newProvenanceExtension's `any`-typed return value
// (see that constructor's doc), type-asserted back here so HandleUpload
// can recognize a real PEP 740 `attestations` field inline — see
// the SLSA attestation design's "Native ingestion" section. Same
// nil-safe ",ok" posture as npmpublish's identical wiring.
//
// The returned extendRoutes closure registers the admin-API delete
// endpoint (enterprise/pypipublish.RegisterRoutes) — twine upload's own
// wire protocol has no delete, see that function's doc. maxUploadBytes is
// config.PublishLimits.PyPI.
func newPyPIPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, provenanceIngester any, maxUploadBytes int64) (api.PyPIPublishExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	ing, _ := provenanceIngester.(*provenance.Ingester)
	store := pypipackagepg.New(database)
	ext := &pypipublish.Extension{
		Store:          store,
		Gateway:        gateway,
		Usage:          usageStore,
		Entitlement:    entitlementChecker,
		Provenance:     ing,
		MaxUploadBytes: maxUploadBytes,
	}

	extend := func(_ *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
		pypipublish.RegisterRoutes(admin, store, entitlementChecker)
	}

	return ext, extend
}
