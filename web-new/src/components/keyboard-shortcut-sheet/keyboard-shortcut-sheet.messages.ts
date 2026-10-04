import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

// Descriptions of shortcuts belong to the owning entries, not here.
export type KeyboardShortcutSheetMessages = {
  title: string;
  closeLabel: string;
  groupNavigation: string;
  groupListsAndTables: string;
  groupGeneral: string;
  otherPages: string;
  sequenceJoiner: string;
  combinationJoiner: string;
  requires: (permission: string) => string;
  platformNote: string;
  modifierApple: string;
  modifierOther: string;
  enterKey: string;
  escapeKey: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useKeyboardShortcutSheetMessages(): KeyboardShortcutSheetMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      title: t({
        id: "keyboard-shortcut-sheet.title",
        message: "Keyboard shortcuts",
        comment:
          "Title of the dialog that lists the keys the console responds to.",
      }),
      closeLabel: t({
        id: "keyboard-shortcut-sheet.close-label",
        message: "Close keyboard shortcuts",
        comment:
          "Accessible name of the button that closes the keyboard shortcuts dialog.",
      }),
      groupNavigation: t({
        id: "keyboard-shortcut-sheet.group-navigation",
        message: "Navigation",
        comment: "Heading of the shortcuts that move between pages.",
      }),
      groupListsAndTables: t({
        id: "keyboard-shortcut-sheet.group-lists-and-tables",
        message: "Lists and tables",
        comment: "Heading of the shortcuts that move through rows.",
      }),
      groupGeneral: t({
        id: "keyboard-shortcut-sheet.group-general",
        message: "General",
        comment:
          "Heading of the shortcuts that work on every page, such as help and closing.",
      }),
      otherPages: t({
        id: "keyboard-shortcut-sheet.other-pages",
        message: "Shortcuts on other pages",
        comment:
          "Label of the button that shows the shortcuts that only work on a page other than the current one.",
      }),
      sequenceJoiner: t({
        id: "keyboard-shortcut-sheet.sequence-joiner",
        message: "then",
        comment:
          "Word between two keys that are pressed one after the other, for example G then R.",
      }),
      combinationJoiner: t({
        id: "keyboard-shortcut-sheet.combination-joiner",
        message: "+",
        comment:
          "Symbol between keys that are held together, for example Ctrl + K. Screen readers say plus.",
      }),
      requires: (permission) =>
        t({
          id: "keyboard-shortcut-sheet.requires",
          message: `Needs the ${{ permission }} permission.`,
          comment:
            "Shown under a shortcut the person can't use. The permission key, for example governance:write, is shown as written in the API.",
        }),
      platformNote: t({
        id: "keyboard-shortcut-sheet.platform-note",
        message: "Use Cmd on a Mac and Ctrl on other computers.",
        comment:
          "Note shown when the console can't tell which kind of computer the person uses. Cmd and Ctrl are key names.",
      }),
      modifierApple: t({
        id: "keyboard-shortcut-sheet.modifier-apple",
        message: "Cmd",
        comment: "Key cap text of the Command key on a Mac.",
      }),
      modifierOther: t({
        id: "keyboard-shortcut-sheet.modifier-other",
        message: "Ctrl",
        comment: "Key cap text of the Control key.",
      }),
      enterKey: t({
        id: "keyboard-shortcut-sheet.enter-key",
        message: "Enter",
        comment: "Key cap text of the Enter key.",
      }),
      escapeKey: t({
        id: "keyboard-shortcut-sheet.escape-key",
        message: "Esc",
        comment: "Key cap text of the Escape key.",
      }),
    }),
    [t],
  );
}
