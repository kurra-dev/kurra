import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type KeyboardEvent,
  type ReactNode,
} from "react";

import { cn } from "@/lib/utils";

import { useRoot } from "./anchored-overlay-context";
import { LevelsCtx, type Level } from "./anchored-overlay-levels";
import {
  useAnchoredOverlayMessages,
  type AnchoredOverlayMessages,
} from "./anchored-overlay.messages";

const ITEMS =
  '[role="menuitem"],[role="menuitemradio"],[role="menuitemcheckbox"],[role="option"]';
const TYPEAHEAD_MS = 500;
// ANO-18: under forced colors a selected item is marked by an outline (its check glyph is the owner's).
const listClass =
  "flex flex-col forced-colors:[&_[aria-selected=true]]:outline-2 forced-colors:[&_[aria-selected=true]]:-outline-offset-2 forced-colors:[&_[aria-selected=true]]:outline-solid";

function enabledItems(list: HTMLElement): HTMLElement[] {
  return Array.from(list.querySelectorAll<HTMLElement>(ITEMS)).filter(
    (el) =>
      el.getAttribute("aria-disabled") !== "true" &&
      !el.hasAttribute("disabled"),
  );
}

export type AnchoredOverlayListProps = Omit<ComponentProps<"div">, "role"> & {
  role: "menu" | "listbox";
  "aria-label": string;
};

/** The sheet's plain list (R-01): one tab stop, arrows, Home, End, typeahead; the owner supplies the items. */
export function AnchoredOverlayList({
  role,
  className,
  onKeyDown,
  ref,
  ...props
}: AnchoredOverlayListProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error, not shown to people
  useRoot("AnchoredOverlayList");
  const own = useRef<HTMLDivElement | null>(null);
  const buffer = useRef({ text: "", timer: 0 });

  const focusItem = useCallback((target: HTMLElement) => {
    const list = own.current;
    if (!list) return;
    for (const el of enabledItems(list)) {
      el.setAttribute("tabindex", el === target ? "0" : "-1");
    }
    target.focus({ preventScroll: false });
  }, []);

  // One tab stop: the selected item, else the first; focus lands there on mount.
  useEffect(() => {
    const list = own.current;
    if (!list) return;
    const items = enabledItems(list);
    const start =
      items.find((el) => el.getAttribute("aria-selected") === "true") ??
      items[0];
    if (!start) return;
    for (const el of items)
      el.setAttribute("tabindex", el === start ? "0" : "-1");
    start.focus({ preventScroll: true });
  }, []);
  useEffect(() => {
    const timer = buffer.current;
    return () => window.clearTimeout(timer.timer);
  }, []);

  const handleKey = (event: KeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    const list = own.current;
    if (!list) return;
    const items = enabledItems(list);
    const index = items.findIndex((el) => el === document.activeElement);
    let next: HTMLElement | undefined;
    if (event.key === "ArrowDown") {
      next =
        items[
          role === "listbox"
            ? (index + 1) % items.length
            : Math.min(index + 1, items.length - 1)
        ];
    } else if (event.key === "ArrowUp") {
      next =
        items[
          role === "listbox"
            ? (index - 1 + items.length) % items.length
            : Math.max(index - 1, 0)
        ];
    } else if (event.key === "Home") {
      next = items[0];
    } else if (event.key === "End") {
      next = items[items.length - 1];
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
      focusItem(next);
    }
  };

  return (
    <div
      data-slot="anchored-overlay-list"
      {...props}
      role={role}
      ref={(node) => {
        own.current = node;
        if (typeof ref === "function") return ref(node);
        if (ref) ref.current = node;
      }}
      onKeyDown={handleKey}
      className={cn(listClass, className)}
    />
  );
}

export type AnchoredOverlayLevelsProps = {
  /** The root list. */
  children: ReactNode;
  messages?: Partial<AnchoredOverlayMessages>;
};

/** Level stack for the sheet: the top level shows a Back row; Back or Escape pops one level. */
export function AnchoredOverlayLevels({
  children,
  messages,
}: AnchoredOverlayLevelsProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error, not shown to people
  const ctx = useRoot("AnchoredOverlayLevels");
  const copy = { ...useAnchoredOverlayMessages(), ...messages };
  const [stack, setStack] = useState<Level[]>([]);
  const stackRef = useRef(stack);
  useLayoutEffect(() => {
    stackRef.current = stack;
  });
  const pop = useCallback(() => setStack((s) => s.slice(0, -1)), []);
  const push = useCallback(
    (level: Level) => setStack((s) => [...s, level]),
    [],
  );
  useLayoutEffect(() => {
    ctx.popLevelRef.current = () => {
      if (stackRef.current.length === 0) return false;
      pop();
      return true;
    };
    const ref = ctx.popLevelRef;
    return () => {
      ref.current = undefined;
    };
  }, [ctx.popLevelRef, pop]);
  const top = stack[stack.length - 1];
  return (
    <LevelsCtx.Provider value={{ depth: stack.length, push, pop }}>
      {top ? (
        <div data-slot="anchored-overlay-level" data-level={stack.length}>
          <button
            type="button"
            className="flex h-control w-full items-center gap-2 rounded-sm px-2 text-left text-small text-fg-muted hover:bg-bg-subtle focus-ring-inset"
            onClick={pop}
          >
            {copy.back}
          </button>
          <div
            role="presentation"
            className="px-2 py-1 text-overline text-fg-subtle"
          >
            {top.title}
          </div>
          {top.content}
        </div>
      ) : (
        children
      )}
    </LevelsCtx.Provider>
  );
}
