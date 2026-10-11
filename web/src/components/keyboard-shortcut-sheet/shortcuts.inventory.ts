import { i18n } from "@lingui/core";
import { msg } from "@lingui/core/macro";

import { defineShortcut } from "./shortcuts";

// The default inventory (contract section 8). Owners keep their own entries; this is the shared catalog.
// `external` rows are listed but bound elsewhere: the palette owns its chord, toast owns F8, overlay-stack owns Esc.
// Each description is a getter, so it reads in the active locale whenever the sheet builds its rows.
const single = (key: string) => ({ shape: "single" as const, key });
const seq = (a: string, b: string) => ({
  shape: "sequence" as const,
  keys: [a, b] as const,
});

export const GOVERNANCE_PAGE = "governance";

export const defaultShortcuts = [
  defineShortcut({
    id: "palette-open",
    scope: "global",
    group: "navigation",
    binding: { shape: "chord", mod: true, key: "k" },
    effect: "toggle",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.palette-open",
          message: "Open the command palette",
          comment: "Description of the Ctrl K or Command K shortcut.",
        }),
      );
    },
    external: true,
  }),
  defineShortcut({
    id: "focus-search",
    scope: "global",
    group: "navigation",
    binding: single("/"),
    effect: "focus",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.focus-search",
          message: "Focus the search field",
          comment:
            "Description of the slash shortcut. It moves keyboard focus to the search field of the page, or opens the Search page when the page has none.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "go-registry",
    scope: "global",
    group: "navigation",
    binding: seq("g", "r"),
    effect: "navigate",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.go-registry",
          message: "Go to Registry",
          comment:
            "Description of the G then R shortcut. Registry is the name of a menu section.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "go-access",
    scope: "global",
    group: "navigation",
    binding: seq("g", "a"),
    effect: "navigate",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.go-access",
          message: "Go to Access",
          comment:
            "Description of the G then A shortcut. Access is the name of a menu section.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "go-compliance",
    scope: "global",
    group: "navigation",
    binding: seq("g", "c"),
    effect: "navigate",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.go-compliance",
          message: "Go to Compliance",
          comment:
            "Description of the G then C shortcut. Compliance is the name of a menu section.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "go-organization",
    scope: "global",
    group: "navigation",
    binding: seq("g", "o"),
    effect: "navigate",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.go-organization",
          message: "Go to Organization",
          comment:
            "Description of the G then O shortcut. Organization is the name of a menu section.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "go-search",
    scope: "global",
    group: "navigation",
    binding: seq("g", "s"),
    effect: "navigate",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.go-search",
          message: "Go to Search",
          comment:
            "Description of the G then S shortcut. Search is the name of a page.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "toggle-menu",
    scope: "global",
    group: "navigation",
    binding: single("["),
    effect: "toggle",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.toggle-menu",
          message: "Collapse or expand the menu",
          comment:
            "Description of the left square bracket shortcut. The menu is the side navigation.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "governance-next-row",
    scope: { page: GOVERNANCE_PAGE },
    group: "lists-and-tables",
    binding: single("j"),
    effect: "focus",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.next-row",
          message: "Next row",
          comment:
            "Description of the J shortcut. Moves focus to the next row of a list.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "governance-previous-row",
    scope: { page: GOVERNANCE_PAGE },
    group: "lists-and-tables",
    binding: single("k"),
    effect: "focus",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.previous-row",
          message: "Previous row",
          comment:
            "Description of the K shortcut. Moves focus to the previous row of a list.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "governance-approve",
    scope: { page: GOVERNANCE_PAGE },
    group: "page",
    binding: single("a"),
    effect: "stage",
    requires: "governance:write",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.choose-allow",
          message: "Choose Allow, then move to the reason",
          comment:
            "Description of the A shortcut on the Governance page. Allow is a decision a person sets on a package.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "governance-block",
    scope: { page: GOVERNANCE_PAGE },
    group: "page",
    binding: single("b"),
    effect: "stage",
    requires: "governance:write",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.choose-block",
          message: "Choose Block, then move to the reason",
          comment:
            "Description of the B shortcut on the Governance page. Block is a decision a person sets on a package.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "governance-submit",
    scope: { page: GOVERNANCE_PAGE },
    group: "page",
    binding: { shape: "chord", mod: true, key: "Enter" },
    effect: "submit",
    requires: "governance:write",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.submit-decision",
          message: "Set the chosen decision",
          comment:
            "Description of the Ctrl Enter shortcut on the Governance page. Saves the decision the person chose.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "governance-undo",
    scope: { page: GOVERNANCE_PAGE },
    group: "page",
    binding: single("z"),
    effect: "undo",
    requires: "governance:write",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.undo-decision",
          message: "Undo the last decision",
          comment:
            "Description of the Z shortcut on the Governance page. Reverses the decision just set.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "toggle-shortcut-sheet",
    scope: "global",
    group: "general",
    binding: single("?"),
    effect: "help",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.toggle-sheet",
          message: "Show or hide keyboard shortcuts",
          comment: "Description of the question mark shortcut.",
        }),
      );
    },
  }),
  defineShortcut({
    id: "close-overlay",
    scope: "global",
    group: "general",
    // eslint-disable-next-line lingui/no-unlocalized-strings -- KeyboardEvent.key value, not text
    binding: single("Escape"),
    effect: "toggle",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.close-overlay",
          message: "Close the open dialog, menu or drawer",
          comment:
            "Description of the Escape shortcut. Closes whichever layer is open on top of the page.",
        }),
      );
    },
    external: true,
  }),
  defineShortcut({
    id: "focus-notifications",
    scope: "global",
    group: "general",
    binding: single("F8"),
    effect: "focus",
    get description() {
      return i18n._(
        msg({
          id: "keyboard-shortcut-sheet.shortcut.focus-notifications",
          message: "Move focus to notifications",
          comment:
            "Description of the F8 shortcut. Notifications are the short messages that appear after an action.",
        }),
      );
    },
    external: true,
  }),
];

export const defaultPageLabels: Readonly<Record<string, string>> = {
  get [GOVERNANCE_PAGE]() {
    return i18n._(
      msg({
        id: "keyboard-shortcut-sheet.page-governance",
        message: "Governance",
        comment:
          "Heading above the shortcuts that only work on the Governance page.",
      }),
    );
  },
};
