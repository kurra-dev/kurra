import { createContext, useContext } from "react";

import type {
  FilterValue,
  ToolbarPlacement,
  ToolbarTierId,
} from "./toolbar.types";

export type ToolbarPartContext = {
  placement: ToolbarPlacement;
  tier: ToolbarTierId | null;
  /** True when the row shares no horizontal space with filters (collapsed and stacked tiers). */
  dense: boolean;
  /** A committed change of query, filter or sort (TLB-08). */
  notifyChange: () => void;
  /** Drawer placement only: the uncommitted values. */
  draft?: Readonly<Record<string, FilterValue>>;
  setDraft?: (id: string, value: FilterValue) => void;
};

const noop = () => undefined;

/** Outside a `Toolbar`, a part renders inline with no tier. */
export const ToolbarPartCtx = createContext<ToolbarPartContext>({
  placement: "inline",
  tier: null,
  dense: false,
  notifyChange: noop,
});

export const useToolbarPart = () => useContext(ToolbarPartCtx);
