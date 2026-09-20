package api

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/registry/terraform"
)

// terraformAttestationStatus is lookupArtifactHandler's Attestations
// value for a Terraform provider archive — see
// internal/registry/terraform's package doc for where the underlying
// verification runs (Adapter.Fetch, at cache-fill time) and
// terraform_provider_attestations' migration for what's recorded. Falls
// back to notAvailableAttestations for every non-Terraform ecosystem, a
// Terraform module (no SHASUMS/signature scheme — see
// terraform.ParseProviderName's doc), a build with no
// deps.TerraformAttestations wired, or an archive kurra hasn't verified
// (recorded before this feature existed, or platform not yet cached).
func terraformAttestationStatus(ctx context.Context, deps Deps, tenantID, ecosystem, name, version, platform string) attestationStatus {
	notAvailableStatus := attestationStatus{notAvailable: notAvailableAttestations, Kind: attestationKindNotAvailable}
	if ecosystem != "terraform" || deps.TerraformAttestations == nil || platform == "" {
		return notAvailableStatus
	}
	namespace, typ, ok := terraform.ParseProviderName(name)
	if !ok {
		return notAvailableStatus
	}
	result, found, err := deps.TerraformAttestations.GetVerification(ctx, tenantID, namespace, typ, version, platform)
	if err != nil {
		slog.WarnContext(ctx, "get terraform attestation failed", "namespace", namespace, "type", typ, "version", version, "err", err)
		return notAvailableStatus
	}
	if !found {
		return notAvailableStatus
	}
	// VerifiedAt used to be baked into Reason as free text, regex-scraped
	// back out client-side (web/src/screens/package-detail/cells.tsx's
	// renderAttestationReason) — now a real field (see attestationStatus's
	// doc), so a second real backend (slsaAttestationStatus) didn't have
	// to keep extending that string format.
	verifiedAt := result.VerifiedAt
	return attestationStatus{
		notAvailable: notAvailable{
			Status: "verified",
			Reason: fmt.Sprintf("SHA256SUMS + GPG signature verified against key %s", result.Key.Fingerprint),
		},
		Kind:       attestationKindTerraformGPGSig,
		VerifiedAt: &verifiedAt,
		SigningKey: &signingKey{
			KeyID:       result.Key.KeyID,
			Fingerprint: result.Key.Fingerprint,
			Name:        result.Key.Name,
			Email:       result.Key.Email,
			CreatedAt:   result.Key.CreatedAt,
			ExpiresAt:   result.Key.ExpiresAt,
		},
	}
}
