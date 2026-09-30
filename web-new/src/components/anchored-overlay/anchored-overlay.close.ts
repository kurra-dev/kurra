import type { OverlayKind } from "../overlay-stack";
import type {
  AnchoredCloseBehavior,
  AnchoredCloseReason,
  AnchoredOverlayVariant,
  AnchoredOwner,
  AnchoredPopup,
} from "./anchored-overlay.types";

/** The close table of ANO section 8; Escape and outside press always apply. */
export const anchoredCloseBehavior: Readonly<
  Record<AnchoredOwner | "sheet", AnchoredCloseBehavior>
> = {
  menu: {
    tab: "close-and-move",
    ancestorScroll: "reposition",
    windowResize: "reposition",
  },
  select: {
    tab: "close-no-commit",
    ancestorScroll: "close",
    windowResize: "close",
  },
  combobox: {
    tab: "close-no-commit",
    ancestorScroll: "reposition",
    windowResize: "reposition",
  },
  datetime: {
    tab: "move-inside",
    ancestorScroll: "reposition",
    windowResize: "reposition",
  },
  popover: {
    tab: "focus-leaving-closes",
    ancestorScroll: "reposition",
    windowResize: "reposition",
  },
  tooltip: {
    tab: "not-applicable",
    ancestorScroll: "reposition",
    windowResize: "reposition",
  },
  flyout: {
    tab: "focus-leaving-closes",
    ancestorScroll: "reposition",
    windowResize: "reposition",
  },
  sheet: {
    tab: "trapped",
    ancestorScroll: "locked",
    windowResize: "close-if-crossing-480",
  },
};

/** Registry kind per owner (layer and chain rules live in overlay-stack). */
export const ownerKind: Readonly<Record<AnchoredOwner, OverlayKind>> = {
  menu: "menu",
  select: "field-popup",
  combobox: "field-popup",
  datetime: "field-popup",
  popover: "popover",
  tooltip: "tooltip",
  flyout: "flyout",
};

export const ownerPopup: Readonly<Record<AnchoredOwner, AnchoredPopup>> = {
  menu: "menu",
  select: "listbox",
  combobox: "listbox",
  datetime: "dialog",
  popover: "dialog",
  tooltip: "none",
  flyout: "none",
};

export const ownerVariant: Readonly<
  Record<AnchoredOwner, AnchoredOverlayVariant>
> = {
  menu: "list",
  select: "list",
  combobox: "list",
  datetime: "content",
  popover: "content",
  tooltip: "list",
  flyout: "content",
};

export const ownerMatchesWidth = (owner: AnchoredOwner): boolean =>
  owner === "select" || owner === "combobox";

/** ANO-12: which owners adapt to a sheet when the presentation hook says so. */
export function ownerTakesSheet(
  owner: AnchoredOwner,
  itemCount?: number,
): boolean {
  if (owner === "tooltip" || owner === "flyout") return false;
  if (owner === "menu") return (itemCount ?? 0) > 4;
  return true;
}

const RETURNS_FOCUS: readonly AnchoredCloseReason[] = [
  "escape",
  "select",
  "programmatic",
];

/** ANO-10: whether focus goes back to the trigger (through the overlay's fallback chain) on this close. */
export function focusReturnsFor(
  reason: AnchoredCloseReason | null,
  focusWasInside: boolean,
): boolean {
  if (reason === null || RETURNS_FOCUS.includes(reason)) return true;
  if (reason === "outside-press" || reason === "tab") return false;
  return focusWasInside;
}
