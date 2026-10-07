import type {
  ShellNavItemData,
  ShellSectionData,
  ShellSectionId,
  ShellShortcut,
} from "./shell.types";

export const SECTION_ORDER: readonly ShellSectionId[] = [
  "registry",
  "access",
  "compliance",
  "organization",
];

/** Below this content width the menu is a drawer (SHL-01). */
export const DRAWER_BELOW = 768;
/** From this content width the full menu can show (SHL-01). */
export const FULL_FROM = 1280;
/** Hover intent before the flyout opens, and the grace before it closes (SHL-11). */
export const FLYOUT_OPEN_MS = 100;
export const FLYOUT_CLOSE_MS = 200;
/** `g` then a letter (SHL-18). */
export const CHORD_MS = 1500;
export const COUNT_MAX = 999;

export const SHELL_SHORTCUTS: readonly ShellShortcut[] = [
  { id: "focus-search", keys: ["/"] },
  { id: "go-registry", keys: ["g", "r"] },
  { id: "go-access", keys: ["g", "a"] },
  { id: "go-compliance", keys: ["g", "c"] },
  { id: "go-organization", keys: ["g", "o"] },
  { id: "go-search", keys: ["g", "s"] },
  { id: "toggle-menu", keys: ["["] },
];

export type VisibleSection = Omit<ShellSectionData, "items" | "hidden"> & {
  items: readonly ShellNavItemData[];
};

/** SHL-08: hidden items and sections are removed, and so is a section whose items are all hidden. */
export function visibleSections(
  sections: readonly ShellSectionData[],
): VisibleSection[] {
  return sections
    .filter((s) => !s.hidden)
    .map((s) => ({ ...s, items: s.items.filter((i) => !i.hidden) }))
    .filter((s) => s.items.length > 0);
}

export const isGovernanceItem = (item: ShellNavItemData): boolean =>
  item.id === "governance" || item.id.endsWith(".governance");

/** The section and item that `current` names, from the visible menu. */
export function locateCurrent(
  sections: readonly VisibleSection[],
  current: string | null | undefined,
): { sectionId: ShellSectionId; itemId: string } | null {
  if (!current) return null;
  for (const s of sections) {
    for (const i of s.items) {
      if (i.id === current) return { sectionId: s.id, itemId: i.id };
    }
  }
  return null;
}

/**
 * SHL-16: the item to land on after a scope change, from the new scope's menu: `currentItemId` when the new menu still
 * has it, else the first visible item of the same section, else the first visible item of the menu, else null.
 */
export function resolveScopeLanding(
  sections: readonly ShellSectionData[],
  currentItemId: string | null,
): string | null {
  const visible = visibleSections(sections);
  if (currentItemId) {
    for (const s of visible) {
      if (s.items.some((i) => i.id === currentItemId)) return currentItemId;
    }
    // The item may be gone from the new scope: its section is then named by the id prefix ("access.tokens").
    const prefix = currentItemId.split(".")[0];
    const before =
      sections.find((s) => s.items.some((i) => i.id === currentItemId)) ??
      sections.find((s) => s.id === prefix);
    const same = before ? visible.find((s) => s.id === before.id) : undefined;
    const first = same?.items.find((i) => !i.unavailable);
    if (first) return first.id;
  }
  for (const s of visible) {
    const first = s.items.find((i) => !i.unavailable);
    if (first) return first.id;
  }
  return null;
}

/** `g` lands on the first visible sub-link of a section that has a page (no overview page). */
export function landingHref(
  sections: readonly VisibleSection[],
  id: ShellSectionId,
): string | null {
  return (
    sections.find((s) => s.id === id)?.items.find((i) => !i.unavailable)
      ?.href ?? null
  );
}

export function countLabel(count: number): string {
  return count > COUNT_MAX ? "999+" : String(count);
}

const EDITABLE =
  'input,textarea,select,[contenteditable=""],[contenteditable="true"],[role="textbox"],[role="combobox"],[role="searchbox"]';

/** Whether a key event came from something the person types into (SHL-18). */
export function isEditableTarget(target: EventTarget | null): boolean {
  return target instanceof Element && !!target.closest(EDITABLE);
}

export type Chord = "r" | "a" | "c" | "o" | "s";
export const CHORD_TARGET: Record<Chord, ShellSectionId | "search"> = {
  r: "registry",
  a: "access",
  c: "compliance",
  o: "organization",
  s: "search",
};

const KEY = "kurra:shell";

/** Every storage access is guarded: a blocked or missing localStorage renders the defaults (SHL-07). */
export function readStored<T>(
  persistKey: string | undefined,
  name: "expanded" | "collapsed",
  parse: (raw: unknown) => T | undefined,
): T | undefined {
  if (!persistKey) return undefined;
  try {
    const raw = window.localStorage.getItem(`${KEY}:${persistKey}:${name}`);
    return raw === null ? undefined : parse(JSON.parse(raw));
  } catch {
    return undefined;
  }
}

export function writeStored(
  persistKey: string | undefined,
  name: "expanded" | "collapsed",
  value: unknown,
): void {
  if (!persistKey) return;
  try {
    window.localStorage.setItem(
      `${KEY}:${persistKey}:${name}`,
      JSON.stringify(value),
    );
  } catch {
    /* storage unavailable: the choice lasts for this page only */
  }
}

export const parseExpanded = (raw: unknown): ShellSectionId[] | undefined =>
  Array.isArray(raw)
    ? SECTION_ORDER.filter((id) => raw.includes(id))
    : undefined;
export const parseCollapsed = (raw: unknown): boolean | undefined =>
  typeof raw === "boolean" ? raw : undefined;

/** The remembered menu state for a `persistKey`, for a consumer that needs to know what the shell will show. */
export function readStoredMenuState(persistKey: string): {
  expanded?: readonly ShellSectionId[];
  collapsed?: boolean;
} {
  return {
    expanded: readStored(persistKey, "expanded", parseExpanded),
    collapsed: readStored(persistKey, "collapsed", parseCollapsed),
  };
}
