//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/mavenpackage"
	mavenpackagepg "github.com/kurra-dev/kurra/enterprise/mavenpackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/mavenpublish"
	"github.com/kurra-dev/kurra/enterprise/provenance"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newMavenPublishExtension wires up a tenant's own deployed Maven
// artifacts — see the OSS-tagged twin of this file and
// api.MavenPublishExtension's doc. entitlementChecker is always wired in
// regardless of license — see entitlement.Checker's own doc — since it's
// mavenpublish.Extension's own HasFeature check
// (entitlement.FeaturePrivateRegistry, gating only the deploy/delete
// write path) that decides per-organization, not this constructor.
//
// provenanceIngester is newProvenanceExtension's `any`-typed return value
// (see that constructor's doc), type-asserted back here so HandlePut can
// recognize a real Maven Central .sigstore.json sibling inline — see
// the SLSA attestation design's "Native ingestion" section. Same
// nil-safe ",ok" posture as npmpublish's identical wiring.
//
// The returned extendRoutes closure registers the admin-API delete
// endpoint (enterprise/mavenpublish.RegisterRoutes) — mvn deploy's own
// wire protocol has no delete, see that function's doc. maxDeployBytes is
// config.PublishLimits.Maven.
func newMavenPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, provenanceIngester any, maxDeployBytes int64) (api.MavenPublishExtension, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	ing, _ := provenanceIngester.(*provenance.Ingester)
	store := mavenpackagepg.New(database)
	ext := &mavenpublish.Extension{
		Store:          store,
		Gateway:        gateway,
		Usage:          usageStore,
		Entitlement:    entitlementChecker,
		Provenance:     ing,
		MaxDeployBytes: maxDeployBytes,
	}

	extend := func(_ *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
		mavenpublish.RegisterRoutes(admin, mavenpackage.Store(store), entitlementChecker)
	}

	return ext, extend
}
