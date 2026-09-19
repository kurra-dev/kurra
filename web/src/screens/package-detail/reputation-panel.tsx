import { ShieldQuestion } from "lucide-react";

import type { ArtifactDetail } from "@/lib/types";
import { REPUTATION_BADGE_VARIANT } from "./format";
import { TrustLedgerRow } from "./trust-ledger";

// ReputationPanel is read-only, unlike GovernancePanel — reputation is a
// live, unreviewed heuristic guess with no persisted row and no override
// endpoint (see the reputation verdict plan),
// so there's nothing here to Denylist/Isolate/Clear the way Governance's
// own stored decision has. Only rendered when a.reputation is present at
// all (not just empty) — see lookupArtifactHandler — so no separate
// permission check is needed here. Renders as one row of the TrustLedger
// (see index.tsx) rather than its own card.
export function ReputationPanel({
  reputation,
  unlocked,
  entitlementsLoading,
}: {
  reputation: NonNullable<ArtifactDetail["reputation"]>;
  unlocked: boolean | undefined;
  entitlementsLoading: boolean;
}) {
  const evaluated = reputation.status === "evaluated";
  return (
    <TrustLedgerRow
      id="reputation-panel"
      icon={<ShieldQuestion className="h-[13px] w-[13px]" aria-hidden="true" />}
      name="Reputation"
      kind="Automated"
      description={
        evaluated
          ? "Automated name-similarity check against well-known package names — not a confirmed verdict."
          : reputation.status === "error"
            ? "Reputation check temporarily unavailable."
            : reputation.reason
      }
      status={evaluated ? reputation.decision : undefined}
      statusVariant={evaluated ? REPUTATION_BADGE_VARIANT[reputation.decision] : undefined}
      locked={!unlocked}
      loading={entitlementsLoading}
      upsell="Upgrade to detect typosquatting and name-abuse risk automatically."
    >
      {evaluated && reputation.reasons && reputation.reasons.length > 0 && (
        <p className="mt-1 text-[11.5px] text-text-muted">
          {reputation.reasons.join("; ")}
        </p>
      )}
    </TrustLedgerRow>
  );
}
