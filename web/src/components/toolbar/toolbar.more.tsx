import type { ReactElement, ReactNode } from "react";

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";

import { ToolbarPartCtx, type ToolbarPartContext } from "./toolbar.context";
import type { ToolbarMessages } from "./toolbar.messages";
import type { ToolbarActionItem } from "./toolbar.types";

type MoreProps = {
  sort: ReactElement | null;
  actions: readonly ToolbarActionItem[];
  messages: ToolbarMessages;
  base: ToolbarPartContext;
  disabled: boolean;
};

const reason = (item: ToolbarActionItem) =>
  typeof item.unavailable?.reason === "string"
    ? { reason: item.unavailable.reason }
    : item.unavailable
      ? { reason: item.label }
      : undefined;

/** `More`: an icon button and a menu holding what no longer fits (fragment 4). */
export function ToolbarMore({
  sort,
  actions,
  messages,
  base,
  disabled,
}: MoreProps): ReactNode {
  return (
    <DropdownMenu>
      <span data-slot="toolbar-more" className="inline-flex shrink-0">
        <DropdownMenuTrigger asChild>
          <IconButton aria-label={messages.moreLabel} disabled={disabled}>
            <Icon name="more" size={16} />
          </IconButton>
        </DropdownMenuTrigger>
      </span>
      <DropdownMenuContent align="end">
        {sort ? (
          <ToolbarPartCtx.Provider value={{ ...base, placement: "more" }}>
            {sort}
          </ToolbarPartCtx.Provider>
        ) : null}
        {sort && actions.length > 0 ? <DropdownMenuSeparator /> : null}
        {actions.map((item) =>
          item.href !== undefined ? (
            <DropdownMenuItem
              key={item.id}
              asChild
              icon={item.leading}
              unavailable={reason(item)}
            >
              <a href={item.href}>{item.label}</a>
            </DropdownMenuItem>
          ) : (
            <DropdownMenuItem
              key={item.id}
              icon={item.leading}
              unavailable={reason(item)}
              onSelect={() => {
                void item.onSelect?.();
              }}
            >
              {item.label}
            </DropdownMenuItem>
          ),
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
