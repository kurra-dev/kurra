import { Fragment, type ReactNode } from "react";

import { Button, buttonVariants } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  suppressTooltipFocus,
} from "@/components/tooltip";
import { useContainerWidth, useMergedRef } from "@/hooks";
import { cn } from "@/lib/utils";

import { usePageHeader } from "./page-header.context";
import type {
  PageHeaderAction,
  PageHeaderActionsProps,
  PageHeaderOverflowItem,
} from "./page-header.types";
import { actionsClass } from "./page-header.variants";

const WIDE = 720;

const reasonText = (action: PageHeaderAction): string | undefined =>
  typeof action.unavailable?.reason === "string"
    ? action.unavailable.reason
    : undefined;

/** One action as a real `Button` (also the condensed header's primary). */
export function ActionButton({
  action,
  variant,
  disabled = false,
}: {
  action: PageHeaderAction;
  variant: "primary" | "secondary";
  disabled?: boolean;
}): ReactNode {
  const { unavailable, leading, loading, label } = action;
  if (action.href !== undefined && !unavailable) {
    return (
      <Button asChild variant={variant} disabled={disabled}>
        <a href={action.href}>
          {leading}
          {label}
        </a>
      </Button>
    );
  }
  return (
    <Button
      variant={variant}
      leading={leading}
      loading={loading}
      disabled={disabled}
      unavailable={unavailable}
      onClick={action.onSelect}
    >
      {label}
    </Button>
  );
}

function MenuItem({
  item,
  danger,
}: {
  item: PageHeaderOverflowItem;
  danger: boolean;
}) {
  const reason = reasonText(item);
  const common = {
    icon: item.leading,
    variant: danger ? ("danger" as const) : ("default" as const),
    textValue: item.label,
    "data-action": item.id,
  };
  if (item.href !== undefined && !item.unavailable) {
    return (
      <DropdownMenuItem asChild {...common}>
        <a href={item.href}>{item.label}</a>
      </DropdownMenuItem>
    );
  }
  return (
    <DropdownMenuItem
      {...common}
      unavailable={
        item.unavailable && reason !== undefined ? { reason } : undefined
      }
      onSelect={() => {
        void item.onSelect?.();
      }}
    >
      {item.label}
    </DropdownMenuItem>
  );
}

function MoreMenu({
  items,
  disabled,
}: {
  items: readonly PageHeaderOverflowItem[];
  disabled: boolean;
}) {
  const { messages } = usePageHeader("PageHeaderActions");
  const name = messages.moreActionsLabel;
  const firstDanger = items.findIndex((item) => item.danger);
  return (
    <DropdownMenu>
      <Tooltip kind="name">
        <TooltipTrigger>
          <DropdownMenuTrigger asChild>
            <button
              type="button"
              data-slot="page-header-more"
              aria-label={name}
              disabled={disabled}
              className={cn(
                buttonVariants({ variant: "secondary" }),
                "size-control min-w-0 px-0",
              )}
            >
              <Icon name="more" size={16} />
            </button>
          </DropdownMenuTrigger>
        </TooltipTrigger>
        <TooltipContent>{name}</TooltipContent>
      </Tooltip>
      <DropdownMenuContent
        align="end"
        onCloseAutoFocus={() => {
          suppressTooltipFocus();
        }}
      >
        {items.map((item, index) => (
          <Fragment key={item.id}>
            {index === firstDanger && index > 0 ? (
              <DropdownMenuSeparator />
            ) : null}
            <MenuItem item={item} danger={item.danger === true} />
          </Fragment>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** Data-driven (PGH-02, PGH-03): 1 primary, 0 to 2 secondary, overflow. Secondaries fold into the menu under cq-md. */
export function PageHeaderActions({
  primary,
  secondary = [],
  overflow = [],
  className,
  ref,
  ...rest
}: PageHeaderActionsProps) {
  const { status } = usePageHeader("PageHeaderActions");
  const { ref: vpRef, width } = useContainerWidth("vp");
  const merged = useMergedRef<HTMLDivElement>(vpRef, ref);
  const wide = width === null || width >= WIDE;
  if (status === "error") return null;
  const off = status === "loading";
  const menu: readonly PageHeaderOverflowItem[] = wide
    ? overflow
    : [...secondary, ...overflow];
  return (
    <div
      data-slot="page-header-actions"
      {...rest}
      ref={merged}
      className={cn(actionsClass, className)}
    >
      {wide
        ? secondary.map((action) => (
            <ActionButton
              key={action.id}
              action={action}
              variant="secondary"
              disabled={off}
            />
          ))
        : null}
      {primary ? (
        <ActionButton action={primary} variant="primary" disabled={off} />
      ) : null}
      {menu.length > 0 ? <MoreMenu items={menu} disabled={off} /> : null}
    </div>
  );
}
