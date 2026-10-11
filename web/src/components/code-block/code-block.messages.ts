import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import type { CodeBlockMessages } from "./code-block.types";

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useCodeBlockMessages(): CodeBlockMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      copyLabel: (label) =>
        t({
          id: "code-block.copy",
          message: `Copy ${{ label }}`,
          comment:
            "Accessible name of the button that copies a code block. Copy is a verb. The label is the block's name, often a file name such as .npmrc.",
        }),
      regionLabel: (label) =>
        t({
          id: "code-block.region",
          message: `${{ label }}, code`,
          comment:
            "Accessible name of the scrollable region that holds the code. The label is the block's name, often a file name such as .npmrc.",
        }),
      wrapLabel: t({
        id: "code-block.wrap",
        message: "Wrap lines",
        comment:
          "Toggle that wraps long lines of code instead of scrolling sideways. Wrap is a verb.",
      }),
      wrapShort: t({
        id: "code-block.wrap-short",
        message: "Wrap",
        comment:
          "Short visible label of the wrap lines toggle in a narrow header. Wrap is a verb.",
      }),
      moreActionsLabel: t({
        id: "code-block.more-actions",
        message: "More actions",
        comment:
          "Accessible name of the menu button that holds the code block's extra actions.",
      }),
      retryLabel: t({
        id: "code-block.retry",
        message: "Try again",
        comment: "Button that repeats a code block load that failed.",
      }),
    }),
    [t],
  );
}

/** Keeps the loading header at the height of its text line. */
export const NBSP = " ";
