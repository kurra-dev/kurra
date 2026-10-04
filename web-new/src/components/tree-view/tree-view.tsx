import {
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
} from "react";
import { useVirtualizer, defaultRangeExtractor } from "@tanstack/react-virtual";

import { CountBadge } from "@/components/count-badge";
import { Icon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { VerdictPill, type VerdictPillProps } from "@/components/verdict-pill";
import {
  useCoarsePointer,
  useControllableState,
  useDelayedFlag,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { TreeContext, useTreeContext } from "./tree-view-context";
import {
  KEY_MAP,
  TYPE_AHEAD_RESET_MS,
  typeAhead,
  type KeyAction,
} from "./tree-view.keys";
import {
  pluralUnit,
  trailingText,
  useTreeMessages,
} from "./tree-view.messages";
import {
  LAZY_PAGE,
  VIRTUALIZE_ABOVE,
  ancestors,
  buildRows,
  itemsOf,
  linearize,
  nodesFromChildren,
  type ExtraRow,
  type FlatRow,
  type ItemRow,
} from "./tree-view.model";
import { TreeTimingContext } from "./tree-view.timing";
import type { TreeProps } from "./tree-view.types";
import {
  chevronClass,
  countClass,
  dotClass,
  itemClass,
  itemVirtualClass,
  labelClass,
  listClass,
  listVirtualClass,
  markerClass,
  messageRowClass,
  retryClass,
  rootClass,
  rootVirtualClass,
  rowClass,
  skeletonRowClass,
  textCellClass,
  textClass,
  trailClass,
  unitClass,
  versionClass,
  zoneClass,
} from "./tree-view.variants";

const levelStyle = (level: number) =>
  ({ "--x-tree-level": level }) as CSSProperties;

function TreeLabel({ label, version }: { label: string; version?: string }) {
  const full = version ? `${label} ${version}` : label;
  return (
    <span data-slot="tree-item-label" data-t={full} className={labelClass}>
      <span className={textCellClass}>
        <Tooltip kind="truncated" route="detail">
          <TooltipTrigger>
            {/* tabIndex -1 keeps the tree one tab stop (TRE-03) */}
            <span
              data-slot="tree-item-text"
              tabIndex={-1}
              className={textClass}
            >
              {label}
              {version ? (
                <>
                  {" "}
                  <span className={versionClass}>{version}</span>
                </>
              ) : null}
            </span>
          </TooltipTrigger>
          <TooltipContent mono>{full}</TooltipContent>
        </Tooltip>
      </span>
    </span>
  );
}

function Trailing({ row }: { row: ItemRow }) {
  const t = row.node.trailing;
  if (!t) return null;
  return (
    <span data-slot="tree-item-trailing" className={trailClass}>
      {t.kind === "verdict" ? (
        // The reason sits in the details area (TRE-08), so the pill carries none.
        <VerdictPill
          {...({ verdict: t.verdict, reason: null } as VerdictPillProps)}
        />
      ) : (
        <>
          <CountBadge count={t.count} className={countClass} />
          <span className={unitClass}>{pluralUnit(t.count, t.unit)}</span>
        </>
      )}
    </span>
  );
}

function SkeletonBars({ level, count }: { level: number; count: number }) {
  return (
    <>
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className={skeletonRowClass} style={levelStyle(level)}>
          <Skeleton
            className="h-4"
            style={{ width: i % 2 === 0 ? "56%" : "40%" }}
          />
        </div>
      ))}
    </>
  );
}

const skeletonCount = (parent: ExtraRow["parent"]) =>
  Math.min(3, Math.max(1, parent.childCount ?? 2));

/** Nested form: one `li` per bar inside the parent's group. */
function SkeletonRows({ row }: { row: ExtraRow }) {
  return (
    <li
      role="none"
      aria-hidden="true"
      data-slot="tree-skeleton"
      className={listClass}
    >
      <SkeletonBars level={row.level} count={skeletonCount(row.parent)} />
    </li>
  );
}

function MessageRow({ row, ...li }: { row: ExtraRow } & LiExtras) {
  const { messages } = useTreeContext();
  const err = row.parent.childrenError;
  return (
    <li role="none" data-slot="tree-message" {...li}>
      <div className={messageRowClass} style={levelStyle(row.level)}>
        <span>{err?.message}</span>
        <button type="button" className={retryClass} onClick={err?.onRetry}>
          {messages.retryLabel}
        </button>
      </div>
    </li>
  );
}

type LiExtras = {
  ref?: (el: HTMLLIElement | null) => void;
  style?: CSSProperties;
  className?: string;
  "data-index"?: number;
};

function VirtualSkeleton({ row, ...li }: { row: ExtraRow } & LiExtras) {
  const timing = useContext(TreeTimingContext);
  const shown = useDelayedFlag(true, timing);
  return (
    <li role="none" aria-hidden="true" data-slot="tree-skeleton" {...li}>
      {shown ? (
        <SkeletonBars level={row.level} count={skeletonCount(row.parent)} />
      ) : null}
    </li>
  );
}

type ItemViewProps = {
  row: ItemRow;
  style?: CSSProperties;
  index?: number;
};

function TreeItemView({ row, style, index }: ItemViewProps) {
  const ctx = useTreeContext();
  const timing = useContext(TreeTimingContext);
  const { node } = row;
  const { itemProps, unavailable, childrenStatus, trailing } = node;
  const {
    className,
    style: itemStyle,
    ref: itemRef,
    ...liProps
  } = itemProps ?? {};
  const reasonId = useId();
  const rowEl = useRef<HTMLDivElement>(null);

  const loading = childrenStatus === "loading";
  const shown = useDelayedFlag(loading, timing);
  const busy = loading || shown;
  const selected = ctx.selectable && ctx.selectedId === row.id;
  const active = ctx.activeId === row.id;
  const reason =
    unavailable && typeof unavailable.reason === "string"
      ? unavailable.reason
      : undefined;

  const register = useCallback(
    (el: HTMLLIElement | null) => ctx.register(row.id, el),
    [ctx, row.id],
  );
  const ref = useMergedRef<HTMLLIElement>(register, ctx.measure, itemRef);

  const { requestLoad, forgetLoads } = ctx;
  const lazyUnloaded =
    row.expanded && node.hasChildren === true && node.children === undefined;
  useEffect(() => {
    if (lazyUnloaded && !loading && childrenStatus !== "error") {
      requestLoad(row.id, 0);
    }
  }, [lazyUnloaded, loading, childrenStatus, requestLoad, row.id]);
  useEffect(() => {
    if (childrenStatus === "error") forgetLoads(row.id);
  }, [childrenStatus, forgetLoads, row.id]);

  const sentinel = row.sentinelOf;
  useEffect(() => {
    if (!sentinel) return;
    const el = rowEl.current;
    if (!el) return;
    if (typeof IntersectionObserver === "undefined") {
      requestLoad(sentinel.id, sentinel.offset);
      return;
    }
    const io = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) {
        requestLoad(sentinel.id, sentinel.offset);
      }
    });
    io.observe(el);
    return () => io.disconnect();
  }, [sentinel, requestLoad]);

  const name = ctx.messages.itemLabel({
    label: node.label,
    ...(node.version !== undefined ? { version: node.version } : {}),
    ...(trailing
      ? { trailing: trailingText(trailing, ctx.messages) ?? "" }
      : {}),
  });

  const mark = (on: boolean) => (on ? "" : undefined);
  const li = (
    <li
      {...liProps}
      ref={ref}
      role="treeitem"
      tabIndex={active ? 0 : -1}
      aria-level={row.level}
      aria-setsize={row.setSize}
      aria-posinset={row.posInSet}
      aria-expanded={row.parent ? row.expanded : undefined}
      aria-selected={ctx.selectable ? selected : undefined}
      aria-disabled={unavailable ? true : undefined}
      aria-busy={busy ? true : undefined}
      aria-label={name}
      aria-describedby={reason ? reasonId : undefined}
      data-slot="tree-item"
      data-id={row.id}
      data-index={index}
      data-state={
        row.parent ? (row.expanded ? "expanded" : "collapsed") : undefined
      }
      data-selected={mark(selected)}
      data-unavailable={mark(!!unavailable)}
      data-disabled={mark(!!unavailable)}
      data-loading={mark(loading)}
      className={cn(itemClass, ctx.virtual && itemVirtualClass, className)}
      style={{ ...levelStyle(row.level), ...style, ...itemStyle }}
    >
      <div
        ref={rowEl}
        data-slot="tree-item-row"
        data-selected={mark(selected)}
        data-open={mark(row.expanded)}
        data-unavailable={mark(!!unavailable)}
        data-trail={mark(!!trailing)}
        className={rowClass}
      >
        {row.level >= 7 ? (
          <span
            aria-hidden="true"
            data-slot="tree-item-depth"
            className={markerClass(row.level)}
          >
            {ctx.messages.depthMarker(row.level)}
          </span>
        ) : null}
        <span
          aria-hidden="true"
          data-slot="tree-item-chevron"
          className={zoneClass}
        >
          {row.parent ? (
            shown ? (
              <Icon
                name="spinner"
                className="animate-spin duration-spin motion-reduce:animate-none"
              />
            ) : (
              <Icon name="chevron-right" className={chevronClass} />
            )
          ) : (
            <span className={dotClass} />
          )}
        </span>
        <TreeLabel
          label={node.label}
          {...(node.version ? { version: node.version } : {})}
        />
        <Trailing row={row} />
        {reason ? (
          <span id={reasonId} className="sr-only">
            {reason}
          </span>
        ) : null}
      </div>
      {!ctx.virtual && row.expanded ? (
        <ul
          role="group"
          data-slot="tree-group"
          aria-busy={busy ? true : undefined}
          className={listClass}
        >
          {row.kids.map((kid) =>
            kid.kind === "item" ? (
              <TreeItemView key={kid.id} row={kid} />
            ) : kid.kind === "skeleton" ? (
              shown ? (
                <SkeletonRows key={kid.key} row={kid} />
              ) : null
            ) : (
              <MessageRow key={kid.key} row={kid} />
            ),
          )}
        </ul>
      ) : null}
    </li>
  );

  if (reason) {
    return (
      <Tooltip kind="explanation" describedBy="never">
        <TooltipTrigger>{li}</TooltipTrigger>
        <TooltipContent>{reason}</TooltipContent>
      </Tooltip>
    );
  }
  return li;
}

export function Tree({
  nodes: nodesProp,
  children,
  density,
  selectionMode = "single",
  selected: selectedProp,
  defaultSelected,
  onSelectedChange,
  expanded: expandedProp,
  defaultExpanded,
  onExpandedChange,
  onLoadChildren,
  rootCount,
  messages,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledby,
  className,
  style,
  ref,
  ...rest
}: TreeProps) {
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef(own, ref);
  const defaultMessages = useTreeMessages();
  const m = useMemo(
    () => ({ ...defaultMessages, ...messages }),
    [defaultMessages, messages],
  );
  const selectable = selectionMode === "single";
  const coarse = useCoarsePointer();

  const [selectedIds, setSelectedIds] = useControllableState<readonly string[]>(
    {
      value: selectedProp,
      defaultValue: defaultSelected,
      fallback: [],
      onChange: onSelectedChange,
      // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing prop name used in warnings
      name: "Tree selected",
    },
  );
  const [expandedIds, setExpandedIds] = useControllableState<readonly string[]>(
    {
      value: expandedProp,
      defaultValue: defaultExpanded,
      fallback: [],
      onChange: onExpandedChange,
      // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing prop name used in warnings
      name: "Tree expanded",
    },
  );
  const [activeId, setActiveId] = useState<string | undefined>(undefined);

  const nodes = useMemo(
    () => nodesProp ?? nodesFromChildren(children),
    [nodesProp, children],
  );
  const expandedSet = useMemo(() => new Set(expandedIds), [expandedIds]);
  const rows = useMemo(
    () => buildRows(nodes, expandedSet, rootCount ?? nodes.length),
    [nodes, expandedSet, rootCount],
  );
  const flat = useMemo(() => linearize(rows), [rows]);
  const items = useMemo(() => itemsOf(flat), [flat]);
  const virtual = flat.length > VIRTUALIZE_ABOVE;

  const selectedId = selectable ? selectedIds[0] : undefined;
  const effectiveActive = useMemo(() => {
    const has = (id: string | undefined) =>
      id !== undefined && items.some((r) => r.id === id);
    if (has(activeId)) return activeId;
    if (has(selectedId)) return selectedId;
    return items[0]?.id;
  }, [activeId, selectedId, items]);

  const els = useRef(new Map<string, HTMLLIElement>());
  const register = useCallback((id: string, el: HTMLLIElement | null) => {
    if (el) els.current.set(id, el);
    else els.current.delete(id);
  }, []);

  // Loading requests (TRE-17): one per parent and offset until the branch errors.
  const requested = useRef(new Set<string>());
  const onLoad = useRef(onLoadChildren);
  onLoad.current = onLoadChildren;
  const requestLoad = useCallback((id: string, offset: number) => {
    const key = `${id}\u0000${offset}`;
    if (requested.current.has(key)) return;
    requested.current.add(key);
    void Promise.resolve(
      onLoad.current?.({ id, offset, limit: LAZY_PAGE }),
    ).catch(() => undefined);
  }, []);
  const forgetLoads = useCallback((id: string) => {
    for (const key of [...requested.current]) {
      if (key.startsWith(`${id}\u0000`)) requested.current.delete(key);
    }
  }, []);

  const virtualizer = useVirtualizer({
    count: virtual ? flat.length : 0,
    getScrollElement: () => own.current,
    estimateSize: () => (coarse ? 52 : density === "compact" ? 36 : 44),
    gap: 4,
    overscan: 8,
    enabled: virtual,
    getItemKey: (i) => {
      const r = flat[i];
      return r ? (r.kind === "item" ? r.id : r.key) : i;
    },
    rangeExtractor: (range) => {
      const base = defaultRangeExtractor(range);
      const at = flat.findIndex(
        (r) => r.kind === "item" && r.id === effectiveActive,
      );
      return at >= 0 && !base.includes(at)
        ? [...base, at].sort((a, b) => a - b)
        : base;
    },
  });

  const pendingFocus = useRef<string | undefined>(undefined);
  const focusItem = useCallback(
    (id: string) => {
      setActiveId(id);
      const el = els.current.get(id);
      if (el) {
        el.focus();
        return;
      }
      pendingFocus.current = id;
      const at = flat.findIndex((r) => r.kind === "item" && r.id === id);
      if (at >= 0) virtualizer.scrollToIndex(at);
    },
    [flat, virtualizer],
  );
  useLayoutEffect(() => {
    const id = pendingFocus.current;
    if (id === undefined) return;
    const el = els.current.get(id);
    if (el) {
      pendingFocus.current = undefined;
      el.focus();
    }
  });

  const setOpen = useCallback(
    (id: string, open: boolean) => {
      setExpandedIds((prev) => {
        const has = prev.includes(id);
        if (open) return has ? prev : [...prev, id];
        return has ? prev.filter((x) => x !== id) : prev;
      });
      if (!open) {
        // A collapsed branch hides the focused item: rove to the branch (APG).
        if (activeId !== undefined && ancestors(items, activeId).includes(id)) {
          setActiveId(id);
        }
      }
    },
    [setExpandedIds, activeId, items],
  );

  const select = useCallback(
    (row: ItemRow) => {
      if (!selectable || row.node.unavailable) return;
      if (selectedId === row.id) return;
      setSelectedIds([row.id]);
    },
    [selectable, selectedId, setSelectedIds],
  );

  const run = (action: KeyAction, row: ItemRow) => {
    if (!action) return;
    switch (action.type) {
      case "focus":
        focusItem(action.id);
        break;
      case "expand":
        setOpen(action.id, true);
        break;
      case "collapse":
        setOpen(action.id, false);
        break;
      case "select":
        select(row);
        break;
      case "expand-siblings": {
        const ids = items
          .filter((r) => r.parentId === row.parentId && r.parent)
          .map((r) => r.id);
        setExpandedIds((prev) => [
          ...prev,
          ...ids.filter((id) => !prev.includes(id)),
        ]);
        break;
      }
    }
  };

  const buffer = useRef("");
  const bufferTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(bufferTimer.current), []);

  const rowOf = (target: EventTarget | null) => {
    const li = (target as Element | null)?.closest<HTMLElement>(
      '[role="treeitem"]',
    );
    return li ? items.find((r) => r.id === li.dataset.id) : undefined;
  };

  const onKeyDown = (event: KeyboardEvent<HTMLUListElement>) => {
    const target = event.target as HTMLElement;
    if (target.getAttribute("role") !== "treeitem") return;
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    const row = rowOf(target);
    if (!row) return;
    const index = items.indexOf(row);
    const handler = KEY_MAP[event.key];
    if (handler) {
      event.preventDefault();
      run(handler({ items, index, item: row }), row);
      return;
    }
    if (event.key.length === 1) {
      buffer.current += event.key;
      clearTimeout(bufferTimer.current);
      bufferTimer.current = setTimeout(() => {
        buffer.current = "";
      }, TYPE_AHEAD_RESET_MS);
      const id = typeAhead(items, index, buffer.current);
      if (id) focusItem(id);
    }
  };

  const onFocus = (event: FocusEvent<HTMLUListElement>) => {
    const target = event.target as HTMLElement;
    if (target.getAttribute("role") === "treeitem" && target.dataset.id) {
      setActiveId(target.dataset.id);
    }
  };

  const onClick = (event: MouseEvent<HTMLUListElement>) => {
    const target = event.target as HTMLElement;
    if (!target.closest('[data-slot="tree-item-row"]')) return;
    const row = rowOf(target);
    if (!row) return;
    els.current.get(row.id)?.focus({ preventScroll: true });
    if (target.closest('[data-slot="tree-item-chevron"]') && row.parent) {
      setOpen(row.id, !row.expanded);
    } else {
      select(row);
    }
  };

  const onDoubleClick = (event: MouseEvent<HTMLUListElement>) => {
    const target = event.target as HTMLElement;
    if (!target.closest('[data-slot="tree-item-row"]')) return;
    const row = rowOf(target);
    if (row?.parent) setOpen(row.id, !row.expanded);
  };

  // Dev warnings (TRE-08, TRE-09, TRE-20).
  useEffect(() => {
    const root = own.current;
    if (!root) return;
    if (root.parentElement?.closest('[role="tree"]')) {
      warnOnce("tree-nested", "A tree inside a tree (TRE-20).");
    }
    if (root.closest('table, [role="table"], [role="grid"]')) {
      warnOnce("tree-in-table", "A tree inside a table (TRE-20).");
    }
    if (
      root.parentElement?.querySelectorAll(':scope > [data-slot="tree"]')
        .length !== 1
    ) {
      warnOnce("tree-second", "More than one tree in one panel (TRE-20).");
    }
  });
  useEffect(() => {
    for (const r of items) {
      const n = r.node as Record<string, unknown>;
      const t = n["trailing"] as Record<string, unknown> | undefined;
      if (t && "verdict" in t && "count" in t) {
        warnOnce(
          "tree-verdict-count",
          "A node with a verdict and a count; one trailing item only (TRE-08, TRE-09).",
        );
      }
      if (
        ["license", "size", "ecosystem", "date", "actions"].some((k) => k in n)
      ) {
        warnOnce(
          "tree-extra-parts",
          "A row carries more than a label and one trailing item (TRE-08).",
        );
      }
    }
    if (children !== undefined && virtual) {
      warnOnce(
        "tree-jsx-size",
        "The JSX form does not virtualize; use `nodes` above 500 rows (TRE-17).",
      );
    }
  });

  const ctx = useMemo(
    () => ({
      selectable,
      selectedId,
      activeId: effectiveActive,
      messages: m,
      register,
      requestLoad,
      forgetLoads,
      virtual,
      measure: virtual ? virtualizer.measureElement : undefined,
    }),
    [
      selectable,
      selectedId,
      effectiveActive,
      m,
      register,
      requestLoad,
      forgetLoads,
      virtual,
      virtualizer.measureElement,
    ],
  );

  const name =
    ariaLabelledby !== undefined
      ? { "aria-labelledby": ariaLabelledby }
      : { "aria-label": ariaLabel };

  return (
    <TreeContext value={ctx}>
      <div
        {...rest}
        ref={merged}
        data-slot="tree"
        data-density={density}
        data-virtual={virtual ? "" : undefined}
        className={cn(rootClass, virtual && rootVirtualClass, className)}
        style={style}
      >
        <ul
          role="tree"
          data-slot="tree-list"
          {...name}
          onKeyDown={onKeyDown}
          onFocus={onFocus}
          onClick={onClick}
          onDoubleClick={onDoubleClick}
          className={virtual ? listVirtualClass : listClass}
          style={virtual ? { height: virtualizer.getTotalSize() } : undefined}
        >
          {virtual
            ? virtualizer.getVirtualItems().map((v) => {
                const r: FlatRow | undefined = flat[v.index];
                if (!r) return null;
                if (r.kind === "item") {
                  return (
                    <TreeItemView
                      key={r.id}
                      row={r}
                      index={v.index}
                      style={{ top: v.start }}
                    />
                  );
                }
                const extra = {
                  ref: virtualizer.measureElement,
                  "data-index": v.index,
                  className: itemVirtualClass,
                  style: { top: v.start },
                };
                return r.kind === "skeleton" ? (
                  <VirtualSkeleton key={r.key} row={r} {...extra} />
                ) : (
                  <MessageRow key={r.key} row={r} {...extra} />
                );
              })
            : rows.map((r) => <TreeItemView key={r.id} row={r} />)}
        </ul>
      </div>
    </TreeContext>
  );
}
