import type { ComponentProps, ReactNode, Ref } from "react";

import type { FieldControlProps } from "@/components/text-input";

import type { SecretInputMessages } from "./secret-input.messages";

export const SECRET_MASK_LENGTH = 12;
export const SECRET_REVEAL_TIMEOUT_MS = 30_000;

type SecretRoot = Omit<
  ComponentProps<"div">,
  "children" | "defaultValue" | "onChange" | "ref"
> & {
  "data-secret"?: never;
  messages?: Partial<SecretInputMessages>;
};

export type SecretEntryProps = SecretRoot &
  Omit<FieldControlProps<string>, "readOnly"> & {
    variant?: "entry";
    value?: string;
    defaultValue?: "";
    onValueChange?: (value: string) => void;
    /** Shows the Clear button while there is a value. */
    onClear?: () => void;
    capsLockHint?: boolean;
    inputClassName?: string;
    ref?: Ref<HTMLInputElement>;
    type?: never;
    autoComplete?: never;
    spellCheck?: never;
    autoCapitalize?: never;
    pattern?: never;
    minLength?: never;
    maxLength?: never;
  };

export type SecretCreatedOnceProps = SecretRoot & {
  variant: "created-once";
  /** The generated value, shown once. Discard it from state when the dialog closes (G-53). */
  value: string;
  copyControlRef?: Ref<HTMLButtonElement>;
  ref?: Ref<HTMLDivElement>;
  name?: never;
  onValueChange?: never;
};

export type SecretStoredProps = SecretRoot &
  Pick<
    FieldControlProps<string>,
    "name" | "form" | "required" | "invalid" | "validate" | "onValidityChange"
  > & {
    variant: "stored";
    /** ISO 8601 UTC time the secret was last set. */
    updatedAt: string;
    replacing?: boolean;
    defaultReplacing?: boolean;
    onReplacingChange?: (replacing: boolean) => void;
    onValueChange?: (value: string) => void;
    onCancel?: () => void;
    unavailable?: { reason: ReactNode };
    capsLockHint?: boolean;
    inputClassName?: string;
    ref?: Ref<HTMLDivElement>;
    value?: never;
    defaultValue?: never;
  };

export type SecretInputProps =
  SecretEntryProps | SecretCreatedOnceProps | SecretStoredProps;
