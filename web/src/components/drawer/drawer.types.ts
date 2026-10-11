import type { ComponentProps, ReactNode, RefObject } from "react";

import type { DrawerMessages } from "./drawer.messages";

export type DrawerVariant = "modal" | "inspector";
export type DrawerSize = "md" | "sm";
export type DrawerInitialFocus =
  "first-field" | "primary" | "cancel" | RefObject<HTMLElement | null>;

export type DrawerProps = {
  variant?: DrawerVariant;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  children: ReactNode;
};
export type DrawerTriggerProps = ComponentProps<"button"> & {
  asChild?: boolean;
};
export type DrawerContentProps = Omit<
  ComponentProps<"div">,
  "role" | "aria-modal"
> & {
  size?: DrawerSize;
  loading?: boolean;
  dirty?: boolean;
  dismissible?: boolean;
  /** Inspector only: a press on the page outside the panel closes it (links and nested overlays do not count). */
  dismissOnOutsidePress?: boolean;
  scoped?: boolean;
  initialFocus?: DrawerInitialFocus;
  onEscapeKeyDown?: (event: KeyboardEvent) => void;
  onPointerDownOutside?: (event: Event) => void;
  onInteractOutside?: (event: Event) => void;
  onOpenAutoFocus?: (event: Event) => void;
  onCloseAutoFocus?: (event: Event) => void;
  messages?: Partial<DrawerMessages>;
};
export type DrawerHeaderProps = ComponentProps<"div"> & { scope?: ReactNode };
export type DrawerTitleProps = ComponentProps<"h2"> & {
  asChild?: boolean;
  level?: 1 | 2 | 3 | 4 | 5 | 6;
};
export type DrawerDescriptionProps = ComponentProps<"p"> & {
  asChild?: boolean;
};
export type DrawerBodyProps = ComponentProps<"div">;
export type DrawerFooterProps = ComponentProps<"div">;
export type DrawerCloseProps = ComponentProps<"button"> & {
  asChild?: boolean;
};
export type DrawerPageLinkProps = Omit<ComponentProps<"a">, "children"> & {
  asChild?: boolean;
  children?: ReactNode;
};
/** @internal Static panel skin (a drawer drawn in flow or inside a frame). */
export type DrawerSurfaceProps = ComponentProps<"div"> & {
  variant?: DrawerVariant;
  size?: DrawerSize;
};
