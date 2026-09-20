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
// resolver the generic ingestion route (and Ingester below) use to look
// up an org's custom trust root override.
//
// ingester is returned as `any`, not the concrete *provenance.Ingester:
// this file and its OSS twin must declare identical signatures, and
// *provenance.Ingester doesn't exist under the OSS build tag at all (the
// whole enterprise/provenance package is enterprise-tagged). main.go
// threads the value straight through to newNpmPublishExtension without
// needing to call anything on it itself; that constructor's own
// enterprise twin type-asserts it back to *provenance.Ingester (nil-safe
// — see its doc). If a second OSS-side consumer needs this later (e.g.
// OCI's native hook, which — unlike npmpublish — lives outside
// enterprise/ and so can't just import provenance directly), give it a
// real OSS-defined interface then, mirroring api.NpmPublishExtension.
func newProvenanceExtension(database *bun.DB, gateway *cache.Gateway, entitlementChecker entitlement.Checker) (extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps), ingester any) {
	store := provenancepg.New(database)
	ing := &provenance.Ingester{
		Store:    store,
		Verifier: provenance.SigstoreVerifier{},
		Settings: gateway.Settings,
	}

	extend := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		provenance.RegisterRoutes(admin, store, ing.Verifier, entitlementChecker, gateway.Settings)
	}

	return extend, ing
}
