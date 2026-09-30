export const MIN_SEARCH = 2;
export type PickerItem = { key: string; label: string };

// Select holds 12 or fewer options; a long version list needs a filter, which is the Combobox.
export const SELECT_MAX = 12;
const COMBOBOX_SHOWN = 50;

/** The items to render for a filter text: matches first 50, and the selected item always present. */
export function visibleItems(
  items: readonly PickerItem[],
  search: string,
  value: string,
): { shown: PickerItem[]; total: number } {
  const needle = search.trim().toLowerCase();
  const matched = needle
    ? items.filter((i) => i.label.toLowerCase().includes(needle))
    : items;
  const shown = matched.slice(0, COMBOBOX_SHOWN);
  if (!needle && value && !shown.some((i) => i.key === value)) {
    const current = items.find((i) => i.key === value);
    if (current) shown.unshift(current);
  }
  return { shown, total: matched.length };
}

