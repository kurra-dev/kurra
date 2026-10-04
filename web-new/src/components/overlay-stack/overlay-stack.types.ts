export type OverlayKind =
  | "dialog"
  | "confirm"
  | "palette"
  | "drawer"
  | "drawer-inspector"
  | "drawer-mobile-menu"
  | "menu"
  | "field-popup"
  | "popover"
  | "flyout"
  | "submenu"
  | "tooltip"
  | "toast";
export type OverlayLayer =
  "menu" | "dialog-menu" | "drawer" | "dialog" | "toast" | "tooltip";
export type OverlayPresentation = "popper" | "sheet";
export type OverlayOpener = { element: Element | null; key?: string };
export type OverlayRuleId = "OVS-04" | "OVS-05" | "OVS-17";
export type OverlayRefusal = {
  ruleId: OverlayRuleId;
  kind: OverlayKind;
  reason: string;
};

export class OverlayRefusalError extends Error {
  readonly refusal: OverlayRefusal;
  constructor(refusal: OverlayRefusal) {
    super(refusal.reason);
    // eslint-disable-next-line lingui/no-unlocalized-strings -- error class name for developers, not shown to people
    this.name = "OverlayRefusalError";
    this.refusal = refusal;
  }
}

export type OverlayOpenDecision = "allow" | "refuse" | "handoff";
export type OverlayOpenerRow =
  | "page"
  | "menu"
  | "field-popup"
  | "popover"
  | "dialog"
  | "confirm"
  | "drawer"
  | "drawer-inspector"
  | "drawer-mobile-menu"
  | "palette"
  | "flyout"
  | "submenu"
  | "tooltip"
  | "toast";
export type OverlayTargetColumn =
  | "dialog"
  | "confirm"
  | "drawer"
  | "palette"
  | "menu-class"
  | "popover"
  | "submenu"
  | "tooltip"
  | "toast";

export type ScopeAttributes = {
  "data-theme"?: "light" | "dark";
  "data-density"?: "comfortable" | "compact";
  "data-contrast"?: "more";
};
