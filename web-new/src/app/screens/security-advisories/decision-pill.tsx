import { VerdictPill } from "@/components/verdict-pill";

import type { AdvisoryDecision } from "../../lib/types-advisories";
import { advisoriesMessages as t } from "./advisories.messages";

/**
 * The decision of a row: the shared verdict pill, or plain "Not evaluated" (never a silent allow). A quarantine or
 * block always carries a reason (VerdictPill): the verdict's own when known, else `fallbackReason`.
 */
export function DecisionCell({
  decision,
  reasons,
  fallbackReason,
}: {
  decision: AdvisoryDecision | undefined;
  reasons?: readonly string[];
  fallbackReason: string;
}) {
  if (!decision) return <span className="text-fg-muted">{t.notEvaluated}</span>;
  if (decision === "allow") return <VerdictPill verdict="allowed" />;
  const reason =
    reasons && reasons.length > 0 ? reasons.join("; ") : fallbackReason;
  return (
    <VerdictPill
      verdict={decision === "block" ? "blocked" : "quarantined"}
      reason={reason}
    />
  );
}
