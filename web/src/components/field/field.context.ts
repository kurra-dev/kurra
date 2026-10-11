import { createContext, useContext } from "react";

export type FieldContext = {
  controlId: string;
  labelId: string;
  /** Joined ids of description and error, or undefined. */
  describedBy: string | undefined;
  invalid: boolean;
  required: boolean;
  disabled: boolean;
  readOnly: boolean;
  secret: boolean;
  /** Async check in flight: the control shows its suffix spinner. */
  validating: boolean;
  /** The form is submitting: controls set aria-disabled and stay readable, never native disabled. */
  busy: boolean;
};

/** Internal wiring for the parts; not exported from the index. */
export type FieldInternals = {
  variant: "default" | "check-row" | "group";
  descriptionId: string;
  messageId: string;
  /** The description shows only when no error or validating message replaces it. */
  descriptionVisible: boolean;
  /** The optional marker text, or null when the field is not optional. */
  optionalMarker: string | null;
  registerDescription: (present: boolean) => void;
};

export const FieldCtx = createContext<FieldContext | null>(null);
export const FieldInternalsCtx = createContext<FieldInternals | null>(null);
export const FieldFormCtx = createContext<{
  submitted: boolean;
  busy: boolean;
} | null>(null);

/** Returns null outside a Field: controls work standalone (CC-26). Explicit props win over context. */
export function useFieldContext(): FieldContext | null {
  return useContext(FieldCtx);
}
