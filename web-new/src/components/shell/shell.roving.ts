import type { KeyboardEvent } from "react";

// eslint-disable-next-line lingui/no-unlocalized-strings -- KeyboardEvent.key values, not text
const MOVE_KEYS = ["ArrowDown", "ArrowUp", "Home", "End"];

/** What the arrow keys move among: links, buttons and the entries for pages that do not exist yet. */
export const ROVING_SELECTOR =
  "a[href],button:not([disabled]),[data-unavailable]";

/** Arrow, Home and End move focus among the visible items; an accelerator only, Tab order is unchanged (V14). */
export function moveFocus(
  event: KeyboardEvent,
  root: HTMLElement,
  selector: string,
): void {
  const key = event.key;
  if (
    !MOVE_KEYS.includes(key) ||
    event.altKey ||
    event.ctrlKey ||
    event.metaKey ||
    event.shiftKey
  )
    return;
  const items = Array.from(root.querySelectorAll<HTMLElement>(selector)).filter(
    (el) => !el.closest("[hidden]"),
  );
  if (items.length === 0) return;
  const at = items.indexOf(document.activeElement as HTMLElement);
  if (at === -1) return;
  event.preventDefault();
  const next =
    key === "Home"
      ? 0
      : key === "End"
        ? items.length - 1
        : key === "ArrowDown"
          ? Math.min(items.length - 1, at + 1)
          : Math.max(0, at - 1);
  items[next]?.focus();
}
