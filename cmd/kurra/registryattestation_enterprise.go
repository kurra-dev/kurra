//go:build enterprise

package main

import (
	"context"
	"errors"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/enterprise/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/enterprise/registryattestation"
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

// newAttestationChecker wires the build attestation policy
// (enterprise/registryattestation). Always constructed, regardless of license:
// entitlement.FeatureRegistrySignatures is checked per organization inside the
// checker, so an unlicensed one is simply never gated. An unexpired governance
// exception covering attestation waives the policy for a package.
func newAttestationChecker(database *bun.DB, entitlementChecker entitlement.Checker, settings cache.SettingsResolver, files catalog.Reader, verifier *signature.Verifier) cache.AttestationChecker {
	c := registryattestation.New(entitlementChecker, settings)
	c.Exemptions = attestationExemptions{store: artifactgovernancepg.New(database)}
	c.Records = attestationRecords{files: files, verifier: verifier}
	return c
}

// attestationExemptions waives the build attestation policy for an artifact an
// unexpired allow override covers.
type attestationExemptions struct {
	store artifactgovernance.Store
}

func (s attestationExemptions) Exempt(ctx context.Context, principal auth.Principal, art registry.Artifact) (registrysignature.Exemption, error) {
	o, found, err := artifactgovernance.ExceptionFor(ctx, s.store, principal.TenantID, art, policy.GateAttestation)
	if err != nil || !found {
		return registrysignature.Exemption{}, err
	}
	return registrysignature.Exemption{Exempt: true, Reason: "exception: " + o.Reason}, nil
}

// attestationRecords reads the build attestation record kept for the cached
// file a blocked entry names: the second record where the ecosystem also has a
// registry signature, else the file's one record when that is an attestation.
type attestationRecords struct {
	files    catalog.Reader
	verifier *signature.Verifier
}

func (s attestationRecords) RecordFor(ctx context.Context, tenantID string, e blockindex.Entry) (signature.Record, bool, error) {
	row, err := s.files.Get(ctx, tenantID, e.Ecosystem, e.Name, e.Version, e.Path)
	if errors.Is(err, catalog.ErrNotFound) || errors.Is(err, catalog.ErrAmbiguous) {
		return signature.Record{}, false, nil
	}
	if err != nil {
		return signature.Record{}, false, err
	}
	if rec, ok, err := s.verifier.StoredAttestation(ctx, tenantID, row.StorageKey); err != nil || ok {
		return rec, ok, err
	}
	rec, ok, err := s.verifier.Stored(ctx, tenantID, row.StorageKey)
	if err != nil || !ok || rec.Scheme != registry.SchemeAttestation {
		return signature.Record{}, false, err
	}
	return rec, true, nil
}
