import { VerdictPill } from "@/components/verdict-pill";

import { decisionLabel } from "./blocked-packages.messages";

/** A block is the blocked verdict, a quarantine the quarantined one. The gate has its own column, so no reason. */
export function BlockDecisionPill({ decision }: { decision: string }) {
  if (decision !== "block" && decision !== "quarantine")
    return <span className="text-fg-muted">{decisionLabel(decision)}</span>;
  return (
    <VerdictPill
      verdict={decision === "block" ? "blocked" : "quarantined"}
      reason=""
    />
  );
}
