import type { GovernanceStatus } from "../../lib/types-package-detail";
import { packageDetailMessages as t } from "./package-detail.messages";

export type GovernanceAction = "block" | "quarantine" | "escalate" | "clear";

export interface GovernanceEntry {
  action: GovernanceAction;
  label: string;
  danger?: boolean;
}

/** The Actions-menu entries the current verdict allows. Automated decisions have nothing to clear. */
export function governanceEntries(
  g: GovernanceStatus,
  noun: string,
): GovernanceEntry[] {
  if (g.decision === "allow") {
    return [
      { action: "quarantine", label: t.quarantineMenu(noun) },
      { action: "block", label: t.blockMenu(noun), danger: true },
    ];
  }
  const entries: GovernanceEntry[] = [];
  if (g.decision === "quarantine")
    entries.push({ action: "escalate", label: t.govEscalate, danger: true });
  if (g.source === "manual")
    entries.push({ action: "clear", label: t.govClear });
  return entries;
}
