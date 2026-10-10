//go:build enterprise

package main

import (
	"context"
	"errors"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/enterprise/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/enterprise/registrysignature"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// newSignatureChecker wires the registry signature policy
// (enterprise/registrysignature). Always constructed, regardless of license:
// entitlement.FeatureRegistrySignatures is checked per organization inside
// the checker, so an unlicensed one is simply never gated — same shape as
// newMinAgeChecker. An unexpired governance exception covering signature
// waives the policy for a package.
func newSignatureChecker(database *bun.DB, entitlementChecker entitlement.Checker, settings cache.SettingsResolver, files catalog.Reader, verifier *signature.Verifier) cache.SignatureChecker {
	c := registrysignature.New(entitlementChecker, settings)
	c.Exemptions = signatureExemptions{store: artifactgovernancepg.New(database)}
	c.Records = signatureRecords{files: files, verifier: verifier}
	return c
}

// signatureExemptions waives the registry signature policy for an artifact
// an unexpired allow override covers.
type signatureExemptions struct {
	store artifactgovernance.Store
}

func (s signatureExemptions) Exempt(ctx context.Context, principal auth.Principal, art registry.Artifact) (registrysignature.Exemption, error) {
	o, found, err := artifactgovernance.ExceptionFor(ctx, s.store, principal.TenantID, art, policy.GateSignature)
	if err != nil || !found {
		return registrysignature.Exemption{}, err
	}
	return registrysignature.Exemption{Exempt: true, Reason: "exception: " + o.Reason}, nil
}

// signatureRecords reads the record kept for the cached file a blocked entry
// names.
type signatureRecords struct {
	files    catalog.Reader
	verifier *signature.Verifier
}

func (s signatureRecords) RecordFor(ctx context.Context, tenantID string, e blockindex.Entry) (signature.Record, bool, error) {
	row, err := s.files.Get(ctx, tenantID, e.Ecosystem, e.Name, e.Version, e.Path)
	if errors.Is(err, catalog.ErrNotFound) || errors.Is(err, catalog.ErrAmbiguous) {
		return signature.Record{}, false, nil
	}
	if err != nil {
		return signature.Record{}, false, err
	}
	return s.verifier.Stored(ctx, tenantID, row.StorageKey)
}
