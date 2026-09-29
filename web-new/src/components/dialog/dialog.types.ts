import type { ComponentProps, ReactNode, RefObject } from "react";

import type { DialogMessages } from "./dialog.messages";
import type { DialogVariants } from "./dialog.variants";

export type DialogSize = "sm" | "md" | "lg";
export type DialogInitialFocus =
  "first-field" | "primary" | "cancel" | RefObject<HTMLElement | null>;

export type DialogProps = {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  children: ReactNode;
};
export type DialogTriggerProps = ComponentProps<"button"> & {
  asChild?: boolean;
};
export type DialogContentProps = Omit<
  ComponentProps<"div">,
  "role" | "aria-modal"
> &
  DialogVariants & {
    loading?: boolean;
    dirty?: boolean;
    containsSecret?: boolean;
    dismissible?: boolean;
    initialFocus?: DialogInitialFocus;
    scoped?: boolean;
    onEscapeKeyDown?: (event: KeyboardEvent) => void;
    onPointerDownOutside?: (event: Event) => void;
    onInteractOutside?: (event: Event) => void;
    onOpenAutoFocus?: (event: Event) => void;
    onCloseAutoFocus?: (event: Event) => void;
    messages?: Partial<DialogMessages>;
  };
export type DialogHeaderProps = ComponentProps<"div"> & { scope?: ReactNode };
export type DialogTitleProps = ComponentProps<"h2"> & {
  asChild?: boolean;
  level?: 1 | 2 | 3 | 4 | 5 | 6;
};
export type DialogDescriptionProps = ComponentProps<"p"> & {
  asChild?: boolean;
};
export type DialogBodyProps = ComponentProps<"div">;
export type DialogFooterProps = ComponentProps<"div">;
export type DialogCloseProps = ComponentProps<"button"> & {
  asChild?: boolean;
};
/** @internal Shared panel skin for confirm-dialog. */
export type DialogSurfaceProps = ComponentProps<"div"> & DialogVariants;
