import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import type { CopyControlMessages } from "./copy-control.types";

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useCopyControlMessages(): CopyControlMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      copyLabel: (noun) =>
        t({
          id: "copy-control.copy-label",
          message: `Copy ${{ noun }}`,
          comment:
            "Accessible name and tooltip of a button that copies a value to the clipboard. The placeholder names the value in lowercase, for example Copy digest or Copy token.",
        }),
      copyShort: t({
        id: "copy-control.copy-short",
        message: "Copy",
        comment:
          "Visible label of a button that copies a value to the clipboard, when the button has room for a label.",
      }),
      copiedLabel: t({
        id: "copy-control.copied-label",
        message: "Copied",
        comment:
          "Shown for a moment on a copy button, and in its tooltip, after the value reached the clipboard.",
      }),
      copiedAnnouncement: (noun) =>
        t({
          id: "copy-control.copied-announcement",
          message: `Copied ${{ noun }}`,
          comment:
            "Announced to screen readers after a value was copied. The placeholder names the value in lowercase, for example Copied digest.",
        }),
      failedAnnouncement: (noun) =>
        t({
          id: "copy-control.failed-announcement",
          message: `Couldn't copy ${{ noun }}`,
          comment:
            "Announced to screen readers when copying failed. The placeholder names the value in lowercase, for example Couldn't copy digest.",
        }),
      failedText: (shortcut) =>
        t({
          id: "copy-control.failed-text",
          message: `Couldn't copy. Select the value and press ${{ shortcut }}.`,
          comment:
            "Shown next to a copy button when copying failed. The placeholder is the keyboard shortcut for copy, for example Ctrl+C.",
        }),
      shortcutApple: t({
        id: "copy-control.shortcut-apple",
        message: "Cmd+C",
        comment:
          "The keyboard shortcut for copy on Apple computers, written the way keys are labeled on the keyboard. Inserted into the message that tells the reader to copy by hand.",
      }),
      shortcutOther: t({
        id: "copy-control.shortcut-other",
        message: "Ctrl+C",
        comment:
          "The keyboard shortcut for copy on Windows and Linux computers, written the way keys are labeled on the keyboard. Inserted into the message that tells the reader to copy by hand.",
      }),
    }),
    [t],
  );
}
