/** Pure collapse model (BRC-05): keeps the first item and the last two once depth exceeds `maxItems`. */
export function collapseBreadcrumbs<T>(
  items: readonly T[],
  maxItems: number,
): { head: readonly T[]; hidden: readonly T[]; tail: readonly T[] } {
  const limit = Math.max(3, Math.floor(maxItems) || 3);
  if (items.length <= limit) return { head: items, hidden: [], tail: [] };
  return {
    head: items.slice(0, 1),
    hidden: items.slice(1, items.length - 2),
    tail: items.slice(items.length - 2),
  };
}

const TAIL_CHARS = 6;

/** Splits a version or digest for middle truncation: `lodash-es ` + `4.17.22`, or the last 6 characters. */
export function splitMiddle(text: string): { head: string; tail: string } {
  const space = text.lastIndexOf(" ");
  if (space > 0 && space < text.length - 1) {
    return { head: text.slice(0, space + 1), tail: text.slice(space + 1) };
  }
  const chars = Array.from(text);
  if (chars.length <= TAIL_CHARS * 2) return { head: text, tail: "" };
  return {
    head: chars.slice(0, chars.length - TAIL_CHARS).join(""),
    tail: chars.slice(chars.length - TAIL_CHARS).join(""),
  };
}
