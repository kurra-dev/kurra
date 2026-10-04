import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type AffixInputMessages = {
  copyNoun: string;
};

/** Default copy in the active locale. */
export function useAffixInputMessages(): AffixInputMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      // Fallback noun for the Copy button when the consumer gives neither `copyNoun` nor `aria-label`.
      copyNoun: t({
        id: "affix-input.copy-noun",
        message: "value",
        comment:
          "Lowercase noun that completes the accessible name of the copy button, for example Copy value. Used when the field has no name of its own.",
      }),
    }),
    [t],
  );
}
