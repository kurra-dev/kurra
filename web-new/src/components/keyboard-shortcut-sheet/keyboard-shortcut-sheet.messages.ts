// Default English copy (CC-36). Descriptions of shortcuts belong to the owning entries, not here.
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

export const keyboardShortcutSheetMessages: KeyboardShortcutSheetMessages = {
  title: "Keyboard shortcuts",
  closeLabel: "Close",
  groupNavigation: "Navigation",
  groupListsAndTables: "Lists and tables",
  groupGeneral: "General",
  otherPages: "Shortcuts on other pages",
  sequenceJoiner: "then",
  combinationJoiner: "+",
  requires: (permission) => `Requires ${permission}`,
  platformNote: "Cmd on Mac, Ctrl elsewhere",
  modifierApple: "Cmd",
  modifierOther: "Ctrl",
  enterKey: "Enter",
  escapeKey: "Esc",
};
