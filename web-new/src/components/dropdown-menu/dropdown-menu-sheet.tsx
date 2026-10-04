/* eslint-disable lingui/no-unlocalized-strings -- the strings here are component names for dev errors and key names, not copy */
import {
  useContext,
  useEffect,
  useRef,
  type FocusEvent,
  type KeyboardEvent,
  type ReactNode,
} from "react";

import { useAnchoredSheetLevels } from "../anchored-overlay";
import { SheetCtx, useMenu } from "./dropdown-menu-context";
import { focusableItems } from "./dropdown-menu.util";
import { sheetListClass } from "./dropdown-menu.variants";

const TYPEAHEAD_MS = 500;

/** The sheet branch's list (R-01): an APG roving list of the same item parts, one tab stop, wrapping arrows. */
export function SheetList({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  const ctx = useMenu("SheetList");
  const sheet = useContext(SheetCtx);
  const levels = useAnchoredSheetLevels();
  const ref = useRef<HTMLDivElement | null>(null);
  const buffer = useRef({ text: "", timer: 0 });
  const { depth, pop } = levels;

  useEffect(() => {
    const list = ref.current;
    if (!list) return;
    const items = focusableItems(list);
    for (const el of items) el.tabIndex = -1;
    const back =
      list
        .closest('[data-slot="anchored-overlay-level"]')
        ?.querySelector<HTMLElement>(":scope > button") ?? null;
    const returnId = sheet?.returnFocusRef.current ?? null;
    let target: HTMLElement | null | undefined;
    if (depth > 0) {
      target = back;
    } else if (returnId) {
      target = items.find((el) => el.getAttribute("data-menu-id") === returnId);
      if (sheet) sheet.returnFocusRef.current = null;
    } else {
      const search = list.querySelector<HTMLElement>(
        '[data-slot="dropdown-menu-search"]',
      );
      const intent = ctx.intentRef.current;
      target =
        search ??
        (intent === "last"
          ? items[items.length - 1]
          : intent === "first"
            ? items[0]
            : list);
    }
    const stop = items.find((el) => el === target) ?? items[0];
    if (stop) stop.tabIndex = 0;
    target?.focus({ preventScroll: true });
    // Once per mount: a level is a new list.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(() => {
    const timer = buffer.current;
    return () => window.clearTimeout(timer.timer);
  }, []);

  const onFocus = (event: FocusEvent<HTMLDivElement>) => {
    const list = ref.current;
    const target = event.target;
    if (!list || !(target instanceof HTMLElement)) return;
    const items = focusableItems(list);
    if (!items.includes(target)) return;
    for (const el of items) el.tabIndex = el === target ? 0 : -1;
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const list = ref.current;
    if (!list || event.target instanceof HTMLInputElement) return;
    const items = focusableItems(list);
    const active = document.activeElement as HTMLElement | null;
    const index = active ? items.indexOf(active) : -1;
    let next: HTMLElement | undefined;
    if (event.key === "ArrowDown") {
      next = items[(index + 1) % items.length];
    } else if (event.key === "ArrowUp") {
      if (index === 0 && depth > 0) {
        event.preventDefault();
        list
          .closest('[data-slot="anchored-overlay-level"]')
          ?.querySelector<HTMLElement>(":scope > button")
          ?.focus();
        return;
      }
      next =
        items[
          index < 0
            ? items.length - 1
            : (index - 1 + items.length) % items.length
        ];
    } else if (event.key === "Home") {
      next = items[0];
    } else if (event.key === "End") {
      next = items[items.length - 1];
    } else if (event.key === "ArrowRight") {
      if (active?.getAttribute("aria-haspopup") === "menu") {
        event.preventDefault();
        active.click();
      }
      return;
    } else if (event.key === "ArrowLeft") {
      if (depth > 0) {
        event.preventDefault();
        pop();
      }
      return;
    } else if (
      (event.key === "Enter" || (event.key === " " && !buffer.current.text)) &&
      active &&
      items.includes(active)
    ) {
      event.preventDefault();
      active.click();
      return;
    } else if (
      event.key.length === 1 &&
      !event.ctrlKey &&
      !event.metaKey &&
      !event.altKey
    ) {
      const b = buffer.current;
      window.clearTimeout(b.timer);
      b.text += event.key.toLowerCase();
      b.timer = window.setTimeout(() => {
        b.text = "";
      }, TYPEAHEAD_MS);
      const ordered = [...items.slice(index + 1), ...items.slice(0, index + 1)];
      next = ordered.find((el) =>
        (el.textContent ?? "").trim().toLowerCase().startsWith(b.text),
      );
    }
    if (next) {
      event.preventDefault();
      next.focus({ preventScroll: false });
    }
  };

  return (
    <div
      ref={ref}
      role="menu"
      aria-label={label}
      tabIndex={-1}
      data-slot="dropdown-menu-sheet-list"
      data-orientation="vertical"
      className={`${sheetListClass} outline-none`}
      onFocus={onFocus}
      onKeyDown={onKeyDown}
    >
      {children}
    </div>
  );
}
