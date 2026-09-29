import { useLayoutEffect, type RefObject } from "react";

import { warnOnce } from "@/hooks";

import type { ButtonGroupVariant } from "./button-group.variants";

const SEGMENT = '[data-slot="button"]';

/** Dev-only DOM checks for BTG-01, BTG-02 and BTG-04 (children are read, never cloned). */
export function useButtonGroupChecks(
  ref: RefObject<HTMLElement | null>,
  variant: ButtonGroupVariant,
): void {
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || !import.meta.env.DEV) return;

    if (variant === "attached") {
      const count = el.children.length;
      if (count < 2 || count > 3) {
        warnOnce(
          "button-group-count",
          `An attached button group holds 2 or 3 buttons, not ${count}; use a menu or a toolbar with overflow (BTG-01).`,
        );
      }
      const wrong = [...el.querySelectorAll(SEGMENT)].some(
        (b) => b.getAttribute("data-variant") !== "secondary",
      );
      if (wrong || el.querySelector('[data-slot="split-button"]')) {
        warnOnce(
          "button-group-secondary",
          "An attached button group holds secondary buttons only: no primary, danger, danger-solid or split button (BTG-02, BTG-07).",
        );
      }
    } else if (
      el.querySelectorAll(`${SEGMENT}[data-variant="primary"]`).length > 1
    ) {
      warnOnce(
        "button-group-primaries",
        "A spaced button group holds at most one primary button (BTN-01).",
      );
    }
    if (
      el.querySelector('[aria-pressed], [aria-checked], [role="radio"]') !==
      null
    ) {
      warnOnce(
        "button-group-selection",
        "A button group holds commands, not a chosen value: use a segmented control for a persisted choice (BTG-04).",
      );
    }
  });
}
