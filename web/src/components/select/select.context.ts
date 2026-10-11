import { createContext, useContext, type RefObject } from "react";

import type { OverlayLayerState } from "@/components/overlay-stack";

import type { CollectedGroup } from "./select.collect";

export type SelectContextValue = {
  coarse: boolean;
  value: string | null;
  setValue: (value: string | null) => void;
  open: boolean;
  setOpen: (open: boolean) => void;
  groups: CollectedGroup[];
  name: string | undefined;
  form: string | undefined;
  required: boolean;
  disabled: boolean;
  unavailable: boolean;
  overlay: OverlayLayerState;
  side: "top" | "bottom";
  triggerRef: RefObject<HTMLElement | null>;
  guardRef: RefObject<((event: KeyboardEvent) => void) | undefined>;
  triggerEl: HTMLElement | null;
  setTriggerEl: (el: HTMLElement | null) => void;
};

export const SelectContext = createContext<SelectContextValue | null>(null);

export function useSelect(part: string): SelectContextValue {
  const ctx = useContext(SelectContext);
  if (!ctx) throw new Error(`${part} must be used within Select`);
  return ctx;
}
