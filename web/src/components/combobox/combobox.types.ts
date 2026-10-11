import type { ComponentProps, ReactNode, Ref } from "react";

import type { AccessibleName, Unavailable } from "@/lib/types";

import type { ComboboxMessages } from "./combobox.messages";

export type ComboboxStatusProps =
  | { status?: "ready" | "loading"; error?: never }
  | {
      status: "error";
      error: { message: ReactNode; onRetry?: () => void };
    };

type ComboboxCommon = {
  value?: string | null;
  defaultValue?: string | null;
  onValueChange?: (value: string | null) => void;
  query?: string;
  defaultQuery?: string;
  onQueryChange?: (query: string) => void;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  onRevert?: (text: string) => void;
  unavailable?: Unavailable;
  disabled?: boolean;
  required?: boolean;
  name?: string;
  form?: string;
  fieldName: string;
  total?: number;
  recents?: readonly string[];
  messages?: Partial<ComboboxMessages>;
  children: ReactNode;
  /** Outer field box (layout allowlist). */
  className?: string;
  style?: React.CSSProperties;
  /** Reaches the input (wrapped-control rule, R-09). */
  ref?: Ref<HTMLInputElement>;
  inputClassName?: string;
} & ComboboxStatusProps &
  (
    | { creatable?: false; onCommit?: never }
    | { creatable: true; onCommit: (text: string) => void }
  );

export type ComboboxProps = ComboboxCommon &
  (
    | { variant?: "static"; onSearch?: never; resultsFor?: never }
    | {
        variant: "remote";
        onSearch: (query: string) => void;
        resultsFor: string;
      }
  );

export type ComboboxFieldProps = ComponentProps<"div">;
export type ComboboxInputProps = Omit<
  ComponentProps<"input">,
  "value" | "defaultValue" | "type" | "role"
> & { invalid?: boolean } & (
    AccessibleName | { "aria-label"?: never; "aria-labelledby"?: never }
  );
export type ComboboxContentProps = Omit<
  ComponentProps<"div">,
  "children" | "role" | "aria-label" | "aria-labelledby"
> & {
  children: ReactNode;
};
export type ComboboxGroupProps = Omit<ComponentProps<"div">, "aria-label"> & {
  label: string;
};
export type ComboboxItemProps = Omit<
  ComponentProps<"div">,
  "children" | "onSelect"
> & {
  value: string;
  label: string;
  mono?: boolean;
  secondary?: ReactNode;
  leading?: ReactNode;
  keywords?: readonly string[];
  disabled?: boolean;
  unavailable?: Unavailable;
};
export type ComboboxEmptyProps = ComponentProps<"div">;
export type ComboboxLoadingProps = ComponentProps<"div">;
export type ComboboxErrorProps = ComponentProps<"div">;
export type ComboboxStatusRowProps = ComponentProps<"div">;
