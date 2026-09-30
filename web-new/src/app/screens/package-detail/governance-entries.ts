import type { GovernanceStatus } from "../../lib/types-package-detail";
import { packageDetailMessages as t } from "./package-detail.messages";

export type GovernanceAction = "block" | "quarantine" | "escalate" | "clear";

export interface GovernanceEntry {
  action: GovernanceAction;
  label: string;
  danger?: boolean;
  /** Registry glyph: a distinct one per action (pause = hold, stop = block, triangle = escalate, undo = clear). */
  icon: "attention" | "octagon-stop" | "warning" | "undo";
}

/** The Actions-menu entries the current verdict allows. Automated decisions have nothing to clear. */
export function governanceEntries(
  g: GovernanceStatus,
  noun: string,
): GovernanceEntry[] {
  if (g.decision === "allow") {
    return [
      {
        action: "quarantine",
        label: t.quarantineMenu(noun),
        icon: "attention",
      },
      {
        action: "block",
        label: t.blockMenu(noun),
        danger: true,
        icon: "octagon-stop",
      },
    ];
  }
  const entries: GovernanceEntry[] = [];
  if (g.decision === "quarantine")
    entries.push({
      action: "escalate",
      label: t.govEscalate,
      danger: true,
      icon: "warning",
    });
  if (g.source === "manual")
    entries.push({ action: "clear", label: t.govClear, icon: "undo" });
  return entries;
}
