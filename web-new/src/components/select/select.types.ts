import type { ComponentProps, ReactNode } from "react";

import type { SelectMessages } from "./select.messages";

export type { SelectMessages };
export type SelectUnavailable = { reason: ReactNode };

export type AccessibleName =
  | { "aria-label": string; "aria-labelledby"?: never }
  | { "aria-labelledby": string; "aria-label"?: never };

export type SelectProps = {
  value?: string | null;
  defaultValue?: string | null;
  onValueChange?: (value: string | null) => void;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  name?: string;
  form?: string;
  required?: boolean;
  disabled?: boolean;
  children: ReactNode;
};

type SelectTriggerBase = Omit<
  ComponentProps<"button">,
  "type" | "value" | "children"
> & {
  placeholder?: string;
  invalid?: boolean;
  unavailable?: SelectUnavailable;
  /** Reaches the inner value text span (layout allowlist minus width, R-09). */
  inputClassName?: string;
};

export type SelectTriggerProps = SelectTriggerBase &
  (
    | ({ variant?: "form"; label?: never } & (
        AccessibleName | { "aria-label"?: never; "aria-labelledby"?: never }
      ))
    | { variant: "toolbar"; label: string }
  );

export type SelectContentProps = Omit<ComponentProps<"div">, "children"> & {
  children: ReactNode;
  onEscapeKeyDown?: (event: KeyboardEvent) => void;
  onPointerDownOutside?: (event: Event) => void;
};

export type SelectGroupProps = Omit<
  ComponentProps<"div">,
  "children" | "aria-label"
> & { label: string; children: ReactNode };

export type SelectItemProps = Omit<
  ComponentProps<"div">,
  "children" | "onSelect"
> & {
  value: string;
  children: string;
  disabled?: boolean;
  caution?: boolean;
};
