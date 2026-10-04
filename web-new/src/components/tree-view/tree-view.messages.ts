import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { defaultVerdictMessages } from "@/components/verdict-pill";
import { pluralRules, useFormat } from "@/lib/i18n";

import type { TreeMessages, TreeTrailing, TreeUnit } from "./tree-view.types";

const rules = pluralRules();

/** The caller's unit word for a count, chosen by the active locale's plural rules. */
export const pluralUnit = (count: number, unit: TreeUnit) =>
  rules.select(count) === "one" ? unit.one : unit.other;

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useTreeMessages(): TreeMessages {
  const { t, i18n } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      // The name and version are data (a package and its version), so they join with a space, not a message.
      itemLabel: ({ label, version, trailing }) =>
        format.list(
          [version ? `${label} ${version}` : label, trailing].filter(
            (part): part is string => Boolean(part),
          ),
          { type: "unit" },
        ),
      countText: (count, unit) =>
        i18n._({
          id: "tree-view.count-text",
          message: "{count, number} {unit}",
          comment:
            "Number of children of a tree item with the name of what they are, for example 3 tenants. The unit placeholder is already in the right plural form.",
          values: { count, unit: pluralUnit(count, unit) },
        }),
      depthMarker: (level) =>
        t({
          id: "tree-view.depth-marker",
          message: `L${{ level }}`,
          comment:
            "Short marker that shows how deep a tree item is nested, for example L7 for level 7. Decorative, hidden from screen readers.",
        }),
      retryLabel: t({
        id: "tree-view.retry-label",
        message: "Try again",
        comment: "Button that repeats loading the children of a tree item.",
      }),
    }),
    [t, i18n, format],
  );
}

/** The trailing item as text, for the item's accessible name. */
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
