//go:build enterprise

package main

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/provenance"
	provenancepg "github.com/kurra-dev/kurra/enterprise/provenance/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// provenanceReaderAdapter satisfies api.ProvenanceReader (a
// primitive-typed interface internal/api can declare without importing
// the enterprise submodule) over a real provenance.Store — the two
// don't share a method signature (Store.Get takes/returns
// provenance.Subject/Statement; ProvenanceReader.GetStatement is
// string-typed), so this does the translation rather than the OSS
// interface being widened to know about enterprise types.
type provenanceReaderAdapter struct{ store provenance.Store }

func (a provenanceReaderAdapter) GetStatement(ctx context.Context, tenantID, ecosystem, name, digest string) (api.ProvenanceStatement, bool, error) {
	stmt, found, err := a.store.Get(ctx, tenantID, provenance.Subject{Ecosystem: ecosystem, Name: name, Digest: digest})
	if err != nil || !found {
		return api.ProvenanceStatement{}, found, err
	}
	return api.ProvenanceStatement{
		Status:           string(stmt.Status),
		PredicateType:    stmt.PredicateType,
		BuilderID:        stmt.Builder.ID,
		SourceRepository: stmt.Builder.SourceRepository,
		SourceRef:        stmt.Builder.SourceRef,
		WorkflowRef:      stmt.Builder.WorkflowRef,
		RunInvocationURI: stmt.Builder.RunInvocationURI,
		TrustRoot:        stmt.TrustRoot,
		Reason:           stmt.Error,
		VerifiedAt:       stmt.VerifiedAt,
	}, true, nil
}

var _ api.ProvenanceReader = provenanceReaderAdapter{}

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
// — see its doc). If a second OSS-side consumer needs the Ingester later
// (e.g. OCI's native hook, which — unlike npmpublish — lives outside
// enterprise/ and so can't just import provenance directly), give it a
// real OSS-defined interface then, mirroring api.NpmPublishExtension.
//
// reader (the third return value) is api.ProvenanceReader — a real
// OSS-declared interface, not `any`: ProvenanceReader's own method
// signature is already primitive-typed, so there's no enterprise-only
// type escaping across the build-tag boundary here the way there is for
// the Ingester. Wired into Deps.Provenance so lookupArtifactHandler's
// attestationsForDetail can read back whatever npmpublish's native hook
// (or the generic fallback API) already recorded.
func newProvenanceExtension(database *bun.DB, gateway *cache.Gateway, entitlementChecker entitlement.Checker) (extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps), ingester any, reader api.ProvenanceReader) {
	store := provenancepg.New(database)
	ing := &provenance.Ingester{
		Store:    store,
		Verifier: provenance.SigstoreVerifier{},
		Settings: gateway.Settings,
	}

	extend := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		provenance.RegisterRoutes(admin, store, ing.Verifier, entitlementChecker, gateway.Settings)
	}

	return extend, ing, provenanceReaderAdapter{store: store}
}
