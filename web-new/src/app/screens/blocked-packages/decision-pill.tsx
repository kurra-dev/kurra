import { VerdictPill } from "@/components/verdict-pill";

import { decisionLabel, gateLabel } from "./blocked-packages.messages";

/** A block is the blocked verdict, a quarantine the quarantined one; the reason beside it is the gate's name. */
export function BlockDecisionPill({
  decision,
  gate,
}: {
  decision: string;
  gate: string;
}) {
  if (decision !== "block" && decision !== "quarantine")
    return <span className="text-fg-muted">{decisionLabel(decision)}</span>;
  return (
    <VerdictPill
      verdict={decision === "block" ? "blocked" : "quarantined"}
      reason={gateLabel(gate)}
    />
  );
}
