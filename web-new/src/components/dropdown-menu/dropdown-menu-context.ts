import {
  createContext,
  useContext,
  type MutableRefObject,
  type ReactNode,
} from "react";

import type { AnchoredCloseReason } from "../anchored-overlay";
import type { OverlayLayerState } from "../overlay-stack";
import type { DropdownMenuMessages } from "./dropdown-menu.messages";

/** Where focus goes on open: the first item (Enter, Space, ArrowDown), the last (ArrowUp), or the menu (pointer). */
export type OpenIntent = "first" | "last" | "content";

export type MenuContext = {
  /** Sheet presentation (R-01): coarse pointer, or xs with more than 4 items. */
  sheet: boolean;
  messages: DropdownMenuMessages;
  open: boolean;
  setOpen: (open: boolean) => void;
  /** Sets the reason, then closes. */
  close: (reason?: AnchoredCloseReason) => void;
  setTrigger: (element: Element | null) => void;
  triggerRef: MutableRefObject<Element | null>;
  closeReasonRef: MutableRefObject<AnchoredCloseReason | null>;
  intentRef: MutableRefObject<OpenIntent>;
  guardRef: MutableRefObject<((event: KeyboardEvent) => void) | undefined>;
  /** Popper branch only. */
  overlay: OverlayLayerState | null;
  query: string;
  setQuery: (query: string) => void;
  matchCount: number;
  registerMatch: () => () => void;
};

export const MenuCtx = createContext<MenuContext | null>(null);

export function useMenu(part: string): MenuContext {
  const ctx = useContext(MenuCtx);
  if (!ctx) throw new Error(`${part} must be used within DropdownMenu`);
  return ctx;
}

export type SubContext = {
  open: boolean;
  setOpen: (open: boolean) => void;
  /** Sheet branch: the sub content's children, read by the sub trigger when it pushes a level. */
  contentRef: MutableRefObject<ReactNode>;
  /** Stable key of this submenu (level key and focus return). */
  id: string;
  /** The 150 ms hover timer (MNU-06): Radix opens at 100 ms on its own, so its request is dropped while this is pending. */
  hoverPending: MutableRefObject<boolean>;
  explicit: MutableRefObject<boolean>;
  blocked: MutableRefObject<boolean>;
  timer: MutableRefObject<number | null>;
};
export const SubCtx = createContext<SubContext | null>(null);

export type RadioContext = {
  value: string | null;
  onValueChange: (value: string | null) => void;
};
export const RadioCtx = createContext<RadioContext | null>(null);

export type GroupContext = {
  labelId: string;
  setHasLabel: (has: boolean) => void;
};
export const GroupCtx = createContext<GroupContext | null>(null);

/** Sheet branch: a returning pop puts focus back on the submenu trigger that pushed. */
export type SheetContext = { returnFocusRef: MutableRefObject<string | null> };
export const SheetCtx = createContext<SheetContext | null>(null);

/** The host item's state, read by its shortcut hint (a hint is never shown on an unavailable host). */
export const ItemStateCtx = createContext<{
  hostState: "available" | "unavailable" | "disabled";
} | null>(null);
