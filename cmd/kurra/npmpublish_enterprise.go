//go:build enterprise

package main

import (
	"github.com/uptrace/bun"

	enterprisenpmpkgpg "github.com/kurra-dev/kurra/enterprise/npmpackage/postgres"
	"github.com/kurra-dev/kurra/enterprise/npmpublish"
	"github.com/kurra-dev/kurra/enterprise/provenance"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/usage"
)

// newNpmPublishExtension wires up a tenant's own published npm packages —
// see the OSS-tagged twin of this file and api.NpmPublishExtension's doc.
// entitlementChecker is always wired in regardless of license — see
// entitlement.Checker's own doc — since it's npmpublish.Extension's own
// HasFeature check (entitlement.FeaturePrivateRegistry, gating only the
// publish/unpublish write path) that decides per-organization, not this
// constructor.
//
// provenanceIngester is newProvenanceExtension's `any`-typed return value
// (see that constructor's doc for why it's not the concrete
// *provenance.Ingester) — type-asserted back here, inside the same
// enterprise build, so HandlePublish can recognize a real `npm publish
// --provenance` bundle inline (see
// the SLSA attestation design's "Native ingestion" section). The
// ",ok" form leaves Extension.Provenance nil if it's ever nil/wrong-typed
// (defensive; main.go's wiring order guarantees a real *Ingester today)
// — nil is npmpublish's existing "feature not available" posture, not a
// new failure mode. maxPublishBytes is config.PublishLimits.Npm.
func newNpmPublishExtension(database *bun.DB, gateway *cache.Gateway, usageStore usage.Store, entitlementChecker entitlement.Checker, provenanceIngester any, maxPublishBytes int64) api.NpmPublishExtension {
	ing, _ := provenanceIngester.(*provenance.Ingester)
	return &npmpublish.Extension{
		Store:           enterprisenpmpkgpg.New(database),
		Gateway:         gateway,
		Usage:           usageStore,
		Entitlement:     entitlementChecker,
		Provenance:      ing,
		MaxPublishBytes: maxPublishBytes,
	}
}
