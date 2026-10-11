import {
  createContext,
  useContext,
  type ReactNode,
  type RefObject,
} from "react";

import type { MultiSelectMessages } from "./multi-select.messages";
import type {
  MultiSelectOption,
  MultiSelectRenderState,
} from "./multi-select.types";

export type MultiSelectContextValue = {
  options: readonly MultiSelectOption[];
  filtered: readonly MultiSelectOption[];
  messages: MultiSelectMessages;
  selected: ReadonlySet<string>;
  count: number;
  query: string;
  setQuery: (query: string) => void;
  toggle: (value: string) => void;
  clearAll: () => void;
  selectAll: () => void;
  canSelectAll: boolean;
  loadingShown: boolean;
  status: "ready" | "loading" | "error";
  error: { message: ReactNode; onRetry?: () => void } | undefined;
  renderOption:
    | ((option: MultiSelectOption, state: MultiSelectRenderState) => ReactNode)
    | undefined;
  listId: string;
  title: string;
  triggerRef: RefObject<HTMLButtonElement | null>;
  /** Backspace in an empty search: close and focus the last chip. Returns false when there is no chip. */
  focusLastChip: () => boolean;
  closeToTrigger: () => void;
  skipRestore: RefObject<boolean>;
};

export const MultiSelectContext = createContext<MultiSelectContextValue | null>(
  null,
);

export function useMultiSelect(): MultiSelectContextValue {
  const ctx = useContext(MultiSelectContext);
  if (!ctx)
    throw new Error("MultiSelect parts must be used within MultiSelect");
  return ctx;
}
