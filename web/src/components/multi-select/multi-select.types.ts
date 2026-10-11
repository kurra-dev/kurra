import type { ComponentProps, ReactNode, Ref } from "react";

import type { AccessibleName } from "@/lib/types";

import type { MultiSelectMessages } from "./multi-select.messages";
import type { MultiSelectVariants } from "./multi-select.variants";

export type MultiSelectOption = {
  value: string;
  label: string;
  group?: string;
  mono?: boolean;
  unavailable?: { reason: ReactNode };
};

export type MultiSelectValidity =
  { valid: true } | { valid: false; reason: "min" | "max"; message: string };

export type MultiSelectRenderState = {
  selected: boolean;
  highlighted: boolean;
};

type MultiSelectStatusProps =
  | { status?: "ready" | "loading"; error?: never }
  | { status: "error"; error: { message: ReactNode; onRetry?: () => void } };

export type MultiSelectProps = Omit<
  ComponentProps<"div">,
  "defaultValue" | "onChange" | "children"
> &
  MultiSelectVariants &
  MultiSelectStatusProps & {
    options: readonly MultiSelectOption[];
    value?: readonly string[];
    defaultValue?: readonly string[];
    onValueChange?: (value: readonly string[]) => void;
    open?: boolean;
    defaultOpen?: boolean;
    onOpenChange?: (open: boolean) => void;
    query?: string;
    defaultQuery?: string;
    onQueryChange?: (query: string) => void;
    invalid?: boolean;
    min?: number;
    max?: number;
    onValidityChange?: (validity: MultiSelectValidity) => void;
    selectAll?: boolean;
    unavailable?: { reason: ReactNode };
    disabled?: boolean;
    required?: boolean;
    name?: string;
    form?: string;
    placeholder?: string;
    /**
     * `chips` (default): the selection shows as removable chips inside the box, which grows. `summary`: the box
     * keeps one flat control-height line and shows the placeholder (none), the label (one) or "N selected"
     * (several), truncated; the full list is the trigger's title and the popup's checked items. For toolbar slots.
     */
    display?: "chips" | "summary";
    renderOption?: (
      option: MultiSelectOption,
      state: MultiSelectRenderState,
    ) => ReactNode;
    triggerRef?: Ref<HTMLButtonElement>;
    messages?: Partial<MultiSelectMessages>;
  } & (AccessibleName | { "aria-label"?: never; "aria-labelledby"?: never });
