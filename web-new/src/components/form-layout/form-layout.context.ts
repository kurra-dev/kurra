import { createContext, useContext, type RefObject } from "react";

import { warnOnce } from "@/hooks";

import type { FormLayoutMessages } from "./form-layout.messages";

export type FormLayoutError = {
  /** The `controlId` of the invalid Field. */
  fieldId: string;
  label: string;
  message: string;
};

export type FormLayoutContext = {
  submitting: boolean;
  submitAttempts: number;
  errors: readonly FormLayoutError[];
};

/** Guard state and actions (R-28). */
export type FormGuard = {
  guarding: boolean;
  /** Clean: calls `onCancel`. Dirty: enters the guard step once; while guarding it is Keep editing. */
  requestCancel: () => void;
  keepEditing: () => void;
  discard: () => void;
};

/** Wiring between the root and its parts; not exported from the index. */
export type FormLayoutInternals = {
  formRef: RefObject<HTMLFormElement | null>;
  submit: () => void;
  guard: FormGuard;
  messages: FormLayoutMessages;
  errors: readonly FormLayoutError[];
  registerTitle: (id: string | null) => void;
  titleId: string;
};

export const FormLayoutCtx = createContext<FormLayoutContext | null>(null);
export const FormLayoutInternalsCtx = createContext<FormLayoutInternals | null>(
  null,
);

const EMPTY: FormLayoutContext = {
  submitting: false,
  submitAttempts: 0,
  errors: [],
};

export function useFormLayout(): FormLayoutContext {
  const ctx = useContext(FormLayoutCtx);
  if (!ctx) {
    warnOnce(
      "form-layout-outside",
      "useFormLayout needs a FormLayout above it.",
    );
    return EMPTY;
  }
  return ctx;
}

const INERT_GUARD: FormGuard = {
  guarding: false,
  requestCancel: () => undefined,
  keepEditing: () => undefined,
  discard: () => undefined,
};

export function useFormGuard(): FormGuard {
  const internals = useContext(FormLayoutInternalsCtx);
  if (!internals) {
    warnOnce("form-guard-outside", "useFormGuard needs a FormLayout above it.");
    return INERT_GUARD;
  }
  return internals.guard;
}

/** R-10: a handler bound to the enclosing form. Dispatches `submit`, never `requestSubmit` (CC-25). */
export function useFormSubmit(): (event?: { preventDefault(): void }) => void {
  const internals = useContext(FormLayoutInternalsCtx);
  if (!internals) {
    warnOnce(
      "form-submit-outside",
      "useFormSubmit needs a FormLayout above it.",
    );
    return (event) => event?.preventDefault();
  }
  const { submit } = internals;
  return (event) => {
    event?.preventDefault();
    submit();
  };
}
