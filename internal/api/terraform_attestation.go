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
func terraformAttestationStatus(ctx context.Context, deps Deps, tenantID, ecosystem, name, version, platform string) notAvailable {
	if ecosystem != "terraform" || deps.TerraformAttestations == nil || platform == "" {
		return notAvailableAttestations
	}
	namespace, typ, ok := terraform.ParseProviderName(name)
	if !ok {
		return notAvailableAttestations
	}
	result, found, err := deps.TerraformAttestations.GetVerification(ctx, tenantID, namespace, typ, version, platform)
	if err != nil {
		slog.WarnContext(ctx, "get terraform attestation failed", "namespace", namespace, "type", typ, "version", version, "err", err)
		return notAvailableAttestations
	}
	if !found {
		return notAvailableAttestations
	}
	return notAvailable{
		Status: "verified",
		Reason: fmt.Sprintf("SHA256SUMS + GPG signature verified against key %s at %s", result.KeyFingerprint, result.VerifiedAt.Format("2006-01-02T15:04:05Z07:00")),
	}
}
