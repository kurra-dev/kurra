import type { ComponentProps, ReactNode } from "react";

import type { AccessibleName, Unavailable } from "@/lib/types";

import type { ListMessages } from "./list.messages";

export type { AccessibleName };

export type ListVariant = "two-line" | "single-line";
export type ListDensity = "comfortable" | "compact";

export type ListStatus =
  | { status?: "ready"; error?: never }
  | { status: "loading"; error?: never }
  | { status: "error"; error: { message: ReactNode; onRetry?: () => void } };

type ListSelectionProps =
  | {
      selectionMode?: "none";
      selected?: never;
      defaultSelected?: never;
      onSelectedChange?: never;
      shortcuts?: never;
    }
  | {
      selectionMode: "single";
      selected?: readonly string[];
      defaultSelected?: readonly string[];
      onSelectedChange?: (ids: readonly string[]) => void;
      shortcuts?: boolean;
    };

type ListContent<TItem extends { id: string }> =
  | {
      items?: never;
      renderItem?: never;
      virtualize?: never;
      children: ReactNode;
    }
  | {
      items: readonly TItem[];
      renderItem: (item: TItem, ctx: { index: number }) => ReactNode;
      virtualize?: false | { overscan?: number };
      children?: never;
    };

export type ListProps<TItem extends { id: string } = { id: string }> = Omit<
  ComponentProps<"ul">,
  "children" | "role" | "onSelect"
> &
  AccessibleName &
  ListStatus &
  ListSelectionProps &
  ListContent<TItem> & {
    variant?: ListVariant;
    density?: ListDensity;
    empty?: ReactNode;
    footer?: ReactNode;
    /** Rows in the loading skeleton. Default 5 (CC-43); the specimen draws 3. */
    skeletonRows?: number;
    messages?: Partial<ListMessages>;
  };

export type ListItemProps = Omit<ComponentProps<"li">, "onSelect" | "id"> & {
  id: string;
  leading?: ReactNode;
  /** Required with `leading`: the visually hidden label of the glyph (LST-01). */
  glyphLabel?: string;
  secondary?: ReactNode;
  meta?: ReactNode;
  /** One node only (LST-03); extra actions go in an overflow menu the consumer places. */
  action?: Exclude<ReactNode, Iterable<ReactNode>>;
  unavailable?: Unavailable;
  onSelect?: (event: Event) => void;
};

export type ListGroupProps = Omit<ComponentProps<"li">, "children"> & {
  label: ReactNode;
  level?: 2 | 3 | 4 | 5 | 6;
  children?: ReactNode;
};
