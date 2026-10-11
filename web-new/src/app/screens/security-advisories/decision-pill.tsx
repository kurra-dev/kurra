import { VerdictPill } from "@/components/verdict-pill";

import { useAdvisoriesMessages } from "./advisories.messages";

/**
 * The decision of a row: the shared verdict pill, or plain "Not evaluated" (never a silent allow). The pill carries
 * no reason: the reasons are listed in the row's detail drawer.
 */
export function DecisionCell({
  decision,
}: {
  /** "allow" or "block"; absent when the row was not evaluated. */
  decision: string | undefined;
}) {
  const t = useAdvisoriesMessages();
  if (!decision) return <span className="text-fg-muted">{t.notEvaluated}</span>;
  if (decision === "allow") return <VerdictPill verdict="allowed" />;
  return <VerdictPill verdict="blocked" />;
}
