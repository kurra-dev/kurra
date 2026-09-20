//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/provenance"
	provenancepg "github.com/kurra-dev/kurra/enterprise/provenance/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newProvenanceExtension wires up SLSA/in-toto build-provenance
// verification for a tenant's self-produced artifacts — see the
// OSS-tagged twin of this file and the SLSA attestation design.
// Always wired in here regardless of license — same "always wired, gate
// lives inside" posture as newArtifactGovernanceChecker/newSBOMExtension —
// since entitlement.FeatureSLSAProvenance is checked per-organization
// inside routes.go's ingest handler, and a downgraded org must still be
// able to read whatever was already verified while licensed.
//
// gateway.Settings must already be set (same ordering constraint
// newSBOMExtension's doc calls out) — it's the tenancy.EffectiveSettings
// resolver the generic ingestion route uses to look up an org's custom
// trust root override.
//
// Deliberately doesn't return the underlying *provenance.Store/
// provenance.Ingester yet: nothing outside this package needs it until
// the native npm/OCI ingestion hooks and the package-detail read side
// are wired (see the SLSA attestation design's "Native ingestion"
// and "attestationStatus redesign" sections) — both need their own
// OSS-safe interface seam (mirroring api.NpmPublishExtension/
// api.ProvenanceReader), which doesn't exist yet either. Returning a
// concrete enterprise type here now, before any OSS-side code consumes
// it, would just have to be redesigned once those seams land.
func newProvenanceExtension(database *bun.DB, gateway *cache.Gateway, entitlementChecker entitlement.Checker) (extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := provenancepg.New(database)
	verifier := provenance.SigstoreVerifier{}

	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		provenance.RegisterRoutes(admin, store, verifier, entitlementChecker, gateway.Settings)
	}
}
