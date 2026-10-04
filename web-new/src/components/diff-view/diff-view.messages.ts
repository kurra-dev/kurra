import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

export type DiffViewMessages = {
  splitLabel: string;
  unifiedLabel: string;
  viewLabel: string;
  showUnchanged: (count: number) => string;
  addedPrefix: string;
  removedPrefix: string;
  diffstat: (added: number, removed: number) => string;
  noDifferences: (oldLabel: string, newLabel: string) => string;
  inheritedLabel: string;
  overrideLabel: string;
  retryLabel: string;
  oldFallback: string;
  newFallback: string;
  loadingLabel: string;
  changeUpdated: (from: string, to: string) => string;
  changeAdded: (to: string) => string;
  changeRemoved: (from: string) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useDiffViewMessages(): DiffViewMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      splitLabel: t({
        id: "diff-view.split",
        message: "Split",
        comment:
          "Option that shows the old and new text side by side. Split is an adjective.",
      }),
      unifiedLabel: t({
        id: "diff-view.unified",
        message: "Unified",
        comment:
          "Option that shows the old and new text in one column. Unified is an adjective.",
      }),
      viewLabel: t({
        id: "diff-view.view",
        message: "Diff view",
        comment:
          "Accessible name of the control that switches between the split and unified layouts of a comparison of two versions.",
      }),
      showUnchanged: (count) =>
        t({
          id: "diff-view.show-unchanged",
          message: plural(count, {
            one: "Show # unchanged line",
            other: "Show # unchanged lines",
          }),
          comment:
            "Button that expands a collapsed run of lines that didn't change, for example Show 20 unchanged lines.",
        }),
      addedPrefix: t({
        id: "diff-view.added",
        message: "Added",
        comment:
          "Screen reader text before a line that was added. Added is past tense.",
      }),
      removedPrefix: t({
        id: "diff-view.removed",
        message: "Removed",
        comment:
          "Screen reader text before a line that was removed. Removed is past tense.",
      }),
      diffstat: (added, removed) =>
        t({
          id: "diff-view.diffstat",
          message: `+${{ added: format.number(added) }} -${{ removed: format.number(removed) }}`,
          comment:
            "Count of added and removed lines, for example +12 -4. The plus and minus signs are the usual diff notation.",
        }),
      noDifferences: (oldLabel, newLabel) =>
        t({
          id: "diff-view.no-differences",
          message: `No differences between ${{ oldLabel }} and ${{ newLabel }}`,
          comment:
            "Shown when two versions are identical. Each label is a version name or the fallback text for an unnamed side.",
        }),
      inheritedLabel: t({
        id: "diff-view.inherited",
        message: "Inherited from organization",
        comment:
          "Heading of the side of a comparison that holds the value a tenant gets from its organization.",
      }),
      overrideLabel: t({
        id: "diff-view.override",
        message: "Set for tenant",
        comment:
          "Heading of the side of a comparison that holds the value set for one tenant instead of the inherited one.",
      }),
      retryLabel: t({
        id: "diff-view.retry",
        message: "Try again",
        comment: "Button that repeats a comparison that failed to load.",
      }),
      oldFallback: t({
        id: "diff-view.old-fallback",
        message: "the old version",
        comment:
          "Names the old side of a comparison when it has no label. Fits into No differences between the old version and the new version.",
      }),
      newFallback: t({
        id: "diff-view.new-fallback",
        message: "the new version",
        comment:
          "Names the new side of a comparison when it has no label. Fits into No differences between the old version and the new version.",
      }),
      loadingLabel: t({
        id: "diff-view.loading",
        message: "Loading diff",
        comment: "Screen reader text while a comparison of two versions loads.",
      }),
      changeUpdated: (from, to) =>
        t({
          id: "diff-view.change-updated",
          message: `${{ from }} to ${{ to }}`,
          comment:
            "A value that changed, for example 4.17.21 to 4.17.22. Both are versions or values.",
        }),
      changeAdded: (to) =>
        t({
          id: "diff-view.change-added",
          message: `added, ${{ to }}`,
          comment:
            "A value that was added, for example added, 4.17.22. Lowercase because it follows the item's name.",
        }),
      changeRemoved: (from) =>
        t({
          id: "diff-view.change-removed",
          message: `removed, ${{ from }}`,
          comment:
            "A value that was removed, for example removed, 4.17.21. Lowercase because it follows the item's name.",
        }),
    }),
    [t, format],
  );
}
