import { defaultVerdictMessages } from "@/components/verdict-pill";
import { pluralRules } from "@/lib/i18n";

import type { TreeMessages, TreeTrailing, TreeUnit } from "./tree-view.types";

const rules = pluralRules();

/** The unit word for a count: "tenant" for 1, "tenants" otherwise (G-45). */
export const pluralUnit = (count: number, unit: TreeUnit) =>
  rules.select(count) === "one" ? unit.one : unit.other;

export const treeMessages: TreeMessages = {
  itemLabel: ({ label, version, trailing }) =>
    [version ? `${label} ${version}` : label, trailing]
      .filter(Boolean)
      .join(", "),
  countText: (count, unit) => `${count} ${pluralUnit(count, unit)}`,
  depthMarker: (level) => `L${level}`,
  retryLabel: "Retry",
};

/** The trailing item as text, for the item's accessible name (TRE-02). */
export function trailingText(
  trailing: TreeTrailing | undefined,
  m: TreeMessages,
): string | undefined {
  if (!trailing) return undefined;
  if (trailing.kind === "verdict") {
    return defaultVerdictMessages.labels[trailing.verdict];
  }
  return m.countText(trailing.count, trailing.unit);
}
