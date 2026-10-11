import { useEffect, type ReactNode, type RefObject } from "react";

import { warnOnce } from "@/hooks";

import type { ButtonVariant } from "./button.variants";

const GENERIC_LABEL = /^(submit|ok|yes)$/i;
const MAX_LABEL = 24;

/** Dev-only DOM checks for the rules lint cannot see on computed labels (BTN-01 to BTN-04, BTN-09, BTN-10, LNK-08). */
export function useButtonChecks(
  ref: RefObject<HTMLElement | null>,
  variant: ButtonVariant,
  children: ReactNode,
  trailing: "chevron" | undefined,
  haspopup: unknown,
): void {
  useEffect(() => {
    const el = ref.current;
    if (!el || !import.meta.env.DEV) return;

    if (variant === "primary") {
      const scope = el.closest('[role="dialog"], [role="alertdialog"], main');
      if (
        scope &&
        scope.querySelectorAll('[data-slot="button"][data-variant="primary"]')
          .length > 1
      ) {
        warnOnce(
          "button-primary",
          "One primary button per view or dialog (BTN-01).",
        );
      }
    }
    if (variant === "danger-solid" && !el.closest('[role="alertdialog"]')) {
      warnOnce(
        "button-danger-solid",
        "danger-solid belongs only in a destructive confirmation dialog (BTN-02).",
      );
    }
    if (variant === "danger" && haspopup !== "dialog") {
      warnOnce(
        "button-danger-dialog",
        'A danger button opens a confirmation: set aria-haspopup="dialog" (G-61).',
      );
    }
    if (variant === "secondary" && el.closest('[data-surface="canvas"]')) {
      warnOnce(
        "button-secondary-canvas",
        "A secondary button needs a surface or raised background, not canvas (BTN-04).",
      );
    }
    if (typeof children === "string") {
      const label = children.trim();
      if (label.length > MAX_LABEL || GENERIC_LABEL.test(label)) {
        warnOnce(
          "button-label",
          `A button label is a verb plus an object, at most ${MAX_LABEL} characters, never "Submit", "OK" or "Yes" (BTN-03).`,
        );
      }
    }
    if (trailing === "chevron" && haspopup === undefined) {
      warnOnce(
        "button-chevron",
        "A trailing chevron marks a menu trigger: set aria-haspopup (BTN-09).",
      );
    }
    const header = el.closest('[data-slot="page-header-actions"]');
    if (header && header.querySelectorAll('[data-slot="button"]').length > 3) {
      warnOnce(
        "button-header",
        "A page header shows at most 3 buttons; move the rest to an overflow menu (BTN-10).",
      );
    }
    if (el.parentElement?.closest("a") || el.querySelector("a, button")) {
      warnOnce(
        "button-nested",
        "A button must not contain or sit inside a link or another button (LNK-08).",
      );
    }
  });
}
