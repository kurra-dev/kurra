/** Most tabs a bar holds (TAB-03). */
export const MAX_TABS = 7;

/** Content widths under which trailing tabs move into More (TAB-04). */
export const OVERFLOW_ONE_UNDER = 480;
export const OVERFLOW_TWO_UNDER = 360;

/** How many trailing tabs move into More; the first two never do. */
export function hiddenCountFor(width: number | null, total: number): number {
  if (width === null || total <= 2) return 0;
  const wanted =
    width < OVERFLOW_TWO_UNDER ? 2 : width < OVERFLOW_ONE_UNDER ? 1 : 0;
  return Math.min(wanted, total - 2);
}

/**
 * Pure overflow model (TAB-05). Order is kept; when the active tab lands in the overflow it
 * swaps places with the last visible tab, so the current page stays on the bar.
 */
export function partitionTabs(
  ids: readonly string[],
  activeId: string | null,
  hiddenCount: number,
): { visible: readonly string[]; overflow: readonly string[] } {
  const hidden =
    ids.length <= 2 ? 0 : Math.min(Math.max(hiddenCount, 0), ids.length - 2);
  if (hidden === 0) return { visible: ids, overflow: [] };
  const cut = ids.length - hidden;
  const visible = ids.slice(0, cut);
  const overflow = ids.slice(cut);
  const at = activeId === null ? -1 : overflow.indexOf(activeId);
  if (at >= 0) {
    const last = visible[visible.length - 1]!;
    visible[visible.length - 1] = overflow[at]!;
    overflow[at] = last;
  }
  return { visible, overflow };
}
