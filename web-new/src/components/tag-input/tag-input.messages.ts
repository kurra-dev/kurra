import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

export type TagInputMessages = {
  statusText: (count: number) => string;
  limitNotice: (max: number) => string;
  duplicate: (entry: string) => string;
  rejectedEntries: (entries: readonly string[]) => string;
  addedAnnouncement: (entry: string, count: number) => string;
  removedAnnouncement: (entry: string, count: number) => string;
  removeLabel: (entry: string) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useTagInputMessages(): TagInputMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      statusText: (count) =>
        t({
          id: "tag-input.status-text",
          message: plural(count, {
            0: "No entries yet. Press Enter or type a comma to add one, or paste a list.",
            one: "# entry. Press Enter or type a comma to add another, or paste a list.",
            other:
              "# entries. Press Enter or type a comma to add another, or paste a list.",
          }),
          comment:
            "Text under a list entry box: how many entries there are and how to add more. Read by screen readers as the description of the box.",
        }),
      limitNotice: (max) =>
        t({
          id: "tag-input.limit-notice",
          message: plural(max, {
            one: "The limit is # entry.",
            other: "The limit is # entries.",
          }),
          comment:
            "Shown when a list entry box is full, and when an entry can't be added because of the limit. The number is the most entries allowed.",
        }),
      duplicate: (entry) =>
        t({
          id: "tag-input.duplicate",
          message: `${{ entry }} is already in the list.`,
          comment:
            "Validation message when the typed entry is already in the list. The entry is what was typed, for example a host name.",
        }),
      rejectedEntries: (entries) =>
        t({
          id: "tag-input.rejected-entries",
          message: `Not added: ${{ entries: format.list(entries) }}. They stay in the input so you can edit them.`,
          comment:
            "Shown after pasting several entries when some can't be added. The entries are the ones that weren't added, as a list.",
        }),
      addedAnnouncement: (entry, count) =>
        t({
          id: "tag-input.added-announcement",
          message: `Added ${{ entry }}. ${plural(count, { one: "# entry", other: "# entries" })}.`,
          comment:
            "Announced to screen readers after an entry is added: the entry, then how many entries there are now.",
        }),
      removedAnnouncement: (entry, count) =>
        t({
          id: "tag-input.removed-announcement",
          message: `Removed ${{ entry }}. ${plural(count, { one: "# entry", other: "# entries" })}.`,
          comment:
            "Announced to screen readers after an entry is removed: the entry, then how many entries are left.",
        }),
      removeLabel: (entry) =>
        t({
          id: "tag-input.remove-label",
          message: `Remove ${{ entry }}`,
          comment:
            "Accessible name of the button that removes one entry from the list. Remove is a verb.",
        }),
    }),
    [t, format],
  );
}
