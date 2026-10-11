import type { ComponentProps, ReactElement, ReactNode, RefObject } from "react";

import type { AccessibleName } from "@/lib/types";

import type { ScopeAttributes } from "../overlay-stack";

export type AnchoredOwner =
  | "menu"
  | "select"
  | "combobox"
  | "datetime"
  | "popover"
  | "tooltip"
  | "flyout";
export type AnchoredOverlayVariant = "list" | "content";
export type AnchoredAlign = "start" | "center" | "end";
export type AnchoredSide = "top" | "bottom";
/** A preferred side: top and bottom are chosen by fit (ANO-03) starting from the preference, left and right are kept. */
export type AnchoredSidePreference = AnchoredSide | "left" | "right";
export type AnchoredPopup = "menu" | "listbox" | "dialog" | "none";
export type AnchoredCloseReason =
  | "escape"
  | "outside-press"
  | "select"
  | "tab"
  | "scroll"
  | "resize"
  | "detached"
  | "route"
  | "programmatic";

export type AnchoredCloseBehavior = {
  tab:
    | "close-and-move"
    | "close-no-commit"
    | "move-inside"
    | "focus-leaving-closes"
    | "not-applicable"
    | "trapped";
  ancestorScroll: "reposition" | "close" | "locked";
  windowResize: "reposition" | "close" | "close-if-crossing-480";
};

export type AnchoredContentRole =
  | ({ role: "dialog" | "listbox" | "menu" | "navigation" } & AccessibleName)
  | { role: "presentation"; "aria-label"?: never; "aria-labelledby"?: never };

export type AnchoredOverlayProps = {
  owner: AnchoredOwner;
  variant?: AnchoredOverlayVariant;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  align?: AnchoredAlign;
  popup?: AnchoredPopup;
  matchTriggerWidth?: boolean;
  /** owner "menu" only; more than 4 becomes a sheet under 480 (ANO-12). */
  itemCount?: number;
  /** Default `usePresentation()`; test and specimen override only (R-01). */
  presentation?: "popper" | "sheet";
  children: ReactNode;
};

export type AnchoredOverlayTriggerProps = Omit<
  ComponentProps<"button">,
  "children"
> &
  (
    | { asChild?: false; children?: ReactNode }
    | { asChild: true; children: ReactElement }
  );
export type AnchoredOverlayAnchorProps = ComponentProps<"div"> & {
  asChild?: boolean;
};
export type AnchoredOverlayContentProps = Omit<ComponentProps<"div">, "role"> &
  AnchoredContentRole & {
    onEscapeKeyDown?: (event: KeyboardEvent) => void;
    onPointerDownOutside?: (event: Event) => void;
    onFocusOutside?: (event: Event) => void;
    onInteractOutside?: (event: Event) => void;
    onOpenAutoFocus?: (event: Event) => void;
    /** Called first; `preventDefault()` skips the focus return (Radix convention). */
    onCloseAutoFocus?: (event: Event) => void;
    /** Preferred side, default bottom. */
    side?: AnchoredSidePreference;
  };
export type AnchoredOverlayHeaderProps = ComponentProps<"div">;
export type AnchoredOverlayTitleProps = ComponentProps<"h2"> & {
  asChild?: boolean;
  level?: 1 | 2 | 3 | 4 | 5 | 6;
};
export type AnchoredOverlayBodyProps = ComponentProps<"div">;
export type AnchoredOverlayFooterProps = ComponentProps<"div">;
export type AnchoredOverlayCloseProps = ComponentProps<"button"> & {
  asChild?: boolean;
};

export type AnchoredOverlayContext = {
  readonly open: boolean;
  readonly owner: AnchoredOwner;
  readonly presentation: "popper" | "sheet";
  /** null until placed. */
  readonly side: AnchoredSidePreference | null;
  readonly triggerElement: Element | null;
  /** Last close reason, set before onOpenChange(false) runs (Combobox: "tab" commits nothing). */
  readonly closeReasonRef: RefObject<AnchoredCloseReason | null>;
  /** Items call close("select"). */
  close: (reason?: AnchoredCloseReason) => void;
};

export type AnchoredSurfaceOptions = {
  owner: AnchoredOwner;
  open: boolean;
  triggerRef: RefObject<Element | null>;
  align?: AnchoredAlign;
  matchTriggerWidth?: boolean;
  itemCount?: number;
  /** Additive: the owner's close (sets the reason, then closes its root). */
  onClose?: (reason: AnchoredCloseReason) => void;
  /** Additive: the overlay layer's `onCloseAutoFocus`, called when the close reason says focus returns. */
  restoreFocus?: (event: Event) => void;
  /** Additive: share the reason ref with the owner's root. */
  closeReasonRef?: RefObject<AnchoredCloseReason | null>;
  /** Additive: skin of the surface, default by owner. */
  variant?: AnchoredOverlayVariant;
  /** Additive: presentation override (test and specimen only). */
  presentation?: "popper" | "sheet";
  /** Additive: preferred side, default bottom. */
  side?: AnchoredSidePreference;
};

export type AnchoredSurfaceProps = {
  side: AnchoredSidePreference;
  sideOffset: number;
  align: AnchoredAlign;
  collisionPadding: number;
  avoidCollisions: true;
  /** false: a detached trigger closes the surface (ANO-19) instead of hiding it. */
  hideWhenDetached: false;
  updatePositionStrategy: "optimized";
  className: string;
  style: Record<`--${string}`, string>;
  "data-variant": AnchoredOverlayVariant;
  onCloseAutoFocus: (event: Event) => void;
  scope: ScopeAttributes;
  hidden: boolean;
  sheet: boolean;
  closeReasonRef: RefObject<AnchoredCloseReason | null>;
  /** Additive: callback ref for the surface element (placement probe). */
  ref: (element: HTMLElement | null) => void;
  /** Additive: close with a reason (records focus location first). */
  close: (reason: AnchoredCloseReason) => void;
};
