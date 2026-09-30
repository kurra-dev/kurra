import type { ComponentProps, ReactNode } from "react";

import type { KbdProps } from "../kbd";
import type { DropdownMenuMessages } from "./dropdown-menu.messages";
import type { DropdownMenuItemVariants } from "./dropdown-menu.variants";

/** CC-27. The reason is plain text: it is shown in a tooltip (TIP-01). */
export type MenuUnavailable = { reason: string };
export type MenuItemVariant = "default" | "danger";

export type DropdownMenuProps = {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  children: ReactNode;
  messages?: Partial<DropdownMenuMessages>;
};
export type DropdownMenuTriggerProps = ComponentProps<"button"> & {
  asChild?: boolean;
};
export type DropdownMenuRowActionsTriggerProps = Omit<
  ComponentProps<"button">,
  "type" | "children" | "aria-label"
> & { rowName: string; unavailable?: MenuUnavailable };
export type DropdownMenuContentProps = Omit<
  ComponentProps<"div">,
  "children" | "onKeyDown"
> & {
  align?: "start" | "center" | "end";
  side?: "top" | "bottom";
  /** Shift along the alignment axis in px (Radix). */
  alignOffset?: number;
  onEscapeKeyDown?: (event: KeyboardEvent) => void;
  onPointerDownOutside?: (event: Event) => void;
  onInteractOutside?: (event: Event) => void;
  onCloseAutoFocus?: (event: Event) => void;
  onKeyDown?: ComponentProps<"div">["onKeyDown"];
  children: ReactNode;
};

export type DropdownMenuItemProps = Omit<ComponentProps<"div">, "onSelect"> &
  DropdownMenuItemVariants & {
    onSelect?: (event: Event) => void;
    icon?: ReactNode;
    textValue?: string;
    disabled?: boolean;
    unavailable?: MenuUnavailable;
    asChild?: boolean;
  };
export type DropdownMenuCheckboxItemProps = Omit<
  DropdownMenuItemProps,
  "variant" | "asChild"
> & { checked: boolean; onCheckedChange?: (checked: boolean) => void };
export type DropdownMenuRadioGroupProps = Omit<
  ComponentProps<"div">,
  "onChange"
> & { value: string | null; onValueChange?: (value: string | null) => void };
export type DropdownMenuRadioItemProps = Omit<
  DropdownMenuItemProps,
  "variant" | "asChild"
> & { value: string };
export type DropdownMenuGroupProps = ComponentProps<"div">;
export type DropdownMenuGroupLabelProps = ComponentProps<"div">;
export type DropdownMenuSeparatorProps = ComponentProps<"div">;
/** The chip is a `Kbd` fed by a registry id, so the prop is `shortcut`, not children. */
export type DropdownMenuShortcutProps = Omit<
  ComponentProps<"span">,
  "children"
> & { shortcut: KbdProps["shortcut"] };
export type DropdownMenuSearchProps = Omit<
  ComponentProps<"input">,
  "value" | "defaultValue" | "onChange" | "aria-label" | "type"
> & {
  "aria-label": string;
  query?: string;
  defaultQuery?: string;
  onQueryChange?: (query: string) => void;
};
export type DropdownMenuSubProps = {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  children: ReactNode;
};
export type DropdownMenuSubTriggerProps = Omit<
  DropdownMenuItemProps,
  "variant" | "asChild"
>;
export type DropdownMenuSubContentProps = Omit<
  DropdownMenuContentProps,
  "align" | "side"
>;
