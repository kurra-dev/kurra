import { createContext, type MutableRefObject, type Ref } from "react";

import type { ListMessages } from "./list.messages";
import type { ListVariant } from "./list.types";

export type ListContextValue = {
  mode: "list" | "listbox";
  variant: ListVariant;
  messages: ListMessages;
  selectedIds: readonly string[];
  activeId: string | undefined;
  select: (id: string) => void;
  activate: (id: string) => void;
  /** True once the list has committed with data: rows mounted later flash (P5). */
  armed: MutableRefObject<boolean>;
};

export const ListContext = createContext<ListContextValue | null>(null);

export type VirtualItemValue = {
  index: number;
  count: number;
  measureRef: Ref<HTMLElement>;
};

export const VirtualItemContext = createContext<VirtualItemValue | null>(null);

export const ListGroupContext = createContext<"list" | "listbox">("list");
