import type {
  OverlayKind,
  OverlayLayer,
  OverlayOpenDecision,
  OverlayOpenerRow,
  OverlayTargetColumn,
} from "./overlay-stack.types";

type Cell = OverlayOpenDecision | "n/a";
type Row = Readonly<Record<OverlayTargetColumn, Cell>>;

const Y = "allow";
const N = "refuse";
const H = "handoff";

// Columns: dialog, confirm, drawer, palette, menu-class, popover, submenu, tooltip, toast.
const row = (
  dialog: Cell,
  confirm: Cell,
  drawer: Cell,
  palette: Cell,
  menuClass: Cell,
  popover: Cell,
  submenu: Cell,
  tooltip: Cell,
  toast: Cell,
): Row => ({
  dialog,
  confirm,
  drawer,
  palette,
  "menu-class": menuClass,
  popover,
  submenu,
  tooltip,
  toast,
});

const none = row(N, N, N, N, N, N, N, N, N);
const idle = row(N, N, N, N, N, N, N, Y, Y);

/** The decision table of OVS section 8: rows open columns. */
export const overlayOpenMatrix: Readonly<
  Record<OverlayOpenerRow, Readonly<Record<OverlayTargetColumn, Cell>>>
> = {
  page: row(Y, Y, Y, Y, Y, Y, "n/a", Y, Y),
  menu: row(H, H, H, N, N, N, Y, Y, Y),
  "field-popup": idle,
  popover: idle,
  dialog: row(N, N, N, N, Y, Y, "n/a", Y, Y),
  confirm: idle,
  drawer: row(Y, Y, N, N, Y, Y, "n/a", Y, Y),
  "drawer-inspector": row(Y, Y, N, Y, Y, Y, "n/a", Y, Y),
  "drawer-mobile-menu": row(N, N, N, H, N, N, N, Y, Y),
  palette: row(H, N, H, N, N, N, N, N, Y),
  flyout: idle,
  submenu: idle,
  tooltip: none,
  toast: none,
};

/** Whole literals so Tailwind sees them (G-23). */
export const overlayLayerClassName: Readonly<Record<OverlayLayer, string>> = {
  menu: "z-menu",
  "dialog-menu": "z-dialog-menu",
  drawer: "z-drawer",
  dialog: "z-dialog",
  toast: "z-toast",
  tooltip: "z-tooltip",
};

export function columnOf(kind: OverlayKind): OverlayTargetColumn {
  switch (kind) {
    case "dialog":
      return "dialog";
    case "confirm":
      return "confirm";
    case "palette":
      return "palette";
    case "drawer":
    case "drawer-inspector":
    case "drawer-mobile-menu":
      return "drawer";
    case "menu":
    case "field-popup":
    case "flyout":
      return "menu-class";
    case "popover":
      return "popover";
    case "submenu":
      return "submenu";
    case "tooltip":
      return "tooltip";
    case "toast":
      return "toast";
  }
}

const DIALOG_KINDS: readonly OverlayKind[] = ["dialog", "confirm", "palette"];
const DRAWER_KINDS: readonly OverlayKind[] = [
  "drawer",
  "drawer-inspector",
  "drawer-mobile-menu",
];
const MENU_CLASS: readonly OverlayKind[] = [
  "menu",
  "field-popup",
  "popover",
  "flyout",
  "submenu",
];

export const isDialogKind = (k: OverlayKind) => DIALOG_KINDS.includes(k);
export const isDrawerKind = (k: OverlayKind) => DRAWER_KINDS.includes(k);
export const isMenuClass = (k: OverlayKind) => MENU_CLASS.includes(k);
/** Anchored class for Escape and the single chain: menu-class plus the non-modal inspector drawer. */
export const isAnchoredClass = (k: OverlayKind) =>
  isMenuClass(k) || k === "drawer-inspector";
/** Modal by kind (a sheet is modal by presentation, see `isModalEntry`). */
export const isModalKind = (k: OverlayKind) =>
  isDialogKind(k) || k === "drawer" || k === "drawer-mobile-menu";

export const MAX_DEPTH = 5;
