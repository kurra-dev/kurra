import { useMemo, useRef } from "react";

export type ValidationTrigger = "blur" | "change";
export type ValidationEvent = "focus" | "input" | "blur" | "change" | "submit";
export type ValidationTimingState = { readonly showedError: boolean };

/** Pure (VAL-01): never on focus, always on submit, live after a first error. */
export function shouldValidate(
  state: ValidationTimingState,
  event: ValidationEvent,
  trigger: ValidationTrigger,
): boolean {
  switch (event) {
    case "focus":
      return false;
    case "submit":
      return true;
    case "input":
      return state.showedError;
    case "blur":
      return trigger === "blur" || state.showedError;
    case "change":
      return trigger === "change" || state.showedError;
  }
}

export type ValidationTiming = {
  shouldValidate(event: ValidationEvent): boolean;
  /** A first `false` starts live validation; it stays live until `reset`. */
  reportResult(valid: boolean): void;
  reset(): void;
};

export function useValidationTiming(
  trigger: ValidationTrigger,
): ValidationTiming {
  const showedError = useRef(false);
  const triggerRef = useRef(trigger);
  triggerRef.current = trigger;
  return useMemo<ValidationTiming>(
    () => ({
      shouldValidate: (event) =>
        shouldValidate(
          { showedError: showedError.current },
          event,
          triggerRef.current,
        ),
      reportResult: (valid) => {
        if (!valid) showedError.current = true;
      },
      reset: () => {
        showedError.current = false;
      },
    }),
    [],
  );
}

export const ERROR_SUMMARY_THRESHOLD = 3 as const;

/** Pure (VAL-06): an error summary from 3 errors up. */
export function needsErrorSummary(errorCount: number): boolean {
  return errorCount >= ERROR_SUMMARY_THRESHOLD;
}

const visible = (el: HTMLElement) =>
  !el.hidden &&
  !el.closest("[hidden], [inert]") &&
  getComputedStyle(el).visibility !== "hidden" &&
  getComputedStyle(el).display !== "none";

/** Focuses and returns the first enabled, visible `[aria-invalid="true"]` control in DOM order. */
export function focusFirstInvalidControl(root: ParentNode): HTMLElement | null {
  const candidates = root.querySelectorAll<HTMLElement>(
    '[aria-invalid="true"]',
  );
  for (const el of candidates) {
    const disabled =
      (el as HTMLInputElement).disabled === true ||
      el.getAttribute("aria-disabled") === "true";
    if (disabled || !visible(el)) continue;
    el.focus();
    return el;
  }
  return null;
}
