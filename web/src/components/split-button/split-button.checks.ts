import {
  Children,
  isValidElement,
  useEffect,
  type ReactNode,
  type RefObject,
} from "react";

import { warnOnce } from "@/hooks";

import type { SplitButtonVariant } from "./split-button.variants";

const FOOTER = '[data-slot="dialog-footer"], [data-slot="drawer-footer"]';

/** Dev-only DOM checks for SPB-06, SPB-08 and the part order (contract 8). */
export function useSplitButtonChecks(
  ref: RefObject<HTMLElement | null>,
  variant: SplitButtonVariant,
): void {
  useEffect(() => {
    const el = ref.current;
    if (!el || !import.meta.env.DEV) return;
    if (el.closest(FOOTER)) {
      warnOnce(
        "split-button-footer",
        "A split button never sits in a dialog or drawer footer (SPB-06).",
      );
    }
    const scope = el.closest("main, [role=dialog]") ?? document.body;
    if (scope.querySelectorAll('[data-slot="split-button"]').length > 1) {
      warnOnce(
        "split-button-count",
        "At most one split button per view (SPB-08).",
      );
    }
    if (
      variant === "primary" &&
      scope.querySelectorAll('[data-slot="button"][data-variant="primary"]')
        .length > 0
    ) {
      warnOnce(
        "split-button-primary",
        "A primary split button is the view's one primary: no second primary next to it (SPB-06, BTN-01).",
      );
    }
    const slots = [...el.children]
      .map((child) => child.getAttribute("data-slot"))
      .filter((slot) => slot?.startsWith("split-button-"));
    if (
      slots.length !== 2 ||
      slots[0] !== "split-button-main" ||
      slots[1] !== "split-button-trigger"
    ) {
      warnOnce(
        "split-button-parts",
        "SplitButton holds SplitButtonMain then SplitButtonMenu, once each.",
      );
    }
  });
}

/** SPB-01 (2 to 5 items) and SPB-02 (no danger item), read from the consumer's element tree. */
export function useMenuItemChecks(children: ReactNode): void {
  useEffect(() => {
    if (!import.meta.env.DEV) return;
    const items = Children.toArray(children).filter(isValidElement);
    if (items.length < 2 || items.length > 5) {
      warnOnce(
        "split-button-items",
        `A split button menu holds 2 to 5 variants of the main action, not ${items.length} (SPB-01).`,
      );
    }
    const danger = items.some((item) => {
      const props = item.props as Record<string, unknown>;
      return props.variant === "danger" || props["data-variant"] === "danger";
    });
    if (danger) {
      warnOnce(
        "split-button-danger",
        "A destructive item never goes in a split button menu: give it its own Button (SPB-02, G-61).",
      );
    }
  });
}
