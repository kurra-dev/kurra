import type { ItemRow } from "./tree-view.model";

export type KeyAction =
  | { type: "focus"; id: string }
  | { type: "expand"; id: string }
  | { type: "collapse"; id: string }
  | { type: "select"; id: string }
  | { type: "expand-siblings"; id: string }
  | null;

export type KeyContext = {
  items: readonly ItemRow[];
  index: number;
  item: ItemRow;
};

const focusAt = (c: KeyContext, i: number): KeyAction => {
  const target = c.items[Math.min(Math.max(i, 0), c.items.length - 1)];
  return target ? { type: "focus", id: target.id } : null;
};

// The APG single-select key map, one row per key (TRE-04).
export const KEY_MAP: Record<string, (c: KeyContext) => KeyAction> = {
  ArrowDown: (c) => focusAt(c, c.index + 1),
  ArrowUp: (c) => focusAt(c, c.index - 1),
  Home: (c) => focusAt(c, 0),
  End: (c) => focusAt(c, c.items.length - 1),
  ArrowRight: (c) => {
    if (!c.item.parent) return null;
    if (!c.item.expanded) return { type: "expand", id: c.item.id };
    const next = c.items[c.index + 1];
    return next && next.parentId === c.item.id
      ? { type: "focus", id: next.id }
      : null;
  },
  ArrowLeft: (c) => {
    if (c.item.parent && c.item.expanded) {
      return { type: "collapse", id: c.item.id };
    }
    return c.item.parentId ? { type: "focus", id: c.item.parentId } : null;
  },
  Enter: (c) => ({ type: "select", id: c.item.id }),
  " ": (c) => ({ type: "select", id: c.item.id }),
  "*": (c) => ({ type: "expand-siblings", id: c.item.id }),
};

export const TYPE_AHEAD_RESET_MS = 500;

/** Next visible item whose label starts with `buffer`; a single repeated key cycles (APG). */
export function typeAhead(
  items: readonly ItemRow[],
  index: number,
  buffer: string,
): string | null {
  if (items.length === 0 || buffer === "") return null;
  const needle = buffer.toLowerCase();
  const start = buffer.length === 1 ? index + 1 : index;
  for (let step = 0; step < items.length; step++) {
    const row = items[(start + step) % items.length];
    if (row?.node.label.toLowerCase().startsWith(needle)) return row.id;
  }
  return null;
}
