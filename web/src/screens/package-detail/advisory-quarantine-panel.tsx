import { ShieldQuestion } from "lucide-react";

import { LocalDateTime } from "@/components/local-time";
import type { AdvisoryQuarantineVerdict, ArtifactDetail } from "@/lib/types";
import { GOVERNANCE_BADGE_VARIANT } from "./format";
import { TrustLedgerRow } from "./trust-ledger";

// AdvisoryQuarantinePanel is the package-detail page's read-only view
// onto enterprise/advisoryquarantine's own computed verdict for this
// exact (ecosystem, name, version) — npm-only, since that's the only
// grain advisory data itself has (advisoryquarantine.Checker.Check's
// doc). Distinct from GovernancePanel above: that panel's status
// already reflects this same decision when Source is "automated" (see
// governanceStatus's doc) — this panel exists to show *why*, by cross-
// linking each matched advisory id to its entry in the Vulnerabilities
// card, joining against that card's own already-fetched advisories
// client-side rather than a second advisory-detail fetch. Renders as
// one row of the TrustLedger (see index.tsx) rather than its own card.
export function AdvisoryQuarantinePanel({
  artifact: a,
  verdict,
  unlocked,
  entitlementsLoading,
}: {
  artifact: ArtifactDetail;
  verdict: AdvisoryQuarantineVerdict | undefined;
  unlocked: boolean | undefined;
  entitlementsLoading: boolean;
}) {
  const matched = verdict?.matched_advisory_ids ?? [];
  return (
    <TrustLedgerRow
      id="advisory-quarantine-panel"
      icon={<ShieldQuestion className="h-[13px] w-[13px]" aria-hidden="true" />}
      name="Advisory quarantine"
      kind="Automated · npm-only"
      description="Computed from npm's own advisory data against this tenant's configured severity thresholds."
      status={a.governance.decision}
      statusVariant={GOVERNANCE_BADGE_VARIANT[a.governance.decision]}
      locked={!unlocked}
      loading={entitlementsLoading}
      upsell="Upgrade to automatically quarantine or block packages with known advisories."
    >
      {a.governance.source === "manual" && (
        <p className="mt-1 text-[11.5px] text-text-muted">
          Overridden by a manual decision — see Governance above.
        </p>
      )}

      {matched.length > 0 && (
        <div className="mt-2 flex flex-wrap items-center gap-2">
          <span className="text-[11.5px] text-text-muted">Matched advisories:</span>
          {matched.map((id) => (
            <a
              key={id}
              href={`#advisory-${id}`}
              className="text-[11px] text-accent underline underline-offset-2 hover:text-accent-hover"
              onClick={(e) => {
                e.preventDefault();
                document
                  .getElementById(`advisory-${id}`)
                  ?.scrollIntoView({ behavior: "smooth", block: "start" });
              }}
            >
              #{id}
            </a>
          ))}
        </div>
      )}

      <p className="mt-1.5 text-[11px] text-text-muted">
        {verdict ? (
          <>
            Last evaluated <LocalDateTime iso={verdict.evaluated_at} />.
          </>
        ) : (
          "Not yet evaluated for this exact version."
        )}
      </p>
    </TrustLedgerRow>
  );
}
