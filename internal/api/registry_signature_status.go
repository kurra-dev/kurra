package api

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// registrySignatureStatus is artifactDetail.RegistrySignature's shape: what
// verifying the upstream registry's signature for this cached file found, and
// how the registry signature policy treats it. Present for a mirror whose
// ecosystem's registry signs its metadata; omitted otherwise.
type registrySignatureStatus struct {
	// State is "verified", "unsigned", "invalid", "unverifiable",
	// "not_applicable" (a private upstream that publishes no keys),
	// "not_recorded" (cached before signatures were verified) or "error".
	State string `json:"state" enums:"verified,unsigned,invalid,unverifiable,not_applicable,not_recorded,error"`
	// Scheme is what the file was compared with: "signature" (a signature
	// over the registry's metadata, such as npm's) or "checksum_database" (the
	// file's hash against a signed log, such as Go's) or "attestation" (a signed
	// statement from the publisher that it built the file, such as PyPI's). It
	// decides how a screen words the result.
	Scheme string `json:"scheme" enums:"signature,checksum_database,attestation"`
	// KeyID is the upstream key that made a verified signature, or for an
	// attestation the publisher's build workflow.
	KeyID  string `json:"key_id,omitempty"`
	Reason string `json:"reason,omitempty"`
	// VerifiedAt is when the signature was last verified.
	VerifiedAt *time.Time `json:"verified_at,omitempty"`
	// Policy is the effective registry signature policy for this ecosystem
	// ("off", "warn" or "require"). Omitted for a caller without
	// governance:read and for an organization without the feature.
	Policy string `json:"policy,omitempty" enums:"off,warn,require"`
	// Blocked is true when the policy stops the download. Pending is true
	// when the policy has no usable record to judge and will verify the file
	// on its next pull, so there is no verdict yet.
	Blocked bool `json:"blocked"`
	Pending bool `json:"pending,omitempty"`
	// PolicyReason is why the policy refuses or warns about this version: the
	// verdict's own words (for an attestation, for instance, that its publisher
	// is not allowed). Omitted when the policy accepts it.
	PolicyReason string `json:"policy_reason,omitempty"`
	// Provenance is where and how a verified attestation says the file was
	// built. Omitted when the state is not "verified" or the attestation names
	// none of it.
	Provenance *provenanceStatus `json:"provenance,omitempty"`
	// EnforcedAt is when the file's signature is held to a rule. "publish" for
	// a hosted registry: it judged the signature when the file was published,
	// against the keys registered on that registry, and the tenant's registry
	// signature policy does not apply on a pull. Omitted for a mirror, where
	// that policy rules on every pull.
	EnforcedAt string `json:"enforced_at,omitempty" enums:"publish"`
} //@name RegistrySignatureStatus

// provenanceStatus is where and how a verified attestation says a file was
// built, read from the signer's certificate. Every field is omitted when the
// certificate does not name it. Links are https only; commit_url and
// workflow_url are built only for GitHub.
type provenanceStatus struct {
	// Issuer is the OIDC issuer that vouched for the build, such as
	// "https://token.actions.githubusercontent.com".
	Issuer     string `json:"issuer,omitempty"`
	Repository string `json:"repository,omitempty"`
	Ref        string `json:"ref,omitempty"`
	Commit     string `json:"commit,omitempty"`
	CommitURL  string `json:"commit_url,omitempty"`
	// Workflow is the path of the build definition in the repository.
	Workflow    string `json:"workflow,omitempty"`
	WorkflowURL string `json:"workflow_url,omitempty"`
	// Trigger is the event that started the run, such as "push".
	Trigger string `json:"trigger,omitempty"`
	// Runner is where the build ran, such as "github-hosted" or "self-hosted".
	Runner string `json:"runner,omitempty"`
	RunURL string `json:"run_url,omitempty"`
	// PredicateType is the kind of statement the attestation makes.
	PredicateType string `json:"predicate_type,omitempty"`
	// LogIndex is the entry's position in the transparency log, and LogURL
	// opens it. SignedAt is when the log recorded the signature.
	LogIndex *int64     `json:"log_index,omitempty"`
	LogURL   string     `json:"log_url,omitempty"`
	SignedAt *time.Time `json:"signed_at,omitempty"`
} //@name ProvenanceStatus

func provenanceStatusOf(p *registry.Provenance) *provenanceStatus {
	if p == nil {
		return nil
	}
	return &provenanceStatus{
		Issuer: p.Issuer, Repository: p.Repository, Ref: p.Ref, Commit: p.Commit, CommitURL: p.CommitURL,
		Workflow: p.Workflow, WorkflowURL: p.WorkflowURL, Trigger: p.Trigger, Runner: p.Runner, RunURL: p.RunURL,
		PredicateType: p.PredicateType, LogIndex: p.LogIndex, LogURL: p.LogURL, SignedAt: p.SignedAt,
	}
}

// upstreamAttestationForDetail is artifactDetail.UpstreamAttestation's builder.
// Like the registry signature it reads only what was kept when the file was
// cached. Its policy fields follow the attestation policy and need
// governance:read, like the registry signature's.
func upstreamAttestationForDetail(ctx context.Context, deps Deps, principal auth.Principal, tenantID string, rec catalog.Record, withPolicy bool) *registrySignatureStatus {
	if deps.Gateway == nil {
		return nil
	}
	reg, art, mirror := mirrorRegistry(ctx, deps, tenantID, rec)
	if !mirror {
		return nil
	}
	// The adapter the registry signature is judged with, so a Docker mirror's
	// build attestation (a keyless cosign signature or SLSA provenance) shows.
	adapter, ok := mirrorVerifierAdapter(deps, reg)
	if !ok {
		return nil
	}
	// Already the registry signature; a second row would show it twice.
	if cache.AttestationIsPrimary(adapter, art) {
		return nil
	}
	principal.TenantID = tenantID
	st, covered, err := deps.Gateway.AttestationStatus(ctx, principal, art, rec.StorageKey, adapter)
	if !covered {
		return nil
	}
	if err != nil {
		slog.WarnContext(ctx, "upstream attestation status failed for detail page", "ecosystem", rec.Ecosystem, "name", rec.Name, "err", err)
		return &registrySignatureStatus{State: "error", Scheme: registry.SchemeAttestation, Reason: "attestation status temporarily unavailable"}
	}
	out := statusFromRecord(st)
	out.Scheme = registry.SchemeAttestation
	withAttestationPolicy(ctx, deps, principal, tenantID, rec.Ecosystem, st, out, withPolicy)
	return out
}

// statusFromRecord is the part of a registrySignatureStatus that comes from the
// kept record.
func statusFromRecord(st cache.SignatureStatus) *registrySignatureStatus {
	out := &registrySignatureStatus{State: "not_recorded", Scheme: st.Scheme}
	if st.Recorded {
		out.State = string(st.Record.State)
		out.KeyID = st.Record.KeyID
		out.Reason = st.Record.Reason
		if st.Record.State == signature.StateVerified {
			out.Provenance = provenanceStatusOf(st.Record.Provenance)
		}
		if !st.Record.VerifiedAt.IsZero() {
			at := st.Record.VerifiedAt
			out.VerifiedAt = &at
		}
	}
	return out
}

// withPolicyFields adds how a policy treats the record to out, for a caller who
// may see it and an organization licensed for it. mode is the effective policy
// mode for the ecosystem.
func withPolicyFields(ctx context.Context, deps Deps, principal auth.Principal, tenantID string, st cache.SignatureStatus, out *registrySignatureStatus, withPolicy bool, mode func(settings map[string]any) string) {
	if !withPolicy || !st.Enforced || deps.Entitlement == nil {
		return
	}
	if licensed, err := deps.Entitlement.HasFeature(ctx, principal.OrganizationID, entitlement.FeatureRegistrySignatures); err != nil || !licensed {
		return
	}
	if deps.Gateway.Settings != nil {
		if settings, err := deps.Gateway.Settings.EffectiveSettings(ctx, tenantID); err == nil {
			out.Policy = mode(settings)
		}
	}
	out.Blocked = st.Verdict.Blocked
	out.Pending = st.Pending
	if st.Verdict.Blocked || st.Verdict.Warn {
		out.PolicyReason = st.Verdict.Reason
	}
}

func withAttestationPolicy(ctx context.Context, deps Deps, principal auth.Principal, tenantID, ecosystem string, st cache.SignatureStatus, out *registrySignatureStatus, withPolicy bool) {
	withPolicyFields(ctx, deps, principal, tenantID, st, out, withPolicy, func(s map[string]any) string {
		return tenancy.AttestationPolicy(s, ecosystem)
	})
}

// hostedSignedFile reports whether rec is a file of a hosted registry whose
// publish checks its signature and keeps the result: a Maven file other than a
// signature or bundle, an rpm or apk package, a Helm chart or a Terraform
// provider archive.
func hostedSignedFile(rec catalog.Record) bool {
	switch rec.Ecosystem {
	case "maven-published":
		return !strings.HasSuffix(rec.Path, ".asc") && !strings.HasSuffix(rec.Path, ".sigstore.json")
	case "rpm-published", "apk-published", "helm-published":
		return true
	case "terraform-published":
		return rec.Platform != ""
	}
	return false
}

// hostedRegistrySignatureForDetail is registrySignatureForDetail for a hosted
// registry's file: what its publish found, against the keys registered on the
// registry. There is no policy to report, since the registry judged it when it
// was published.
func hostedRegistrySignatureForDetail(ctx context.Context, deps Deps, tenantID string, rec catalog.Record) *registrySignatureStatus {
	kept, found, err := deps.Gateway.HostedVerification(ctx, tenantID, rec.StorageKey)
	if err != nil {
		slog.WarnContext(ctx, "hosted signature status failed for detail page", "ecosystem", rec.Ecosystem, "name", rec.Name, "err", err)
		return &registrySignatureStatus{State: "error", Scheme: registry.SchemeSignature, Reason: "signature status temporarily unavailable", EnforcedAt: "publish"}
	}
	out := statusFromRecord(cache.SignatureStatus{Scheme: registry.SchemeSignature, Record: kept, Recorded: found})
	out.EnforcedAt = "publish"
	return out
}

// registrySignatureForDetail is artifactDetail.RegistrySignature's builder.
// It reads only what was kept when the file was cached and contacts no
// upstream, so it costs the page nothing when an upstream is down. withPolicy
// is whether the caller may see the organization's policy.
func registrySignatureForDetail(ctx context.Context, deps Deps, principal auth.Principal, tenantID string, rec catalog.Record, withPolicy bool) *registrySignatureStatus {
	if deps.Gateway == nil {
		return nil
	}
	if hostedSignedFile(rec) {
		return hostedRegistrySignatureForDetail(ctx, deps, tenantID, rec)
	}
	reg, art, mirror := mirrorRegistry(ctx, deps, tenantID, rec)
	if !mirror {
		return nil
	}
	adapter, ok := mirrorVerifierAdapter(deps, reg)
	if !ok {
		return nil
	}
	principal.TenantID = tenantID
	st, covered, err := deps.Gateway.SignatureStatus(ctx, principal, art, rec.StorageKey, adapter)
	if !covered {
		return nil
	}
	if err != nil {
		slog.WarnContext(ctx, "registry signature status failed for detail page", "ecosystem", rec.Ecosystem, "name", rec.Name, "err", err)
		return &registrySignatureStatus{State: "error", Reason: "registry signature status temporarily unavailable"}
	}

	out := statusFromRecord(st)
	if st.Scheme == registry.SchemeAttestation {
		// An attestation is the adapter's only verification here, so the
		// attestation policy is the one that rules on it.
		withAttestationPolicy(ctx, deps, principal, tenantID, rec.Ecosystem, st, out, withPolicy)
		return out
	}
	withPolicyFields(ctx, deps, principal, tenantID, st, out, withPolicy, func(s map[string]any) string {
		return tenancy.SignaturePolicy(s, rec.Ecosystem)
	})
	return out
}
