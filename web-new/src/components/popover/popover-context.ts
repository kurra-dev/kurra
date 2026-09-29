import { createContext, useContext } from "react";

import type { AnchoredAlign } from "../anchored-overlay";
import type { PopoverMessages } from "./popover.messages";

export type RootContext = {
  open: boolean;
  setOpen: (open: boolean) => void;
  titleId: string | undefined;
  setTitleId: (id: string | undefined) => void;
  descriptionId: string | undefined;
  setDescriptionId: (id: string | undefined) => void;
  hasClose: boolean;
  setHasClose: (has: boolean) => void;
  setAlign: (align: AnchoredAlign) => void;
  minInline: number;
  lockInline: (width: number) => void;
};

export const RootCtx = createContext<RootContext | null>(null);

export type ContentContext = {
  messages: PopoverMessages;
  node: HTMLElement | null;
};
export const ContentCtx = createContext<ContentContext | null>(null);

export function useRoot(part: string): RootContext {
  const ctx = useContext(RootCtx);
  if (!ctx) throw new Error(`${part} must be used within Popover`);
  return ctx;
}

export function usePopover(): {
  open: boolean;
  setOpen: (open: boolean) => void;
  titleId: string | undefined;
} {
  const ctx = useRoot("usePopover");
  return { open: ctx.open, setOpen: ctx.setOpen, titleId: ctx.titleId };
}
