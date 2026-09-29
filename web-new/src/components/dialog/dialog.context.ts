import { createContext, useContext } from "react";

import type { DialogSize } from "./dialog.types";

export type RootCtx = { open: boolean };
export const DialogRootContext = createContext<RootCtx | null>(null);

export type ContentCtx = {
  /** True inside a mounted `DialogContent`; a bare `DialogSurface` (static drawing) is not live. */
  live: boolean;
  size: DialogSize;
  titleId: string;
  descriptionId: string;
  registerTitle: (node: HTMLElement | null) => void;
  registerDescription: (node: HTMLElement | null) => void;
  closeLabel: string;
};

const noop = () => undefined;
export const DialogContentContext = createContext<ContentCtx>({
  live: false,
  size: "md",
  titleId: "",
  descriptionId: "",
  registerTitle: noop,
  registerDescription: noop,
  closeLabel: "Close",
});

export type DialogContext = {
  readonly open: boolean;
  readonly size: DialogSize;
  readonly titleId: string;
  readonly descriptionId: string;
};

/** The dialog's open state and the ids that wire its name and description. Throws outside a `Dialog` (CC-10). */
export function useDialog(): DialogContext {
  const root = useContext(DialogRootContext);
  const content = useContext(DialogContentContext);
  if (!root) throw new Error("useDialog must be used within Dialog");
  return {
    open: root.open,
    size: content.size,
    titleId: content.titleId,
    descriptionId: content.descriptionId,
  };
}
