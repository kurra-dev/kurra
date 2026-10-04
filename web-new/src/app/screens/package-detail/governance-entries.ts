import type { GovernanceStatus } from "../../lib/types-package-detail";
import type {
  DecisionScope,
  PackageDetailMessages,
} from "./package-detail.messages";

export type GovernanceAction = "block" | "quarantine" | "escalate" | "clear";

export interface GovernanceEntry {
  action: GovernanceAction;
  label: string;
  danger?: boolean;
  /** Registry glyph: a distinct one per action (pause = hold, stop = block, triangle = escalate, undo = clear). */
  icon: "attention" | "octagon-stop" | "warning" | "undo";
}

/** The chip on the decision row: only a stored manual decision or an automatic decision earns one, never the default. */
export function governanceKind(
  source: GovernanceStatus["source"],
  t: Pick<PackageDetailMessages, "kindManual" | "kindAutomatic">,
): string | undefined {
  if (source === "manual") return t.kindManual;
  if (source === "automated") return t.kindAutomatic;
  return undefined;
}

/** The Actions-menu entries the current decision allows. Automatic decisions have nothing to clear. */
export function governanceEntries(
  g: GovernanceStatus,
  scope: DecisionScope,
  t: Pick<PackageDetailMessages, "quarantineMenu" | "blockMenu" | "clearMenu">,
): GovernanceEntry[] {
  if (g.decision === "allow") {
    return [
      {
        action: "quarantine",
        label: t.quarantineMenu(scope),
        icon: "attention",
      },
      {
        action: "block",
        label: t.blockMenu(scope),
        danger: true,
        icon: "octagon-stop",
      },
    ];
  }
  const entries: GovernanceEntry[] = [];
  if (g.decision === "quarantine")
    entries.push({
      action: "escalate",
      label: t.blockMenu(scope),
      danger: true,
      icon: "warning",
    });
  if (g.source === "manual")
    entries.push({ action: "clear", label: t.clearMenu, icon: "undo" });
  return entries;
}
