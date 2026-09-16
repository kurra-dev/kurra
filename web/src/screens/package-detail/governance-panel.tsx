import { EnterprisePanel } from "@/components/enterprise-panel";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import type { ArtifactDetail, GovernanceDecision } from "@/lib/types";
import { GOVERNANCE_BADGE_VARIANT } from "./format";

// GovernancePanel is the artifact-detail page's own Denylist/Isolate/
// Clear/Escalate controls — same decision vocabulary as
// screens/governance.tsx's tenant-wide version of this pair of actions,
// scoped down to the one selected artifact.
export function GovernancePanel({
  artifact: a,
  unlocked,
  entitlementsLoading,
  reason,
  onReasonChange,
  onSetDecision,
  settingDecision,
  onEscalate,
  onClearOverride,
  clearingOverride,
}: {
  artifact: ArtifactDetail;
  unlocked: boolean | undefined;
  entitlementsLoading: boolean;
  reason: string;
  onReasonChange: (reason: string) => void;
  onSetDecision: (decision: GovernanceDecision) => void;
  settingDecision: boolean;
  onEscalate: () => void;
  onClearOverride: () => void;
  clearingOverride: boolean;
}) {
  return (
    <div id="governance-panel" className="mt-4">
      <EnterprisePanel
        title="Governance"
        description="Denylist or isolate this artifact to stop it being served further."
        unlocked={unlocked}
        loading={entitlementsLoading}
        upsell="Upgrade to block or quarantine individual artifacts."
      >
        <div className="flex items-center gap-2">
          <span className="text-sm text-text-muted">Status:</span>
          <Badge variant={GOVERNANCE_BADGE_VARIANT[a.governance.decision]}>
            {a.governance.decision}
          </Badge>
          {a.governance.reasons && a.governance.reasons.length > 0 && (
            <span className="text-sm text-text-muted">
              — {a.governance.reasons.join("; ")}
            </span>
          )}
        </div>

        {a.governance.decision === "allow" ? (
          <div className="mt-3 flex flex-wrap items-end gap-2">
            <div className="min-w-[200px] flex-1">
              <Label htmlFor="governance-reason" className="text-xs">
                Reason
              </Label>
              <Input
                id="governance-reason"
                value={reason}
                onChange={(e) => onReasonChange(e.target.value)}
                placeholder="Why is this being flagged?"
              />
            </div>
            <Button
              variant="destructive"
              size="sm"
              disabled={settingDecision}
              onClick={() => onSetDecision("block")}
            >
              Denylist
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={settingDecision}
              onClick={() => onSetDecision("quarantine")}
            >
              Isolate
            </Button>
          </div>
        ) : (
          <div className="mt-3 flex flex-wrap items-center gap-2">
            {/* Isolated stays reversible/reviewable — Escalate turns a
                pending quarantine into a permanent denylist once
                review confirms it's bad. A denylisted artifact only
                ever offers Clear (undoing a mistaken call), since
                Block is already the permanent decision. See
                screens/governance.tsx, the tenant-wide version of
                this same pair of actions. Escalate always creates a
                real manual override, so it applies regardless of
                Source. */}
            {a.governance.decision === "quarantine" && (
              <Button
                variant="destructive"
                size="sm"
                disabled={settingDecision}
                onClick={onEscalate}
              >
                Escalate to denylist
              </Button>
            )}
            {/* Clear only makes sense when a real override row exists to
                clear — source "automated" means this decision came from
                enterprise/advisoryquarantine's own computed verdict
                (see the panel below), not a stored override, so there's
                nothing here for Clear to act on. See governanceStatus's
                doc. */}
            {a.governance.source === "manual" ? (
              <ConfirmDeleteDialog
                trigger={
                  <Button variant="outline" size="sm">
                    Clear override
                  </Button>
                }
                title="Clear governance override"
                description={`This allows ${a.name} v${a.version} to be served again.`}
                confirmLabel="Clear"
                pending={clearingOverride}
                onConfirm={onClearOverride}
              />
            ) : (
              <span className="text-xs text-text-muted">
                Automated decision — no manual override to clear.
              </span>
            )}
          </div>
        )}
      </EnterprisePanel>
    </div>
  );
}
