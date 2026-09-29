import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { StickyRegion, isShortViewport } from "@/components/sticky-regions";
import {
  useAnnounce,
  useContainerWidth,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { bulkBarMessages, type BulkBarMessages } from "./bulk-bar.messages";
import type {
  BulkAction,
  BulkActionContext,
  BulkBarProps,
  BulkSelection,
} from "./bulk-bar.types";
import {
  bulkBarBase,
  bulkBarBottom,
  bulkBarCount,
  bulkBarHeader,
  bulkBarLine,
  bulkBarLink,
} from "./bulk-bar.variants";

/** Container widths of BLK-06 (content box of the nearest `x-table`). */
export const BULK_BAR_BOTTOM_UNDER = 720;
export const BULK_BAR_ONE_ACTION_UNDER = 480;
/** At most one announcement per this many ms (BLK-02). */
export const BULK_BAR_ANNOUNCE_MS = 500;

const selectedTotal = (s: BulkSelection) =>
  s.mode === "rows" ? s.count : s.matchingTotal;

const contextOf = (s: BulkSelection): BulkActionContext =>
  s.mode === "rows"
    ? { scope: "rows", count: s.count }
    : {
        scope: "all-matching",
        count: s.matchingTotal,
        matchingTotal: s.matchingTotal,
      };

/** Data-driven bar for the rows a table has selected. Selection state belongs to the table. */
export function BulkBar(props: BulkBarProps): ReactNode {
  const {
    selection,
    focusTargetRef,
    escapeScopeRef,
    resetKey,
    onClear,
    messages,
  } = props;
  const count = selectedTotal(selection);
  const text = {
    ...bulkBarMessages,
    ...messages,
  } satisfies BulkBarMessages;
  const label =
    selection.mode === "all-matching"
      ? text.allSelectedCount(selection.matchingTotal)
      : text.selectedCount(selection.count);
  const announce = useAnnounce();
  const onClearRef = useRef(onClear);
  onClearRef.current = onClear;

  // BLK-08: focus goes to the header checkbox in the commit that removes the bar.
  const previous = useRef(count);
  useLayoutEffect(() => {
    if (previous.current >= 1 && count < 1) focusTargetRef?.current?.focus();
    previous.current = count;
  }, [count, focusTargetRef]);

  // BLK-02: trailing debounce, one polite announcement per 500 ms.
  useEffect(() => {
    if (count < 1) return;
    const timer = setTimeout(
      () => announce(label, { politeness: "polite", key: "bulk-bar:count" }),
      BULK_BAR_ANNOUNCE_MS,
    );
    return () => clearTimeout(timer);
  }, [count, label, announce]);

  // BLK-07: a new search, filter or sort clears the selection.
  const lastKey = useRef(resetKey);
  useEffect(() => {
    if (lastKey.current === resetKey) return;
    lastKey.current = resetKey;
    if (count >= 1) onClearRef.current();
  }, [resetKey, count]);

  // BLK-07: Escape inside the table scope (the bar handles its own).
  useEffect(() => {
    const scope = escapeScopeRef?.current;
    if (!scope || count < 1) return;
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      const target = event.target;
      if (target instanceof Element && target.closest('[data-slot="bulk-bar"]'))
        return;
      onClearRef.current();
    };
    scope.addEventListener("keydown", onKey);
    return () => scope.removeEventListener("keydown", onKey);
  }, [escapeScopeRef, count]);

  if (count < 1) return null;
  return <BulkBarBody {...props} text={text} label={label} />;
}

/** Viewport under 500px tall, or a `data-short` ancestor set by the shell (BLK-06). */
function useShortViewport(node: HTMLElement | null): boolean {
  const [short, setShort] = useState(() => isShortViewport(window.innerHeight));
  useEffect(() => {
    const read = () =>
      setShort(
        isShortViewport(window.innerHeight) ||
          node?.closest("[data-short]") != null,
      );
    read();
    window.addEventListener("resize", read);
    return () => window.removeEventListener("resize", read);
  }, [node]);
  return short;
}

type BodyProps = BulkBarProps & { text: BulkBarMessages; label: string };

function BulkBarBody({
  selection,
  loadedCount,
  actions,
  overflow = [],
  headerCheckbox,
  selectAllLabel,
  allMatchingLabel,
  busyActionId = null,
  onClear,
  onSelectAllMatching,
  resetKey: _resetKey,
  focusTargetRef: _focusTargetRef,
  escapeScopeRef: _escapeScopeRef,
  messages: _messages,
  text,
  label,
  "aria-label": ariaLabel,
  className,
  ref,
  onKeyDown,
  ...rest
}: BodyProps): ReactNode {
  void _resetKey;
  void _focusTargetRef;
  void _escapeScopeRef;
  void _messages;
  const { ref: widthRef, width } = useContainerWidth("x-table");
  const [node, setNode] = useState<HTMLElement | null>(null);
  const short = useShortViewport(node);
  const merged = useMergedRef<HTMLDivElement>(widthRef, setNode, ref);

  const bottom = short || (width !== null && width < BULK_BAR_BOTTOM_UNDER);
  const single = width !== null && width < BULK_BAR_ONE_ACTION_UNDER;
  const ctx = contextOf(selection);
  const total = selectedTotal(selection);

  const destructive = [...actions, ...overflow].filter(
    (a) => a.kind === "destructive",
  ).length;
  useEffect(() => {
    if (destructive > 1)
      warnOnce(
        "bulk-bar:destructive",
        "A bulk bar offers at most one destructive action (BLK-04).",
      );
  }, [destructive]);

  const visible = single ? actions.slice(0, 1) : actions;
  const menu = single ? [...actions.slice(1), ...overflow] : overflow;

  const matching = selection.matchingTotal ?? 0;
  const offered =
    selection.mode === "rows" &&
    matching > loadedCount &&
    selection.count === loadedCount &&
    selectAllLabel !== undefined &&
    onSelectAllMatching !== undefined;
  const allMode = selection.mode === "all-matching";
  const showClear = allMode || headerCheckbox === undefined;

  const link = (name: string, onClick: () => void, slot: string) => (
    <button
      type="button"
      data-slot={slot}
      className={bulkBarLink}
      onClick={onClick}
    >
      {name}
    </button>
  );
  const selectAll = offered
    ? link(
        selectAllLabel(matching),
        () => onSelectAllMatching(),
        "bulk-bar-select-all",
      )
    : null;
  const clear = showClear
    ? link(text.clearSelectionLabel, onClear, "bulk-bar-clear")
    : null;
  const offer = allMode ? clear : selectAll;
  const note =
    bottom && (offered || allMode) ? (
      <span data-slot="bulk-bar-note" className={bulkBarLine}>
        {allMode
          ? (allMatchingLabel?.(selection.matchingTotal) ?? "")
          : text.pageOfTotal(selection.count, matching)}{" "}
        {allMode ? clear : selectAll}
      </span>
    ) : null;
  // Outside the note, the clear link stays in the row for non-all modes without a checkbox.
  const rowClear = !allMode && showClear ? clear : null;

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(event);
    if (
      event.key === "Escape" &&
      !event.defaultPrevented &&
      event.currentTarget.contains(event.target as Node)
    )
      onClear();
  };

  const busy = busyActionId !== null;
  const run = (action: BulkAction) => {
    if (action.kind === "destructive") return action.onRequestConfirm(ctx);
    return action.onSelect(ctx);
  };

  return (
    <StickyRegion
      kind={bottom ? "bottom-bar" : "column-header"}
      ref={merged}
      role="toolbar"
      aria-label={ariaLabel ?? text.groupLabel}
      data-slot="bulk-bar"
      data-variant={bottom ? "bottom" : "header"}
      data-loading={busy ? "" : undefined}
      aria-busy={busy ? true : undefined}
      className={cn(
        bulkBarBase,
        bottom ? bulkBarBottom : bulkBarHeader,
        className,
      )}
      onKeyDown={handleKeyDown}
      {...rest}
    >
      {headerCheckbox}
      <span data-slot="bulk-bar-count" className={bulkBarCount}>
        {label}
      </span>
      {bottom ? rowClear : (offer ?? rowClear)}
      <span aria-hidden="true" className="min-w-0 flex-1" />
      <div className="flex items-center gap-2">
        {visible.map((action) => {
          const mine = busyActionId === action.id;
          const other = busy && !mine;
          return (
            <span
              key={action.id}
              data-slot="bulk-bar-action"
              className="contents"
            >
              <Button
                variant={action.kind === "destructive" ? "danger" : "secondary"}
                loading={mine || undefined}
                leading={
                  mine ? (
                    <span aria-hidden="true" className="size-4" />
                  ) : undefined
                }
                unavailable={action.unavailable}
                className="min-w-0"
                aria-disabled={other ? true : undefined}
                data-disabled={other ? "" : undefined}
                onClick={other ? undefined : () => run(action)}
              >
                {action.showCount
                  ? text.actionWithCount(action.label, total)
                  : action.label}
              </Button>
            </span>
          );
        })}
        {menu.length > 0 ? (
          <span data-slot="bulk-bar-overflow" className="contents">
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  aria-label={text.moreLabel}
                  className="size-control min-w-0 px-0"
                >
                  <Icon name="more" size={16} />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" side={bottom ? "top" : "bottom"}>
                {menu.map((action) => (
                  <DropdownMenuItem
                    key={action.id}
                    variant={
                      action.kind === "destructive" ? "danger" : "default"
                    }
                    unavailable={
                      action.unavailable &&
                      typeof action.unavailable.reason === "string"
                        ? { reason: action.unavailable.reason }
                        : undefined
                    }
                    onSelect={() => {
                      void run(action);
                    }}
                  >
                    {action.showCount
                      ? text.actionWithCount(action.label, total)
                      : action.label}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          </span>
        ) : null}
      </div>
      {note}
    </StickyRegion>
  );
}
