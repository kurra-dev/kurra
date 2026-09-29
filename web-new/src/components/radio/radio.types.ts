import type { ComponentProps, ReactNode } from "react";

// Local stand-in until the shared a11y module lands (CC-40).
export type AccessibleName =
  | { "aria-label": string; "aria-labelledby"?: never }
  | { "aria-labelledby": string; "aria-label"?: never };

export type RadioUnavailable = { reason: ReactNode };
export type RadioMessages = Record<never, never>;

export type RadioGroupProps = Omit<
  ComponentProps<"div">,
  "defaultValue" | "onChange" | "dir"
> & {
  value?: string | null;
  defaultValue?: string | null;
  onValueChange?: (value: string | null) => void;
  orientation?: "vertical" | "horizontal";
  name?: string;
  form?: string;
  required?: boolean;
  invalid?: boolean;
  disabled?: boolean;
  unavailable?: RadioUnavailable;
  messages?: Partial<RadioMessages>;
} & (AccessibleName | { "aria-label"?: never; "aria-labelledby"?: never });

export type RadioGroupLabelProps = ComponentProps<"span">;

export type RadioProps = Omit<
  ComponentProps<"button">,
  "type" | "value" | "children" | "checked" | "defaultChecked"
> & {
  value: string;
  children: ReactNode;
  description?: string;
  caution?: boolean;
  disabled?: boolean;
  unavailable?: RadioUnavailable;
};
