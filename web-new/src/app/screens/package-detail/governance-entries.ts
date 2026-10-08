import type { GovernanceStatus } from "../../lib/types-package-detail";
import type {
  DecisionScope,
  PackageDetailMessages,
} from "./package-detail.messages";

export type GovernanceAction = "block" | "exception" | "clear";

export interface GovernanceEntry {
  action: GovernanceAction;
  label: string;
  danger?: boolean;
  /** Registry glyph: a distinct one per action (stop = block, plus = exception, undo = clear). */
  icon: "octagon-stop" | "plus" | "undo";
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

/**
 * The Actions-menu entries the current decision allows: Block on an allowed package, Add exception on an automatic
 * block, Clear on a manual one. A manual decision is cleared rather than excepted.
 */
export function governanceEntries(
  g: GovernanceStatus,
  scope: DecisionScope,
  t: Pick<PackageDetailMessages, "blockMenu" | "exceptionMenu" | "clearMenu">,
): GovernanceEntry[] {
  if (g.decision === "allow") {
    return [
      {
        action: "block",
        label: t.blockMenu(scope),
        danger: true,
        icon: "octagon-stop",
      },
    ];
  }
  const entries: GovernanceEntry[] = [];
  if (g.source === "manual")
    entries.push({ action: "clear", label: t.clearMenu, icon: "undo" });
  else
    entries.push({
      action: "exception",
      label: t.exceptionMenu,
      icon: "plus",
    });
  return entries;
}
