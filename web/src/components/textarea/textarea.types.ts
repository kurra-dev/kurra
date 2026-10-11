import type { ReactNode } from "react";

import type { Unavailable } from "@/lib/types";

/** Result of a validation run. Text is rendered by `field` or `inline-validation`, never by the control. */
export type ValidationOutcome =
  | { tone: "error"; message: ReactNode }
  | { tone: "success"; message: ReactNode };

export type Validator<TValue> = (
  value: TValue,
  context: { signal: AbortSignal },
) => ValidationOutcome | null | Promise<ValidationOutcome | null>;

/** The shared field-control props (FCC-03 to FCC-08). Moves to `text-input` when it lands. */
export type FieldControlProps<TValue> = {
  name?: string;
  form?: string;
  required?: boolean;
  disabled?: boolean;
  readOnly?: boolean;
  invalid?: boolean;
  loading?: boolean;
  unavailable?: Unavailable;
  validate?: Validator<TValue>;
  onValidityChange?: (outcome: ValidationOutcome | null) => void;
  "aria-describedby"?: string;
};
