import { createContext, useContext } from "react";

import type { TreeMessages } from "./tree-view.types";

export type TreeContextValue = {
  selectable: boolean;
  selectedId: string | undefined;
  activeId: string | undefined;
  messages: TreeMessages;
  register: (id: string, el: HTMLLIElement | null) => void;
  requestLoad: (id: string, offset: number) => void;
  forgetLoads: (id: string) => void;
  virtual: boolean;
  measure: ((el: Element | null) => void) | undefined;
};

export const TreeContext = createContext<TreeContextValue | null>(null);

export function useTreeContext(): TreeContextValue {
  const ctx = useContext(TreeContext);
  if (!ctx) throw new Error("Tree parts must be used inside <Tree>.");
  return ctx;
}
