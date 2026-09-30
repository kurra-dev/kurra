import type { ComponentProps, ReactNode, RefObject } from "react";

import type { BulkBarMessages } from "./bulk-bar.messages";

export type BulkSelection =
  | { mode: "rows"; count: number; matchingTotal?: number }
  | { mode: "all-matching"; matchingTotal: number };

export type BulkActionContext =
  | { scope: "rows"; count: number }
  | { scope: "all-matching"; count: number; matchingTotal: number };

type BulkActionBase = {
  id: string;
  label: string;
  showCount?: boolean;
  unavailable?: { reason: ReactNode };
};

export type BulkAction = BulkActionBase &
  (
    | {
        kind: "reversible";
        onSelect: (ctx: BulkActionContext) => void | Promise<void>;
        onRequestConfirm?: never;
      }
    | {
        kind: "destructive";
        onRequestConfirm: (ctx: BulkActionContext) => void;
        onSelect?: never;
      }
  );

export type BulkBarProps = Omit<ComponentProps<"div">, "role" | "children"> & {
  selection: BulkSelection;
  /** Rows loaded; select-all is offered only when `matchingTotal > loadedCount` and the page is selected (BLK-03). */
  loadedCount: number;
  actions:
    | readonly [BulkAction]
    | readonly [BulkAction, BulkAction]
    | readonly [BulkAction, BulkAction, BulkAction];
  overflow?: readonly BulkAction[];
  headerCheckbox?: ReactNode;
  selectAllLabel?: (total: number) => string;
  /** "All 1,204 matching versions": the bottom bar's second line in all-matching mode; the noun is the consumer's (G-45). */
  allMatchingLabel?: (total: number) => string;
  busyActionId?: string | null;
  onClear: () => void;
  onSelectAllMatching?: () => void;
  resetKey?: string;
  focusTargetRef?: RefObject<HTMLElement | null>;
  escapeScopeRef?: RefObject<HTMLElement | null>;
  messages?: Partial<BulkBarMessages>;
};
