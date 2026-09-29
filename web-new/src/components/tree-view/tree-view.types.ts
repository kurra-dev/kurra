import type { ComponentProps, ReactNode } from "react";

import type { Verdict } from "@/components/verdict-pill";

export type AccessibleName =
  | { "aria-label": string; "aria-labelledby"?: never }
  | { "aria-labelledby": string; "aria-label"?: never };

export type TreeUnit = { one: string; other: string };

export type TreeTrailing =
  | { kind: "verdict"; verdict: Verdict }
  | { kind: "count"; count: number; unit: TreeUnit };

export type TreeNode = {
  id: string;
  label: string;
  version?: string;
  trailing?: TreeTrailing;
  children?: readonly TreeNode[];
  hasChildren?: boolean;
  childCount?: number;
  unavailable?: { reason: ReactNode };
} & (
  | { childrenStatus?: "ready" | "loading"; childrenError?: never }
  | {
      childrenStatus: "error";
      childrenError: { message: ReactNode; onRetry?: () => void };
    }
);

export type TreeLoadRequest = { id: string; offset: number; limit: number };

export type TreeMessages = {
  itemLabel: (a: {
    label: string;
    version?: string;
    trailing?: string;
  }) => string;
  countText: (count: number, unit: TreeUnit) => string;
  depthMarker: (level: number) => string;
  retryLabel: string;
};

export type TreeProps = Omit<ComponentProps<"div">, "children"> &
  AccessibleName & {
    density?: "comfortable" | "compact";
    selectionMode?: "single" | "none";
    selected?: readonly string[];
    defaultSelected?: readonly string[];
    onSelectedChange?: (ids: readonly string[]) => void;
    expanded?: readonly string[];
    defaultExpanded?: readonly string[];
    onExpandedChange?: (ids: readonly string[]) => void;
    onLoadChildren?: (request: TreeLoadRequest) => void | Promise<void>;
    rootCount?: number;
    messages?: Partial<TreeMessages>;
  } & (
    | { nodes: readonly TreeNode[]; children?: never }
    | { children: ReactNode; nodes?: never }
  );

export type TreeItemProps = Omit<
  ComponentProps<"li">,
  "children" | "role" | "id"
> &
  Omit<TreeNode, "children"> & { children?: ReactNode };
