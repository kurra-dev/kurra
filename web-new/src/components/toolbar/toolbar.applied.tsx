import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Tag, TagList } from "@/components/tag";

import type { ToolbarMessages } from "./toolbar.messages";
import type { AppliedFilter } from "./toolbar.types";

/** Chips shown before the rest fold into a `+N` chip (open question 7). */
export const APPLIED_VISIBLE = 6;

type AppliedProps = {
  applied: readonly AppliedFilter[];
  messages: ToolbarMessages;
  onClearAll: (() => void) | undefined;
  notify: () => void;
  className: string;
};

const CLEAR = "clear";

/** Removable chips and Clear all (TLB-04). Removing moves focus to the next chip, else Clear all, else search. */
export function ToolbarApplied({
  applied,
  messages,
  onClearAll,
  notify,
  className,
}: AppliedProps): ReactNode {
  const [expanded, setExpanded] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const pending = useRef<string | null>(null);
  const key = applied.map((a) => a.id).join("\n");

  useLayoutEffect(() => {
    const target = pending.current;
    if (target === null) return;
    pending.current = null;
    const list = root.current;
    const field = list
      ?.closest('[data-slot="toolbar"]')
      ?.querySelector<HTMLElement>('[data-slot="search-field"] input');
    const chip =
      target === CLEAR
        ? null
        : list?.querySelector<HTMLElement>(
            `[data-applied-id="${CSS.escape(target)}"] [data-slot="tag-remove"] button`,
          );
    (
      chip ??
      list?.querySelector<HTMLElement>(
        '[data-slot="toolbar-clear-all"] button',
      ) ??
      field
    )?.focus();
  }, [key]);

  const remove = (index: number) => {
    const item = applied[index];
    if (!item) return;
    pending.current = applied[index + 1]?.id ?? CLEAR;
    item.onRemove();
    notify();
  };

  const hidden = expanded ? 0 : Math.max(0, applied.length - APPLIED_VISIBLE);
  const clearAll = () => {
    pending.current = CLEAR;
    onClearAll?.();
    notify();
  };

  return (
    <TagList
      ref={root}
      aria-label={messages.appliedLabel}
      data-slot="toolbar-applied"
      max={expanded ? applied.length : APPLIED_VISIBLE}
      className={className}
      onKeyDown={(event) => {
        if (event.key !== "Backspace") return;
        const target = event.target as HTMLElement;
        if (!target.closest('[data-slot="tag-remove"]')) return;
        const id =
          target.closest<HTMLElement>("[data-applied-id]")?.dataset[
            "appliedId"
          ];
        const index = applied.findIndex((a) => a.id === id);
        if (index < 0) return;
        event.preventDefault();
        remove(index);
      }}
      overflow={
        hidden > 0 || applied.length >= 2 ? (
          <>
            {hidden > 0 ? (
              <Button
                variant="ghost"
                className="h-6 min-h-0 min-w-0"
                aria-label={messages.moreAppliedLabel(hidden)}
                onClick={() => setExpanded(true)}
              >
                {messages.moreAppliedText(hidden)}
              </Button>
            ) : null}
            {applied.length >= 2 ? (
              <span data-slot="toolbar-clear-all" className="inline-flex">
                <Button
                  variant="ghost"
                  className="h-6 min-h-0"
                  onClick={clearAll}
                >
                  {messages.clearAllLabel}
                </Button>
              </span>
            ) : null}
          </>
        ) : null
      }
    >
      {applied.map((item, index) => (
        <Tag
          key={item.id}
          variant="filter"
          label={item.label}
          data-applied-id={item.id}
          messages={{ removeLabel: messages.removeFilterLabel }}
          onRemove={() => remove(index)}
        />
      ))}
    </TagList>
  );
}
