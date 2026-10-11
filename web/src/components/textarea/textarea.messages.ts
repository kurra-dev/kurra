import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

export type TextareaMessages = {
  characterCount: (count: number, limit: number) => string;
  limitReachedAnnouncement: string;
  overLimit: (excess: number) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useTextareaMessages(): TextareaMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      characterCount: (count, limit) =>
        t({
          id: "textarea.character-count",
          message: `${{ count: format.number(count) }} of ${plural(limit, { one: "# character", other: "# characters" })}`,
          comment:
            "Counter under a text box: characters typed so far, then the limit, for example 400 of 500 characters.",
        }),
      limitReachedAnnouncement: t({
        id: "textarea.limit-reached-announcement",
        message: "Character limit reached",
        comment:
          "Announced to screen readers when the text reaches its character limit.",
      }),
      overLimit: (excess) =>
        t({
          id: "textarea.over-limit",
          message: plural(excess, {
            one: "Shorten the text by # character.",
            other: "Shorten the text by # characters.",
          }),
          comment:
            "Validation message when the text is longer than the limit. The number is how many characters to remove.",
        }),
    }),
    [t, format],
  );
}
