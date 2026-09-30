import type { ComponentProps, ReactNode } from "react";

import type { AccessibleName, Unavailable } from "@/lib/types";

export type { AccessibleName };

export type RadioUnavailable = Unavailable;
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
