import type { ComponentProps, CSSProperties, ReactNode, Ref } from "react";

/** Result of a validation run. Text is rendered by `field` or `inline-validation`, never by the control (CC-44). */
export type ValidationOutcome =
  | { tone: "error"; message: ReactNode }
  | { tone: "success"; message: ReactNode };

export type Validator<TValue> = (
  value: TValue,
  context: { signal: AbortSignal },
) => ValidationOutcome | null | Promise<ValidationOutcome | null>;

/** Props every value control of this group shares (FCC-03 to FCC-08). */
export type FieldControlProps<TValue> = {
  name?: string;
  form?: string;
  required?: boolean;
  disabled?: boolean;
  readOnly?: boolean;
  invalid?: boolean;
  loading?: boolean;
  unavailable?: { reason: ReactNode };
  validate?: Validator<TValue>;
  onValidityChange?: (outcome: ValidationOutcome | null) => void;
  "aria-describedby"?: string;
};

export type FieldControlState<TValue> = {
  value: TValue;
  setValue: (next: TValue) => void;
  /** Call from onBlur: first validation happens here (G-66). */
  handleBlur: () => void;
  outcome: ValidationOutcome | null;
  invalid: boolean;
  /** `loading` after the 300 ms delay and 500 ms minimum. */
  showBusy: boolean;
  /** Props after the Field's values fill the ones left unset (CC-26). */
  resolved: {
    required: boolean | undefined;
    disabled: boolean | undefined;
    readOnly: boolean | undefined;
  };
  /** Attributes for the native control; ids come from `field` when present (CC-26). */
  aria: {
    id: string;
    "aria-describedby"?: string;
    "aria-invalid"?: true;
    "aria-required"?: true;
    "aria-disabled"?: true;
    "aria-busy"?: true;
  };
};

export type UseFieldControlProps<TValue> = FieldControlProps<TValue> & {
  value?: TValue;
  defaultValue: TValue;
  onValueChange?: (value: TValue) => void;
  /** Extra ids appended after the field's description, hint and error ids (counter, unit; R-11). */
  extraDescribedBy?: readonly string[];
};

export type InputModeValue =
  "text" | "url" | "email" | "numeric" | "decimal" | "search" | "tel" | "none";

export type IdentifierAttributes =
  | { identifier?: false }
  | {
      identifier: true;
      autoComplete: string;
      inputMode: InputModeValue;
    };

export type TextInputProps = Omit<
  ComponentProps<"input">,
  | "value"
  | "defaultValue"
  | "type"
  | "size"
  | "prefix"
  | "maxLength"
  | "className"
  | "style"
  | "autoComplete"
  | "inputMode"
> &
  FieldControlProps<string> &
  IdentifierAttributes & {
    className?: string;
    style?: CSSProperties;
    /** Reaches the inner `input` (layout allowlist minus width, R-09). */
    inputClassName?: string;
    value?: string;
    defaultValue?: string;
    onValueChange?: (value: string) => void;
    type?: "text" | "search" | "password";
    trim?: boolean;
    leading?: ReactNode;
    trailing?: ReactNode;
    ref?: Ref<HTMLInputElement>;
    autoComplete?: string;
    inputMode?: InputModeValue;
  };

export type TextInputControlProps = Omit<
  TextInputProps,
  "leading" | "trailing" | "className" | "style" | "inputClassName"
> & { className?: string };

export type TextInputAdornmentProps = ComponentProps<"div"> &
  ({ bleed: true; size?: never } | { bleed?: false; size?: "sm" | "md" });
