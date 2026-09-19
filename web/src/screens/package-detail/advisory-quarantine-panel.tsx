import { EnterprisePanel } from "@/components/enterprise-panel";
import { Badge } from "@/components/ui/badge";
import { LocalDateTime } from "@/components/local-time";
import type { AdvisoryQuarantineVerdict, ArtifactDetail } from "@/lib/types";
import { GOVERNANCE_BADGE_VARIANT } from "./format";

// AdvisoryQuarantinePanel is the package-detail page's read-only view
// onto enterprise/advisoryquarantine's own computed verdict for this
// exact (ecosystem, name, version) — npm-only, since that's the only
// grain advisory data itself has (advisoryquarantine.Checker.Check's
// doc). Distinct from GovernancePanel above: that panel's status
// already reflects this same decision when Source is "automated" (see
// governanceStatus's doc) — this panel exists to show *why*, by cross-
// linking each matched advisory id to its entry in the Vulnerabilities
// card, joining against that card's own already-fetched advisories
// client-side rather than a second advisory-detail fetch.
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
    <div id="advisory-quarantine-panel" className="mt-4">
      <EnterprisePanel
        title="Automated advisory quarantine"
        description="Automatic quarantine/block decisions computed from npm's own advisory data against this tenant's configured severity thresholds."
        unlocked={unlocked}
        loading={entitlementsLoading}
        upsell="Upgrade to automatically quarantine or block packages with known advisories."
      >
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-sm text-text-muted">Status:</span>
          <Badge variant={GOVERNANCE_BADGE_VARIANT[a.governance.decision]}>
            {a.governance.decision}
          </Badge>
          {a.governance.source === "manual" && (
            <span className="text-xs text-text-muted">
              Overridden by a manual decision — see Governance above.
            </span>
          )}
        </div>

        {matched.length > 0 && (
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <span className="text-sm text-text-muted">Matched advisories:</span>
            {matched.map((id) => (
              <a
                key={id}
                href={`#advisory-${id}`}
                className="text-xs text-accent underline underline-offset-2 hover:text-accent-hover"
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

        <p className="mt-2 text-xs text-text-muted">
          {verdict ? (
            <>
              Last evaluated <LocalDateTime iso={verdict.evaluated_at} />.
            </>
          ) : (
            "Not yet evaluated for this exact version."
          )}
        </p>
      </EnterprisePanel>
    </div>
  );
}
