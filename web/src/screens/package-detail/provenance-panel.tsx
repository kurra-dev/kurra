import { FileCheck2 } from "lucide-react";

import type { AttestationStatus } from "@/lib/types";
import { LocalDateTime } from "@/components/local-time";
import { TrustLedgerRow } from "./trust-ledger";

// ProvenancePanel is the package-detail page's read-only view onto a
// self-produced artifact's SLSA/in-toto build provenance (see
// the SLSA attestation design) — distinct from Terraform's own
// "Signature verification" card (multi-file-section.tsx), which checks a
// *proxied* provider archive's authenticity, not build provenance for
// something kurra itself received a publish/push for. Only ever rendered
// for ecosystem="npm-published" today (see index.tsx's isNpmPublished) —
// the one real backend this feature has (enterprise/npmpublish's native
// `npm publish --provenance` hook); every other ecosystem's attestations
// is never Kind "slsa_provenance", so this panel would just show
// "No SLSA/in-toto build provenance..." for artifacts that structurally
// can't have any, which is why the ecosystem gate exists instead of
// switching on Kind alone. Renders as one row of the TrustLedger (see
// index.tsx) rather than its own card.
export function ProvenancePanel({
  attestations,
  unlocked,
  entitlementsLoading,
}: {
  attestations: AttestationStatus;
  unlocked: boolean | undefined;
  entitlementsLoading: boolean;
}) {
  // Narrowed once here (not a bare boolean re-check below) so accessing
  // slsa/verified_at — present on this union member only — stays
  // type-safe without repeating the kind check at every access site.
  const slsa = attestations.kind === "slsa_provenance" ? attestations : undefined;
  const verified = slsa?.status === "verified";
  const failed = slsa?.status === "failed";

  return (
    <TrustLedgerRow
      id="provenance-panel"
      icon={<FileCheck2 className="h-[13px] w-[13px]" aria-hidden="true" />}
      name="Build provenance"
      kind="SLSA / in-toto"
      description={
        verified
          ? `Sigstore-verified build${slsa?.slsa?.source_repository ? ` from ${slsa.slsa.source_repository}` : ""}.`
          : failed
            ? (slsa?.reason || "Provenance verification failed.")
            : "No SLSA/in-toto build provenance has been attached to this artifact yet."
      }
      status={verified ? "verified" : failed ? "failed" : undefined}
      statusVariant={verified ? "success" : failed ? "danger" : undefined}
      locked={!unlocked}
      loading={entitlementsLoading}
      upsell="Upgrade to verify SLSA/in-toto build provenance for self-published artifacts."
    >
      {verified && slsa?.slsa && (
        <dl className="mt-2 grid grid-cols-1 gap-x-3 gap-y-1 text-[11px] text-text-muted sm:grid-cols-2">
          <div>
            <dt className="inline font-semibold text-text">Builder: </dt>
            <dd className="inline break-all">{slsa.slsa.builder_id}</dd>
          </div>
          {slsa.slsa.source_ref && (
            <div>
              <dt className="inline font-semibold text-text">Ref: </dt>
              <dd className="inline break-all">{slsa.slsa.source_ref}</dd>
            </div>
          )}
          {slsa.slsa.workflow_ref && (
            <div className="sm:col-span-2">
              <dt className="inline font-semibold text-text">Workflow: </dt>
              <dd className="inline break-all">{slsa.slsa.workflow_ref}</dd>
            </div>
          )}
          <div>
            <dt className="inline font-semibold text-text">Trust root: </dt>
            <dd className="inline break-all">{slsa.slsa.trust_root}</dd>
          </div>
        </dl>
      )}
      {slsa?.verified_at && (
        <p className="mt-1.5 text-[11px] text-text-muted">
          {verified ? "Verified" : "Checked"} <LocalDateTime iso={slsa.verified_at} />.
        </p>
      )}
    </TrustLedgerRow>
  );
}
