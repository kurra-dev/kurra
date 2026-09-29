import type { ComponentProps, ReactNode } from "react";

import type { KeyboardShortcutSheetMessages } from "./keyboard-shortcut-sheet.messages";

/** Structured, so Alt and any modifier combination other than K and Enter do not compile (KSH-09). */
export type ShortcutBinding =
  | { shape: "single"; key: string }
  | { shape: "sequence"; keys: readonly [string, string] }
  | { shape: "chord"; mod: true; key: "k" | "Enter" };
export type ShortcutGroup =
  "navigation" | "lists-and-tables" | "page" | "general";
/** No destructive effect exists (KSH-08, G-61): reversible actions stage a choice or offer Undo. */
export type ShortcutEffect =
  "navigate" | "focus" | "toggle" | "stage" | "submit" | "undo" | "help";
export type ShortcutAccess = "granted" | "denied" | "never";

export type ShortcutDefinition = {
  id: string;
  scope: "global" | { page: string };
  group: ShortcutGroup;
  binding: ShortcutBinding;
  effect: ShortcutEffect;
  /** Sentence case verb phrase that states what the key does. */
  description: string;
  /** Permission the action needs, for example "governance:write". */
  requires?: string;
  /** Listed but bound outside the registry (Escape is owned by overlay-stack). */
  external?: true;
};

export type ShortcutViolation = {
  ruleId: "KSH-09" | "KSH-05" | "KSH-14";
  ids: readonly string[];
  reason: string;
};

export type ShortcutRegistryProviderProps = {
  shortcuts: readonly ShortcutDefinition[];
  page: string | null;
  pageLabels?: Readonly<Record<string, string>>;
  access?: (requires: string) => ShortcutAccess;
  /** Test override for the platform, read once at mount (KBD-04). */
  platform?: "apple" | "other";
  children: ReactNode;
};

export type ShortcutRow = {
  readonly id: string;
  readonly description: string;
  readonly binding: ShortcutBinding;
  readonly unavailable: { reason: string } | null;
};
export type ShortcutSheetGroup = {
  readonly group: ShortcutGroup;
  readonly label: string;
  readonly rows: readonly ShortcutRow[];
};
export type ShortcutRegistrySnapshot = {
  readonly open: readonly ShortcutSheetGroup[];
  readonly otherPages: readonly {
    readonly page: string;
    readonly label: string;
    readonly groups: readonly ShortcutSheetGroup[];
  }[];
};

export type KeyboardShortcutSheetContext = {
  readonly open: boolean;
  setOpen: (open: boolean) => void;
  toggle: () => void;
};

export type KeyboardShortcutSheetProps = Omit<
  ComponentProps<"div">,
  "children" | "title"
> & {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  messages?: Partial<KeyboardShortcutSheetMessages>;
};
