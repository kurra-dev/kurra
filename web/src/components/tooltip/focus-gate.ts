// The focus gate (TIP-03, R-03): a focus-caused open needs a real Tab keydown just before it.
const KEY_WINDOW_MS = 100;
// Tab still down: the focus move belongs to it even when the main thread was busy for a while.
const HELD_WINDOW_MS = 1000;
let tabHeld = false;
let lastTabAt = Number.NEGATIVE_INFINITY;
let suppressedUntil = Number.NEGATIVE_INFINITY;
let installed = false;

/** Overlays call this after restoring focus on close (dialog, drawer, popover, menu). */
export function suppressTooltipFocus(ms: number = KEY_WINDOW_MS): void {
  suppressedUntil = Date.now() + ms;
}

export function ensureKeyTracking(): void {
  if (installed || typeof window === "undefined") return;
  installed = true;
  window.addEventListener(
    "keydown",
    (event) => {
      if (event.key !== "Tab") return;
      lastTabAt = Date.now();
      tabHeld = true;
    },
    true,
  );
  const release = () => {
    tabHeld = false;
  };
  window.addEventListener("keyup", (e) => e.key === "Tab" && release(), true);
  window.addEventListener("blur", release);
}

function focusVisible(el: Element): boolean {
  try {
    return el.matches(":focus-visible");
  } catch {
    return true;
  }
}

/** Only `:focus-visible` focus from a Tab or Shift+Tab, outside a restoration window, may open the tip. */
export function focusMayOpen(el: Element): boolean {
  const now = Date.now();
  if (now < suppressedUntil) return false;
  const since = now - lastTabAt;
  if (since > KEY_WINDOW_MS && !(tabHeld && since <= HELD_WINDOW_MS)) {
    return false;
  }
  return focusVisible(el);
}

/** Test helper: forget the last Tab and any restoration window. */
export function resetFocusGate(): void {
  lastTabAt = Number.NEGATIVE_INFINITY;
  suppressedUntil = Number.NEGATIVE_INFINITY;
  tabHeld = false;
}
