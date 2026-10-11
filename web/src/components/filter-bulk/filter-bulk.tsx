import {
  Children,
  isValidElement,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
} from "react";

import { BulkBar, type BulkAction } from "@/components/bulk-bar";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { isShortViewport } from "@/components/sticky-regions";
import { Toolbar } from "@/components/toolbar";
import { useToast } from "@/components/toast";
import { useContainerWidth, useControllableState, useMergedRef } from "@/hooks";
import { listFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import {
  FilterBulkCtx,
  useFilterBulkInternal,
  type FilterBulkInternal,
} from "./filter-bulk.context";
import { nounFor, useFilterBulkMessages } from "./filter-bulk.messages";
import type {
  BulkSelection,
  FilterBulkAction,
  FilterBulkProps,
  FilterBulkTablePartProps,
  FilterBulkTableProps,
  FilterBulkToolbarProps,
} from "./filter-bulk.types";

export const BULK_CONFIRM_THRESHOLD = 100;
/** Bar placement threshold on the root's content box (FBA-08). */
export const FILTER_BULK_DOCK_UNDER = 720;

const NONE: BulkSelection = { mode: "ids", ids: [] };
const NOOP_REF = () => undefined;
// One tenant, no cached items, no credential: the G-58 test lands on the one-click confirmation (FBA-06).
const ONE_CLICK_IMPACT = {
  tenantCount: 1,
  cachedItemCount: 0,
  credentialLastUsedAt: null,
} as const;
const FIRST_ROW_CHECKBOX =
  '[data-slot="filter-bulk-table"] [data-slot="table-row"] [role="checkbox"], [data-slot="filter-bulk-table"] [data-slot="table-row"] input[type="checkbox"]';

const idsOf = (s: BulkSelection, pageIds: readonly string[]) =>
  s.mode === "ids" ? s.ids : pageIds;

function useShort(node: HTMLElement | null): boolean {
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

/**
 * Filter, select, act on a list (FBA-01 to FBA-11). Compound: the caller arranges the toolbar, the bar and the
 * table region; this root owns the selection, the write, the confirmation and the Undo toast.
 */
export function FilterBulk(props: FilterBulkProps) {
  const {
    selection: selectionProp,
    defaultSelection,
    onSelectionChange,
    status = "ready",
    pageIds,
    total,
    resetKey,
    actions,
    perform,
    onUndone,
    onError,
    unavailable,
    confirmThreshold = BULK_CONFIRM_THRESHOLD,
    confirmFields,
    itemNoun,
    filtersSummary,
    messages: messagesProp,
    children,
    className,
    ref,
    onKeyDown,
    ...rest
  } = props;
  const defaultMessages = useFilterBulkMessages();
  const messages = useMemo(
    () => ({ ...defaultMessages, ...messagesProp }),
    [defaultMessages, messagesProp],
  );
  const toast = useToast();
  const threshold = Math.min(confirmThreshold, BULK_CONFIRM_THRESHOLD);

  const [selection, setSelection] = useControllableState<BulkSelection>({
    value: selectionProp,
    defaultValue: defaultSelection,
    fallback: NONE,
    onChange: onSelectionChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing prop name used in warnings
    name: "FilterBulk selection",
  });
  const count = selection.mode === "ids" ? selection.ids.length : total;

  const [applying, setApplying] = useState<FilterBulkAction | null>(null);
  const [confirming, setConfirming] = useState<FilterBulkAction | null>(null);
  const [failed, setFailed] = useState<FilterInternalFailed>(null);
  const [rootEl, setRootEl] = useState<HTMLDivElement | null>(null);
  const { ref: widthRef, width } = useContainerWidth("x-table");
  const merged = useMergedRef<HTMLDivElement>(setRootEl, widthRef, ref);
  const short = useShort(rootEl);
  const docked = short || (width !== null && width < FILTER_BULK_DOCK_UNDER);

  const latest = useRef({
    selection,
    pageIds,
    total,
    perform,
    onUndone,
    onError,
    messages,
    itemNoun,
    threshold,
    unavailable,
    failed,
    confirming,
    count,
  });
  latest.current = {
    selection,
    pageIds,
    total,
    perform,
    onUndone,
    onError,
    messages,
    itemNoun,
    threshold,
    unavailable,
    failed,
    confirming,
    count,
  };
  const mounted = useRef(true);
  // StrictMode mounts, unmounts and mounts again: the flag must come back on, or every result is dropped.
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const busy = useRef(false);
  const focusPending = useRef(false);
  const viaDialog = useRef(false);

  const clear = useCallback(() => {
    setFailed(null);
    setSelection(NONE);
  }, [setSelection]);

  // FBA-04: a new search, filter, sort or page size clears the selection; a page or cursor change does not.
  const lastKey = useRef(resetKey);
  useEffect(() => {
    if (lastKey.current === resetKey) return;
    lastKey.current = resetKey;
    setFailed(null);
    if (latest.current.count > 0) setSelection(NONE);
  }, [resetKey, setSelection]);

  // FBA-10: after applying, focus the table's first row checkbox (the bar is gone); a dialog gives focus back first.
  const focusFirstRow = useCallback(() => {
    if (!focusPending.current) return;
    focusPending.current = false;
    rootEl?.querySelector<HTMLElement>(FIRST_ROW_CHECKBOX)?.focus();
  }, [rootEl]);
  useEffect(() => {
    if (
      focusPending.current &&
      count === 0 &&
      !applying &&
      !confirming &&
      !viaDialog.current
    )
      focusFirstRow();
  }, [count, applying, confirming, focusFirstRow]);

  const execute = useCallback(
    async (action: FilterBulkAction, sel: BulkSelection) => {
      if (busy.current) return;
      busy.current = true;
      setApplying(action);
      setFailed(null);
      const l = latest.current;
      try {
        const result = await l.perform(action, sel);
        if (!mounted.current) return;
        const { messages: m, itemNoun: noun } = latest.current;
        const undoOf = (undo: () => Promise<void>) => ({
          label: m.undoLabel,
          onSelect: async () => {
            try {
              await undo();
              latest.current.onUndone?.(action);
            } catch (error) {
              latest.current.onError?.(error);
            }
          },
        });
        const applied = (changed: number, skipped: number) =>
          skipped > 0
            ? listFormat({ type: "unit" }).format([
                m.appliedToast(action.doneLabel, changed, noun),
                m.skippedToast(skipped, action.alreadyLabel),
              ])
            : m.appliedToast(action.doneLabel, changed, noun);
        if (result.status === "applied") {
          toast({
            tone: "success",
            message: applied(result.changed, result.skipped),
            action: undoOf(result.undo),
          });
          focusPending.current = true;
          setSelection(NONE);
        } else if (result.status === "unchanged") {
          toast({
            tone: "info",
            message: m.skippedToast(result.skipped, action.alreadyLabel),
          });
          focusPending.current = true;
          setSelection(NONE);
        } else {
          if (result.changed > 0 && result.undo)
            toast({
              tone: "success",
              message: applied(result.changed, 0),
              action: undoOf(result.undo),
            });
          setSelection({ mode: "ids", ids: result.failedIds });
          setFailed({
            action,
            count: result.failedIds.length,
            error: result.error,
          });
        }
      } catch (error) {
        latest.current.onError?.(error);
      } finally {
        busy.current = false;
        if (mounted.current) setApplying(null);
      }
    },
    [setSelection, toast],
  );

  const run = useCallback(
    (action: FilterBulkAction) => {
      const l = latest.current;
      if (l.unavailable || busy.current) return;
      if (
        action.confirm ||
        (l.selection.mode === "all-matching" && l.total > l.threshold)
      ) {
        viaDialog.current = true;
        setConfirming(action);
        return;
      }
      void execute(action, l.selection);
    },
    [execute],
  );

  const selectAllMatching = useCallback(() => {
    setSelection({ mode: "all-matching", total: latest.current.total });
  }, [setSelection]);

  const retry = useCallback(() => {
    const l = latest.current;
    if (l.failed) void execute(l.failed.action, l.selection);
  }, [execute]);

  const onTableSelected = useCallback(
    (ids: readonly string[]) => setSelection({ mode: "ids", ids }),
    [setSelection],
  );
  const tableProps: FilterBulkTableProps = {
    ref: NOOP_REF,
    selectionMode: "multiple",
    selected: idsOf(selection, pageIds),
    onSelectedChange: onTableSelected,
    status,
    "data-loading": applying ? "" : undefined,
  };

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    const target = event.target as HTMLElement;
    if (!rootEl?.contains(target)) return;
    const l = latest.current;
    if (event.key === "Escape") {
      if (l.count > 0 && !l.confirming) clear();
      return;
    }
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "a") {
      if (!target.closest('[data-slot="filter-bulk-table"]')) return;
      if (
        target.closest(
          'input:not([type="checkbox"]), textarea, select, [contenteditable="true"]',
        )
      )
        return;
      event.preventDefault();
      const sel = l.selection;
      if (sel.mode === "all-matching") return;
      const full =
        l.pageIds.length > 0 && l.pageIds.every((id) => sel.ids.includes(id));
      if (full && l.total > l.pageIds.length) selectAllMatching();
      else
        setSelection({
          mode: "ids",
          ids: [...sel.ids, ...l.pageIds.filter((id) => !sel.ids.includes(id))],
        });
    }
  };

  const ctx: FilterBulkInternal = {
    selection,
    count,
    applying: applying !== null,
    actionId: applying?.id ?? null,
    clear,
    docked,
    width,
    total,
    pageIds,
    itemNoun,
    messages,
    actions,
    unavailable,
    run,
    selectAllMatching,
    tableProps,
    failed: failed
      ? { action: failed.action, count: failed.count, error: failed.error }
      : null,
    retry,
  };

  // The docked bar follows the table in the DOM (Tab order); the inline bar precedes it.
  const parts = Children.toArray(children);
  const isBar = (node: ReactNode): node is ReactElement =>
    isValidElement(node) && node.type === FilterBulkBar;
  const ordered = docked
    ? [...parts.filter((p) => !isBar(p)), ...parts.filter(isBar)]
    : parts;

  const conf = confirming;
  return (
    <FilterBulkCtx value={ctx}>
      <div
        {...rest}
        ref={merged}
        data-slot="filter-bulk"
        data-loading={applying ? "" : undefined}
        aria-busy={applying ? true : undefined}
        onKeyDown={handleKeyDown}
        className={cn(
          "grid w-full min-w-0 grid-cols-1 gap-y-2 @container/x-table [&[data-loading]_[data-slot=table-body]]:text-fg-muted",
          className,
        )}
      >
        {ordered}
      </div>
      {conf ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setConfirming(null);
          }}
          title={messages.confirmTitle(conf.label, count, itemNoun)}
          effect={conf.effect}
          scope={filtersSummary}
          confirmLabel={messages.confirmLabel(conf.label, count, itemNoun)}
          target={{
            kind: "single",
            name: messages.confirmLabel(conf.label, count, itemNoun),
          }}
          impact={ONE_CLICK_IMPACT}
          fields={confirmFields?.(conf)}
          messages={{ cancelLabel: messages.cancelLabel }}
          onCloseAutoFocus={(event) => {
            viaDialog.current = false;
            if (!focusPending.current) return;
            event.preventDefault();
            focusFirstRow();
          }}
          onConfirm={() => execute(conf, latest.current.selection)}
        />
      ) : null}
    </FilterBulkCtx>
  );
}

type FilterInternalFailed = {
  action: FilterBulkAction;
  count: number;
  error: ReactNode;
} | null;

/** Search first, then at most four filters, then sort (FBA-01); hidden while an inline bar replaces it. */
export function FilterBulkToolbar({
  search,
  filters = [],
  moreFilters,
  sort,
  activeFilters,
  onClearFilters,
  showResultCount = true,
  className,
  ref,
  "aria-label": ariaLabel,
  "aria-labelledby": labelledBy,
  ...rest
}: FilterBulkToolbarProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useFilterBulkInternal("FilterBulkToolbar");
  const m = ctx.messages;
  const hidden = ctx.count > 0 && !ctx.docked && ctx.width !== null;
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  // The bar replaces the control row only; the applied chips stay (and stay operable, FBA-04).
  useEffect(() => {
    const row = own.current?.querySelector<HTMLElement>(
      '[data-slot="toolbar-row"]',
    );
    if (!row) return;
    row.toggleAttribute("inert", hidden);
    if (hidden) row.setAttribute("aria-hidden", "true");
    else row.removeAttribute("aria-hidden");
  }, [hidden]);
  return (
    <div
      ref={merged}
      data-slot="filter-bulk-toolbar"
      data-replaced={hidden ? "" : undefined}
      className={cn(
        "col-start-1 row-start-1 min-w-0 data-[replaced]:[&_[data-slot=toolbar-row]]:invisible",
        className,
      )}
    >
      <Toolbar
        {...rest}
        {...(labelledBy
          ? { "aria-labelledby": labelledBy }
          : { "aria-label": ariaLabel ?? m.filtersLabel })}
        density="compact"
        applied={activeFilters}
        onClearAll={onClearFilters}
        messages={{
          clearAllLabel: m.clearFiltersLabel,
          filtersDrawerTitle: m.moreFiltersLabel,
        }}
        scope={
          showResultCount ? (
            <span
              data-slot="filter-bulk-result-count"
              className="text-small-tabular text-fg-muted"
            >
              {ctx.total === 0
                ? m.noResults(nounFor(0, ctx.itemNoun))
                : m.resultCount(ctx.total, ctx.itemNoun)}
            </span>
          ) : undefined
        }
      >
        {search}
        {filters}
        {moreFilters}
        {sort}
      </Toolbar>
    </div>
  );
}

/** The bar of the selected rows: scope in words, verb-only actions, Clear (FBA-03, FBA-07). Empty when nothing is selected. */
export function FilterBulkBar({
  className,
  ...rest
}: Omit<React.ComponentProps<"div">, "children">) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useFilterBulkInternal("FilterBulkBar");
  const { messages: m, selection, count, total, pageIds } = ctx;
  const pageSet = new Set(pageIds);
  const onPage =
    selection.mode === "ids" && selection.ids.every((id) => pageSet.has(id));
  const noun = nounFor(total, ctx.itemNoun);
  const wide = ctx.width === null || ctx.width >= FILTER_BULK_DOCK_UNDER;

  const toBulk = (a: FilterBulkAction): BulkAction => {
    const shared = {
      id: a.id,
      label: a.label,
      unavailable: ctx.unavailable,
    };
    return a.variant === "danger"
      ? {
          ...shared,
          kind: "destructive",
          onRequestConfirm: () => ctx.run(a),
        }
      : { ...shared, kind: "reversible", onSelect: () => ctx.run(a) };
  };
  const pinned = ctx.actions.filter((a) => a.pinned);
  const inline = (
    wide ? ctx.actions : pinned.length > 0 ? pinned : ctx.actions.slice(0, 1)
  ).slice(0, 3);
  const overflow = ctx.actions.filter((a) => !inline.includes(a));
  if (count < 1 || inline.length === 0) return null;

  return (
    <BulkBar
      {...({ role: "region" } as object)}
      {...rest}
      data-slot="filter-bulk-bar"
      data-variant={ctx.docked ? "docked" : "inline"}
      className={cn(
        !ctx.docked && "col-start-1 row-start-1 self-start",
        className,
      )}
      selection={
        selection.mode === "all-matching"
          ? { mode: "all-matching", matchingTotal: total }
          : { mode: "rows", count, matchingTotal: total }
      }
      loadedCount={pageIds.length}
      actions={inline.map(toBulk) as [BulkAction]}
      overflow={overflow.map(toBulk)}
      busyActionId={ctx.actionId}
      onClear={ctx.clear}
      selectAllLabel={(n) => m.selectAllMatching(n, nounFor(n, ctx.itemNoun))}
      onSelectAllMatching={ctx.selectAllMatching}
      allMatchingLabel={() => ""}
      messages={{
        groupLabel: m.bulkRegionLabel,
        moreLabel: m.actionsLabel,
        clearSelectionLabel: m.clearSelection,
        selectedCount: onPage ? m.selectedOnPage : m.selectedAcrossPages,
        allSelectedCount: (t) => m.allMatchingSelected(t, noun),
      }}
    />
  );
}

/** The table region: failure alert, then whatever the caller renders with the selection props (Table, Pagination). */
export function FilterBulkTable({
  children,
  className,
  ...rest
}: FilterBulkTablePartProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useFilterBulkInternal("FilterBulkTable");
  const t = ctx.tableProps;
  const { failed, messages: m, itemNoun } = ctx;
  return (
    <div
      {...rest}
      data-slot="filter-bulk-table"
      className={cn("flex min-w-0 flex-col gap-2", className)}
    >
      {failed ? (
        <InlineAlert
          tone="error"
          insertion="after-action"
          title={m.failedAlert(failed.count, itemNoun)}
          action={{ label: m.retryLabel, onClick: ctx.retry }}
        >
          {failed.error}
        </InlineAlert>
      ) : null}
      {children(t)}
    </div>
  );
}
