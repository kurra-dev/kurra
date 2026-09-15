import { EnterprisePanel } from "@/components/enterprise-panel";
import { Badge } from "@/components/ui/badge";
import type { ArtifactDetail } from "@/lib/types";
import { REPUTATION_BADGE_VARIANT } from "./format";

// ReputationPanel is read-only, unlike GovernancePanel — reputation is a
// live, unreviewed heuristic guess with no persisted row and no override
// endpoint (see the reputation verdict plan),
// so there's nothing here to Denylist/Isolate/Clear the way Governance's
// own stored decision has. Only rendered when a.reputation is present at
// all (not just empty) — see lookupArtifactHandler — so no separate
// permission check is needed here.
export function ReputationPanel({
  reputation,
  unlocked,
  entitlementsLoading,
}: {
  reputation: NonNullable<ArtifactDetail["reputation"]>;
  unlocked: boolean | undefined;
  entitlementsLoading: boolean;
}) {
  return (
    <div id="reputation-panel" className="mt-4">
      <EnterprisePanel
        title="Reputation"
        description="Automated name-similarity check against well-known package names."
        unlocked={unlocked}
        loading={entitlementsLoading}
        upsell="Upgrade to detect typosquatting and name-abuse risk automatically."
      >
        {reputation.status === "evaluated" ? (
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm text-text-muted">Status:</span>
            <Badge variant={REPUTATION_BADGE_VARIANT[reputation.decision]}>
              {reputation.decision}
            </Badge>
            {/* Not a confirmed verdict, deliberately: the detector
                has a real false-positive rate and no manual
                review/appeal path exists yet — see the plan's
                "What this plan does not decide" for why this exact
                copy is a product/legal call, not an engineering
                one, and why "allow" still shouldn't read as
                "confirmed clean" (some ecosystems have no
                popularity data to compare against at all). */}
            <span className="text-xs text-text-muted">
              Automated flag — not a confirmed verdict
            </span>
            {reputation.reasons && reputation.reasons.length > 0 && (
              <span className="text-sm text-text-muted">
                — {reputation.reasons.join("; ")}
              </span>
            )}
          </div>
        ) : (
          <span className="text-sm text-text-muted">
            {reputation.status === "error"
              ? "Reputation check temporarily unavailable."
              : reputation.reason}
          </span>
        )}
      </EnterprisePanel>
    </div>
  );
}
