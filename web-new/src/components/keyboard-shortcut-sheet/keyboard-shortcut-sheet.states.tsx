import { useEffect, useRef, useState, type ReactNode } from "react";

import { DialogSurface } from "@/components/dialog";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Kbd } from "@/components/kbd";
import { TextInput } from "@/components/text-input";
import { suppressTooltipFocus } from "@/components/tooltip";
import { defineStates } from "@/gallery/types";

import { KeyboardShortcutSheet } from "./keyboard-shortcut-sheet";
import { KeyboardShortcutSheetPanel } from "./keyboard-shortcut-sheet-panel";
import { useKeyboardShortcutSheetMessages } from "./keyboard-shortcut-sheet.messages";
import { useShortcut } from "./shortcut-registry.context";
import { ShortcutRegistryProvider } from "./shortcut-registry";
import { defaultPageLabels, defaultShortcuts } from "./shortcuts.inventory";
import { defineShortcut } from "./shortcuts";
import type {
  ShortcutAccess,
  ShortcutDefinition,
} from "./keyboard-shortcut-sheet.types";

// Glyph interiors: the specimen draws a stand-in sprite, so lucide glyphs are masked (sanctioned).
const MASK = ["svg.lucide"];

// The specimen lists Go to Registry, Access, Compliance and Organization only.
const specimenCatalog = [
  ...defaultShortcuts.filter((d) => d.id !== "go-search"),
  defineShortcut({
    id: "search-next-result",
    scope: { page: "search" },
    group: "lists-and-tables",
    binding: { shape: "single", key: "j" },
    effect: "focus",
    description: "Next result",
  }),
  defineShortcut({
    id: "search-previous-result",
    scope: { page: "search" },
    group: "lists-and-tables",
    binding: { shape: "single", key: "k" },
    effect: "focus",
    description: "Previous result",
  }),
];
// A getter, so the governance label is read in the active locale when the sheet builds its rows.
const specimenLabels = {
  get governance() {
    return defaultPageLabels.governance ?? "";
  },
  search: "Search results",
};

// The specimen draws a page scrim and a static dialog inside `.x-ksh-box`; the real panel is drawn in a
// DialogSurface (the overlay root is not involved), with the box as scaffolding.
const flow =
  "w-[min(var(--dialog-lg),100%)] max-h-none @max-cq-sm/vp:max-h-none overflow-visible [&_[data-slot=dialog-body]]:overflow-visible";
const box =
  "relative grid min-h-[340px] w-full min-w-0 content-start justify-items-center overflow-hidden rounded-panel border border-border-default bg-bg-canvas px-4 pt-6 pb-6 @max-cq-sm/vp:content-end @max-cq-sm/vp:px-0 @max-cq-sm/vp:pb-0 @max-cq-sm/vp:pt-12";

function Open({
  page,
  children,
}: {
  page: string | null;
  children?: ReactNode;
}) {
  const keyboardShortcutSheetMessages = useKeyboardShortcutSheetMessages();
  return (
    <ShortcutRegistryProvider
      shortcuts={specimenCatalog}
      page={page}
      pageLabels={specimenLabels}
      platform="apple"
    >
      <div className={box}>
        <div className="absolute inset-0 bg-scrim" />
        <DialogSurface
          size="lg"
          aria-label={keyboardShortcutSheetMessages.title}
          className={flow}
        >
          <KeyboardShortcutSheetPanel
            messages={keyboardShortcutSheetMessages}
          />
        </DialogSurface>
        {children}
      </div>
    </ShortcutRegistryProvider>
  );
}

// Scaffold of `.x-ksh-menu`: the help menu belongs to shell and dropdown-menu; the hint is the real Kbd.
const menu =
  "inline-grid min-w-[min(220px,100%)] max-w-full rounded-dialog border border-border-default bg-bg-raised p-1 shadow-menu";
const item =
  "flex min-h-control items-center gap-2 rounded-control px-2 text-body text-fg-default";

// Scaffolding: the specimen draws no tooltip on focus, so the focus-open is held off for the capture.
function NoFocusTip({ children }: { children: ReactNode }) {
  useEffect(() => {
    suppressTooltipFocus(600_000);
  }, []);
  return children;
}

function HelpMenu() {
  const keyboardShortcutSheetMessages = useKeyboardShortcutSheetMessages();
  return (
    <ShortcutRegistryProvider
      shortcuts={specimenCatalog}
      page="governance"
      pageLabels={specimenLabels}
      platform="apple"
    >
      <div role="menu" aria-label="Help" className={menu}>
        <div role="menuitem" className={item}>
          <span className="text-fg-muted">
            <Icon name="info" />
          </span>
          Documentation
        </div>
        <div role="menuitem" className={`${item} bg-bg-subtle`}>
          <span className="text-fg-muted">
            <Icon name="terminal" />
          </span>
          {keyboardShortcutSheetMessages.title}
          <Kbd shortcut="toggle-shortcut-sheet" className="ml-auto" />
        </div>
      </div>
    </ShortcutRegistryProvider>
  );
}

// Scaffold of the specimen's demo tools: a platform toggle and a key pad that reports the last shortcut.
const seg =
  "inline-flex overflow-hidden rounded-control border border-border-strong bg-bg-surface";
const segBtn =
  "inline-flex min-h-[28px] cursor-pointer items-center border-0 bg-transparent px-3 [font:500_12px/16px_var(--font-sans)] text-fg-muted aria-pressed:bg-brand-tint aria-pressed:text-brand";

const padCatalog = [
  defineShortcut({
    id: "pad-next",
    scope: "global",
    group: "lists-and-tables",
    binding: { shape: "single", key: "j" },
    effect: "focus",
    description: "Next row",
  }),
  defineShortcut({
    id: "pad-previous",
    scope: "global",
    group: "lists-and-tables",
    binding: { shape: "single", key: "k" },
    effect: "focus",
    description: "Previous row",
  }),
  defineShortcut({
    id: "pad-search",
    scope: "global",
    group: "navigation",
    binding: { shape: "single", key: "/" },
    effect: "focus",
    description: "Focus Search",
  }),
  defineShortcut({
    id: "pad-go-registry",
    scope: "global",
    group: "navigation",
    binding: { shape: "sequence", keys: ["g", "r"] },
    effect: "navigate",
    description: "Go to Registry",
  }),
  defineShortcut({
    id: "pad-approve",
    scope: "global",
    group: "general",
    binding: { shape: "single", key: "a" },
    effect: "stage",
    description: "Choose Approve",
  }),
];

function PadBindings({
  padRef,
  report,
}: {
  padRef: React.RefObject<HTMLDivElement | null>;
  report: (text: string) => void;
}) {
  const say = (text: string) => (event: KeyboardEvent) => {
    if (!padRef.current?.contains(event.target as Node)) return;
    report(text);
    void event;
  };
  useShortcut("pad-next", say("j: next row"));
  useShortcut("pad-previous", say("k: previous row"));
  useShortcut("pad-search", say("/: focus Search"));
  useShortcut("pad-go-registry", say("g then r: go to Registry"));
  useShortcut("pad-approve", say("a: choose Approve"));
  return null;
}

function Live() {
  const [platform, setPlatform] = useState<"apple" | "other">("apple");
  const [last, setLast] = useState("none");
  const pad = useRef<HTMLDivElement>(null);
  return (
    <ShortcutRegistryProvider
      key={platform}
      shortcuts={padCatalog}
      page={null}
      platform={platform}
    >
      <PadBindings padRef={pad} report={setLast} />
      <div className="flex w-full flex-wrap items-center gap-3 text-small text-fg-muted">
        <span>Platform</span>
        <span role="group" aria-label="Platform" className={seg}>
          <button
            type="button"
            aria-pressed={platform === "apple"}
            className={segBtn}
            onClick={() => setPlatform("apple")}
          >
            Mac
          </button>
          <button
            type="button"
            aria-pressed={platform === "other"}
            className={`${segBtn} border-0 border-l border-solid border-border-strong`}
            onClick={() => setPlatform("other")}
          >
            Windows or Linux
          </button>
        </span>
      </div>
      <div
        ref={pad}
        tabIndex={0}
        role="group"
        aria-label="Shortcut test area"
        className="focus-ring grid w-full gap-2 rounded-panel border border-border-strong bg-bg-surface p-3 text-small text-fg-muted"
      >
        <span>Last shortcut fired</span>
        <output aria-live="polite" className="text-mono text-fg-default">
          {last}
        </output>
        <TextInput
          className="max-w-none"
          aria-label="Reason"
          placeholder="Reason (typing j, k, a or b here does nothing)"
        />
      </div>
    </ShortcutRegistryProvider>
  );
}

// Browser-case states (no specimen cell): the real sheet mounted through the overlay stack, and a static
// panel whose width follows the stage so the two-column threshold can be probed at 479 and 480.
const denyWrite = (permission: string): ShortcutAccess =>
  permission === "governance:write" ? "denied" : "granted";

const fullKeys = {
  navigation: "abcdefghijkl".split(""),
  lists: "mnopqrstuvwx".split(""),
  page: ["y", "z", "1", "2", "3", "4", "5", "6", "7", "8", "9", "0"],
  general: "F1 F2 F3 F4 F5 F6 F7 F9 F10 F11 F12".split(" "),
};
// The sheet's own `?` row is the twelfth General row.
const fullCatalog: ShortcutDefinition[] = [
  defaultShortcuts.find((d) => d.id === "toggle-shortcut-sheet")!,
  ...fullKeys.navigation.map((key, i) =>
    defineShortcut({
      id: `full-nav-${i}`,
      scope: "global",
      group: "navigation",
      binding: { shape: "single", key },
      effect: "navigate",
      description: `Navigation action ${i + 1} with a description long enough to wrap in a narrow column`,
    }),
  ),
  ...fullKeys.general.map((key, i) =>
    defineShortcut({
      id: `full-general-${i}`,
      scope: "global",
      group: "general",
      binding: { shape: "single", key },
      effect: "focus",
      description: `General action ${i + 1}`,
    }),
  ),
  ...fullKeys.lists.map((key, i) =>
    defineShortcut({
      id: `full-list-${i}`,
      scope: { page: "governance" },
      group: "lists-and-tables",
      binding: { shape: "single", key },
      effect: "focus",
      description: `List action ${i + 1}`,
    }),
  ),
  ...fullKeys.page.map((key, i) =>
    defineShortcut({
      id: `full-page-${i}`,
      scope: { page: "governance" },
      group: "page",
      binding: { shape: "single", key },
      effect: "stage",
      description: `Governance action ${i + 1}`,
    }),
  ),
  ...fullKeys.lists.map((key, i) =>
    defineShortcut({
      id: `full-search-${i}`,
      scope: { page: "search" },
      group: "lists-and-tables",
      binding: { shape: "single", key },
      effect: "focus",
      description: `Search action ${i + 1}`,
    }),
  ),
];

function LiveSheet({
  shortcuts,
  access,
}: {
  shortcuts: readonly ShortcutDefinition[];
  access?: (permission: string) => ShortcutAccess;
}) {
  return (
    <ShortcutRegistryProvider
      shortcuts={shortcuts}
      page="governance"
      pageLabels={specimenLabels}
      access={access}
      platform="other"
    >
      <button
        type="button"
        className="rounded-control border border-border-strong bg-bg-surface px-3 py-1 text-body text-fg-default"
      >
        Before
      </button>
      <KeyboardShortcutSheet />
    </ShortcutRegistryProvider>
  );
}

function StaticFit({
  access,
}: {
  access?: (permission: string) => ShortcutAccess;
}) {
  const keyboardShortcutSheetMessages = useKeyboardShortcutSheetMessages();
  return (
    <ShortcutRegistryProvider
      shortcuts={specimenCatalog}
      page="governance"
      pageLabels={specimenLabels}
      access={access}
      platform="other"
    >
      <DialogSurface
        size="lg"
        aria-label={keyboardShortcutSheetMessages.title}
        className="w-[100cqw] max-h-none overflow-visible [&_[data-slot=dialog-body]]:overflow-visible"
      >
        <KeyboardShortcutSheetPanel messages={keyboardShortcutSheetMessages} />
      </DialogSurface>
    </ShortcutRegistryProvider>
  );
}

export const states = defineStates([
  {
    id: "open-governance",
    label:
      "open on Compliance > Governance (page group first, other pages collapsed)",
    widths: [360],
    mask: MASK,
    knownSpecDefect: {
      pixels: 3200,
      pixelsByTheme: { dark: 2930 },
      specSelector: ".x-ksh-r dd .k-kbd",
      reason:
        "The specimen key caps use the primitive .k-kbd with 5px padding; kbd (KBD, contract open question 7) resolved to 4px. Only the caps and the right-aligned text beside them differ.",
    },
    render: () => <Open page="governance" />,
  },
  {
    id: "open-governance-wide",
    label:
      "open on Compliance > Governance (page group first, other pages collapsed)",
    widths: [840, 1280],
    mask: MASK,
    knownSpecDefect: {
      pixels: 37218,
      pixelsByCase: {
        light: { 840: 32893, 1280: 37218 },
        dark: { 840: 31032, 1280: 35365 },
      },
      allowSizeMismatch: true,
      specSelector: ".x-ksh-r dd .k-kbd",
      reason:
        "The specimen key caps use the primitive .k-kbd with 5px padding; kbd (contract open question 7, resolved 4px) is 1px narrower per side. The 6px in the Cmd + Enter row wrap its description in the specimen, which is 8px taller than the real sheet.",
    },
    render: () => <Open page="governance" />,
  },
  {
    id: "focus-visible-close",
    label: "focus-visible on Close",
    mask: MASK,
    interaction: "focus-visible",
    render: () => (
      <NoFocusTip>
        <IconButton aria-label="Close" data-visual-target>
          <Icon name="close" size={16} />
        </IconButton>
      </NoFocusTip>
    ),
  },
  {
    id: "help-menu",
    label: "discoverability: help menu item with hint",
    mask: MASK,
    knownSpecDefect: {
      pixels: 68,
      pixelsByTheme: { dark: 59 },
      specSelector: ".x-ksh-mi .k-kbd",
      reason:
        "The specimen hint cap uses the primitive .k-kbd with 5px padding; kbd resolved to 4px, so the real hint is 2px narrower.",
    },
    render: () => <HelpMenu />,
  },
  {
    id: "live",
    label:
      "live: focus the pad and press j, k, ?, / or g then r. Typing in the field below fires nothing.",
    render: () => <Live />,
  },
  {
    id: "sheet-live",
    label: "live sheet",
    visual: false,
    render: () => <LiveSheet shortcuts={specimenCatalog} />,
  },
  {
    id: "sheet-live-gated",
    label: "live sheet, permission-gated rows",
    visual: false,
    render: () => <LiveSheet shortcuts={specimenCatalog} access={denyWrite} />,
  },
  {
    id: "sheet-live-full",
    label: "live sheet, 12 rows per group",
    visual: false,
    render: () => <LiveSheet shortcuts={fullCatalog} />,
  },
  {
    id: "static-fit",
    label: "static panel, width follows the stage",
    visual: false,
    render: () => <StaticFit />,
  },
  {
    id: "static-fit-gated",
    label: "static panel, permission-gated rows",
    visual: false,
    render: () => <StaticFit access={denyWrite} />,
  },
]);
