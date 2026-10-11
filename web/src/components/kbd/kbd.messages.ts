import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

// Key names are words, never glyphs. The separators are real text so a `reference` chord reads
// "Control plus K" to a screen reader.
export type KbdMessages = {
  modCtrl: string;
  modCmd: string;
  modShift: string;
  keyEnter: string;
  keyEsc: string;
  keyTab: string;
  keySpace: string;
  arrowUp: string;
  arrowDown: string;
  arrowLeft: string;
  arrowRight: string;
  chordSeparator: string;
  sequenceSeparator: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useKbdMessages(): KbdMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      modCtrl: t({
        id: "kbd.mod-ctrl",
        message: "Ctrl",
        comment:
          "Label printed on the Control key, shown in a keyboard shortcut. Use the abbreviation found on keyboards in the language.",
      }),
      modCmd: t({
        id: "kbd.mod-cmd",
        message: "Cmd",
        comment:
          "Label printed on the Command key of Apple keyboards, shown in a keyboard shortcut.",
      }),
      modShift: t({
        id: "kbd.mod-shift",
        message: "Shift",
        comment:
          "Label printed on the Shift key, shown in a keyboard shortcut.",
      }),
      keyEnter: t({
        id: "kbd.key-enter",
        message: "Enter",
        comment:
          "Label printed on the Enter key, shown in a keyboard shortcut.",
      }),
      keyEsc: t({
        id: "kbd.key-esc",
        message: "Esc",
        comment:
          "Label printed on the Escape key, shown in a keyboard shortcut.",
      }),
      keyTab: t({
        id: "kbd.key-tab",
        message: "Tab",
        comment: "Label printed on the Tab key, shown in a keyboard shortcut.",
      }),
      keySpace: t({
        id: "kbd.key-space",
        message: "Space",
        comment: "Label for the space bar, shown in a keyboard shortcut.",
      }),
      arrowUp: t({
        id: "kbd.arrow-up",
        message: "Up arrow",
        comment:
          "Screen reader name of the up arrow key, shown as an icon in a keyboard shortcut.",
      }),
      arrowDown: t({
        id: "kbd.arrow-down",
        message: "Down arrow",
        comment:
          "Screen reader name of the down arrow key, shown as an icon in a keyboard shortcut.",
      }),
      arrowLeft: t({
        id: "kbd.arrow-left",
        message: "Left arrow",
        comment:
          "Screen reader name of the left arrow key, shown as an icon in a keyboard shortcut. This is the key, not a direction in the layout.",
      }),
      arrowRight: t({
        id: "kbd.arrow-right",
        message: "Right arrow",
        comment:
          "Screen reader name of the right arrow key, shown as an icon in a keyboard shortcut. This is the key, not a direction in the layout.",
      }),
      chordSeparator: t({
        id: "kbd.chord-separator",
        message: "+",
        comment:
          "Joins keys pressed together in a keyboard shortcut, for example Ctrl+K. Read aloud as plus.",
      }),
      sequenceSeparator: t({
        id: "kbd.sequence-separator",
        message: "then",
        comment:
          "Joins keys pressed one after another in a keyboard shortcut, for example G then R.",
      }),
    }),
    [t],
  );
}
