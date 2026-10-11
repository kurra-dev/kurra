import { createContext, useContext, type RefObject } from "react";
import type { CSSProperties, Ref } from "react";

import type { ComboboxMessages } from "./combobox.messages";
import type { ItemInfo } from "./combobox.collect";

export type ComboboxContextValue = {
  variant: "static" | "remote";
  fieldName: string;
  messages: ComboboxMessages;
  // state
  value: string | null;
  committedLabel: string;
  query: string;
  filterQuery: string;
  open: boolean;
  /** Open and there is something to show (a loading list with no rows waits for its 300 ms). */
  expanded: boolean;
  blocked: boolean;
  disabled: boolean;
  unavailable: { reason: React.ReactNode } | undefined;
  required: boolean;
  name: string | undefined;
  form: string | undefined;
  creatable: boolean;
  invalid: boolean;
  setInvalid: (invalid: boolean) => void;
  // data
  status: "ready" | "loading" | "error";
  error: { message: React.ReactNode; onRetry?: () => void } | undefined;
  loadingShown: boolean;
  loadingActive: boolean;
  shownValues: ReadonlySet<string>;
  shownCount: number;
  matchCount: number;
  acceptedChildren: React.ReactNode;
  recentItems: readonly ItemInfo[];
  // actions
  select: (value: string) => void;
  clear: () => void;
  setQuery: (next: string, typed: boolean) => void;
  setOpen: (open: boolean) => void;
  revertOnBlur: () => void;
  commitText: (text: string) => void;
  // refs and pass-through
  fieldRef: RefObject<HTMLElement | null>;
  inputRef: RefObject<HTMLInputElement | null>;
  className: string | undefined;
  style: CSSProperties | undefined;
  inputClassName: string | undefined;
  inputRefProp: Ref<HTMLInputElement> | undefined;
};

export const ComboboxContext = createContext<ComboboxContextValue | null>(null);

export function useCombobox(part: string): ComboboxContextValue {
  const ctx = useContext(ComboboxContext);
  if (!ctx) throw new Error(`${part} must be used within Combobox`);
  return ctx;
}

/** Items inside the Recent group take a distinct cmdk value (values are unique per list). */
export const RecentContext = createContext(false);
