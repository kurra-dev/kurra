import { defineShortcut } from "./shortcuts";

// The default inventory (contract section 8). Owners keep their own entries; this is the shared catalog.
// `external` rows are listed but bound elsewhere: the palette owns its chord, toast owns F8, overlay-stack owns Esc.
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
    description: "Open the command palette",
    external: true,
  }),
  defineShortcut({
    id: "focus-search",
    scope: "global",
    group: "navigation",
    binding: single("/"),
    effect: "focus",
    description: "Focus Search",
  }),
  defineShortcut({
    id: "go-registry",
    scope: "global",
    group: "navigation",
    binding: seq("g", "r"),
    effect: "navigate",
    description: "Go to Registry",
  }),
  defineShortcut({
    id: "go-access",
    scope: "global",
    group: "navigation",
    binding: seq("g", "a"),
    effect: "navigate",
    description: "Go to Access",
  }),
  defineShortcut({
    id: "go-compliance",
    scope: "global",
    group: "navigation",
    binding: seq("g", "c"),
    effect: "navigate",
    description: "Go to Compliance",
  }),
  defineShortcut({
    id: "go-organization",
    scope: "global",
    group: "navigation",
    binding: seq("g", "o"),
    effect: "navigate",
    description: "Go to Organization",
  }),
  defineShortcut({
    id: "go-search",
    scope: "global",
    group: "navigation",
    binding: seq("g", "s"),
    effect: "navigate",
    description: "Go to Search",
  }),
  defineShortcut({
    id: "toggle-menu",
    scope: "global",
    group: "navigation",
    binding: single("["),
    effect: "toggle",
    description: "Collapse or expand the menu",
  }),
  defineShortcut({
    id: "governance-next-row",
    scope: { page: GOVERNANCE_PAGE },
    group: "lists-and-tables",
    binding: single("j"),
    effect: "focus",
    description: "Next row",
  }),
  defineShortcut({
    id: "governance-previous-row",
    scope: { page: GOVERNANCE_PAGE },
    group: "lists-and-tables",
    binding: single("k"),
    effect: "focus",
    description: "Previous row",
  }),
  defineShortcut({
    id: "governance-approve",
    scope: { page: GOVERNANCE_PAGE },
    group: "page",
    binding: single("a"),
    effect: "stage",
    requires: "governance:write",
    description: "Choose Approve, move to the reason",
  }),
  defineShortcut({
    id: "governance-block",
    scope: { page: GOVERNANCE_PAGE },
    group: "page",
    binding: single("b"),
    effect: "stage",
    requires: "governance:write",
    description: "Choose Block, move to the reason",
  }),
  defineShortcut({
    id: "governance-submit",
    scope: { page: GOVERNANCE_PAGE },
    group: "page",
    binding: { shape: "chord", mod: true, key: "Enter" },
    effect: "submit",
    requires: "governance:write",
    description: "Submit the chosen decision",
  }),
  defineShortcut({
    id: "governance-undo",
    scope: { page: GOVERNANCE_PAGE },
    group: "page",
    binding: single("z"),
    effect: "undo",
    requires: "governance:write",
    description: "Undo the last decision",
  }),
  defineShortcut({
    id: "toggle-shortcut-sheet",
    scope: "global",
    group: "general",
    binding: single("?"),
    effect: "help",
    description: "Show or hide this sheet",
  }),
  defineShortcut({
    id: "close-overlay",
    scope: "global",
    group: "general",
    binding: single("Escape"),
    effect: "toggle",
    description: "Close the open overlay",
    external: true,
  }),
  defineShortcut({
    id: "focus-notifications",
    scope: "global",
    group: "general",
    binding: single("F8"),
    effect: "focus",
    description: "Move focus to notifications",
    external: true,
  }),
];

export const defaultPageLabels: Readonly<Record<string, string>> = {
  [GOVERNANCE_PAGE]: "Governance review",
};
