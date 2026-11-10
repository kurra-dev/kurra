import type { ComponentProps, ReactNode, Ref } from "react";

import type { AccessibleName, Unavailable } from "@/lib/types";

import type { ToolbarMessages } from "./toolbar.messages";

export type ToolbarTierId = "full" | "wide" | "mid" | "collapsed" | "stacked";
export type ToolbarPlacement = "inline" | "more" | "drawer";

export type ToolbarTier = {
  readonly id: ToolbarTierId;
  /** Inclusive content-box width of x-toolbar (CC-58). */
  readonly minWidth: number;
  readonly rows: 1 | 2;
  readonly inline: {
    readonly filters: number;
    readonly sort: boolean;
    readonly view: true;
    readonly actions: boolean;
  };
  readonly filtersButton: "when-needed" | "always";
};

export type AppliedFilter = { id: string; label: string; onRemove: () => void };

/** Secondary or ghost only: a primary action is not reachable (TLB-05, G-71). */
export type ToolbarActionItem = {
  id: string;
  label: string;
  variant?: "secondary" | "ghost";
  leading?: ReactNode;
  loading?: boolean;
  unavailable?: Unavailable;
} & (
  | { href: string; onSelect?: never }
  | { onSelect: () => void | Promise<void>; href?: never }
);

export type ToolbarProps = Omit<ComponentProps<"div">, "role" | "ref"> &
  AccessibleName & {
    density?: "comfortable" | "compact";
    status?: "ready" | "loading";
    applied?: readonly AppliedFilter[];
    sticky?: boolean;
    tiers?: readonly ToolbarTier[];
    scope?: ReactNode;
    onClearAll?: () => void;
    onCriteriaChange?: () => void;
    messages?: Partial<ToolbarMessages>;
    ref?: Ref<HTMLDivElement>;
  };

type ResultCount =
  | { resultCount?: undefined; resultLabel?: never }
  | { resultCount: number; resultLabel: (count: number) => string };

export type ToolbarSearchProps = Omit<
  ComponentProps<"div">,
  "children" | "role" | "ref"
> &
  ResultCount & {
    query: string;
    onQueryChange: (query: string) => void;
    placeholder: string;
    searching?: boolean;
    /** Name of the input; the placeholder when omitted. */
    "aria-label"?: string;
    /** A second list's search in a view that already has one: no search landmark and no `/` shortcut (SRC-01). */
    secondary?: boolean;
    ref?: Ref<HTMLDivElement>;
  };

export type FilterValue = string | readonly string[] | null;
export type ToolbarFilterContext = {
  placement: "inline" | "drawer";
  value: FilterValue;
  onValueChange: (value: FilterValue) => void;
};
export type ToolbarFilterProps = Omit<
  ComponentProps<"div">,
  "children" | "ref"
> & {
  id: string;
  priority: number;
  label: string;
  value: FilterValue;
  onValueChange: (value: FilterValue) => void;
  children: (ctx: ToolbarFilterContext) => ReactNode;
  ref?: Ref<HTMLDivElement>;
};

export type ToolbarSortContext = {
  placement: ToolbarPlacement;
  /** Call after the person changed the sort, so `onCriteriaChange` fires (TLB-08). */
  notifyChange: () => void;
};
export type ToolbarSortProps = Omit<
  ComponentProps<"div">,
  "children" | "ref"
> & {
  priority?: number;
  collapseTo?: "more" | "drawer";
  children: (ctx: ToolbarSortContext) => ReactNode;
  ref?: Ref<HTMLDivElement>;
};

type ViewOption = { value: string; label: string; icon: ReactNode };
export type ToolbarViewProps = Omit<
  ComponentProps<"div">,
  "children" | "defaultValue" | "onChange" | "role" | "dir" | "ref"
> &
  AccessibleName & {
    /** Two or three options (TLB-10, G-77); icon segments when every option has an icon, `label` then names it. */
    options:
      | readonly [ViewOption, ViewOption]
      | readonly [ViewOption, ViewOption, ViewOption];
    value: string | null;
    onValueChange: (value: string | null) => void;
    ref?: Ref<HTMLDivElement>;
  };

export type ToolbarActionProps = Omit<
  ComponentProps<"div">,
  "children" | "ref"
> & { action: ToolbarActionItem; priority?: number; ref?: Ref<HTMLDivElement> };
