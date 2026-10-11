import type { OverlayOpener } from "./overlay-stack.types";

const FOCUSABLE =
  'a[href],button,input,select,textarea,[tabindex]:not([tabindex="-1"]),[contenteditable="true"]';

/** Focusable ancestors of the opener, recorded while it is connected (OVS-10 fallback chain). */
export function focusChainOf(element: Element | null): Element[] {
  const chain: Element[] = [];
  for (let el = element?.parentElement; el; el = el.parentElement) {
    if (el.matches(FOCUSABLE)) chain.push(el);
  }
  return chain;
}

function usable(el: Element | null | undefined): el is HTMLElement {
  if (!el || !el.isConnected || !(el instanceof HTMLElement)) return false;
  if (el.closest("[inert]") || el.closest("[hidden]")) return false;
  return getComputedStyle(el).display !== "none";
}

const escapeKey = (key: string) =>
  typeof CSS !== "undefined" && CSS.escape
    ? CSS.escape(key)
    : key.replace(/["\\]/g, "\\$&");

/** Opener, else same `data-focus-key`, else a connected ancestor or `data-focus-fallback`, else the h1, else body. */
export function restoreFocus(opener: OverlayOpener, chain: Element[]): void {
  const candidates: (Element | null | undefined)[] = [
    opener.element,
    opener.key
      ? document.querySelector(`[data-focus-key="${escapeKey(opener.key)}"]`)
      : null,
    ...chain,
    document.querySelector("[data-focus-fallback]"),
  ];
  for (const el of candidates) {
    if (usable(el)) {
      el.focus({ preventScroll: true });
      if (document.activeElement === el) return;
    }
  }
  const h1 = document.querySelector<HTMLElement>("h1");
  if (usable(h1)) {
    if (!h1.hasAttribute("tabindex")) h1.setAttribute("tabindex", "-1");
    h1.focus({ preventScroll: true });
    return;
  }
  (document.activeElement as HTMLElement | null)?.blur?.();
}
