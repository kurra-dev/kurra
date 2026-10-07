import { VerdictPill } from "@/components/verdict-pill";

import type { AdvisoryDecision } from "../../lib/types-advisories";
import { useAdvisoriesMessages } from "./advisories.messages";

/**
 * The decision of a row: the shared verdict pill, or plain "Not evaluated" (never a silent allow). A quarantine or
 * block carries a reason (VerdictPill): the verdict's own when known, else `fallbackReason`. `compact` drops the
 * reason where the row already shows it, such as the table beside its severity column.
 */
export function DecisionCell({
  decision,
  reasons,
  fallbackReason,
  compact = false,
}: {
  decision: AdvisoryDecision | undefined;
  reasons?: readonly string[];
  fallbackReason: string;
  compact?: boolean;
}) {
  const t = useAdvisoriesMessages();
  if (!decision) return <span className="text-fg-muted">{t.notEvaluated}</span>;
  if (decision === "allow") return <VerdictPill verdict="allowed" />;
  const reason = compact
    ? ""
    : reasons && reasons.length > 0
      ? t.reasonList(reasons)
      : fallbackReason;
  return (
    <VerdictPill
      verdict={decision === "block" ? "blocked" : "quarantined"}
      reason={reason}
    />
  );
}
