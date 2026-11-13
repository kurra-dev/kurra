import {
  Children,
  Fragment,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from "react";
import { useVirtualizer } from "@tanstack/react-virtual";

import { InlineAlert } from "@/components/inline-alert";
import { Skeleton, useSkeleton } from "@/components/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  useControllableState,
  useMergedRef,
  useReducedMotion,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  ListContext,
  ListGroupContext,
  VirtualItemContext,
  type ListContextValue,
} from "./list-context";
import { useListMessages } from "./list.messages";
import { listItemVariants, listVariants } from "./list.variants";
import type {
  ListGroupProps,
  ListItemProps,
  ListProps,
  ListVariant,
} from "./list.types";

export type { ListGroupProps, ListItemProps, ListProps } from "./list.types";

const MAX_SKELETON_ROWS = 10;
const MAX_STATIC_ITEMS = 100;
const ESTIMATE: Record<ListVariant, number> = {
  "two-line": 64,
  "single-line": 44,
};

function Truncating({
  slot,
  className,
  mono = false,
  children,
}: {
  slot: string;
  className: string;
  mono?: boolean;
  children: ReactNode;
}) {
  const own = useRef<HTMLSpanElement>(null);
  const [text, setText] = useState("");
  useLayoutEffect(() => {
    setText(own.current?.textContent ?? "");
  }, [children]);
  // Hover only: the row is the keyboard target, so the cut text is not a tab stop (tabIndex -1).
  return (
    <Tooltip kind="truncated" route="detail">
      <TooltipTrigger>
        <span data-slot={slot} ref={own} tabIndex={-1} className={className}>
          {children}
        </span>
      </TooltipTrigger>
      <TooltipContent mono={mono}>{text}</TooltipContent>
    </Tooltip>
  );
}

const VERDICT_WORDS = /quarantined|blocked/i;

function isReason(node: ReactNode): boolean {
  return node !== undefined && node !== null && node !== false;
}

export function ListItem({
  id,
  leading,
  glyphLabel,
  secondary,
  meta,
  action,
  unavailable,
  onSelect,
  children,
  className,
  style,
  ref,
  onClick,
  onKeyDown,
  onFocus,
  ...props
}: ListItemProps) {
  const ctx = useContext(ListContext);
  const virt = useContext(VirtualItemContext);
  const reasonId = useId();
  const reduced = useReducedMotion();
  const isOption = ctx?.mode === "listbox";
  const variant = ctx?.variant ?? "two-line";
  const selected = isOption && ctx.selectedIds.includes(id);
  const active = isOption && ctx.activeId === id;

  const hasLeading = isReason(leading);
  const hasMeta = isReason(meta);
  const hasAction = isReason(action);

  useEffect(() => {
    if (!hasLeading) return;
    if (!glyphLabel) {
      warnOnce(
        "list-glyph-label",
        "ListItem has a leading glyph without glyphLabel (LST-01).",
      );
    } else if (VERDICT_WORDS.test(glyphLabel) && !isReason(secondary)) {
      warnOnce(
        "list-verdict-reason",
        "A Quarantined or Blocked row needs a reason in the secondary line (LST-02).",
      );
    }
  }, [hasLeading, glyphLabel, secondary]);

  // Live insert flash (P5): rows mounted after the list is armed.
  const [flash, setFlash] = useState<"in" | "out" | undefined>(
    ctx?.armed.current && !reduced ? "in" : undefined,
  );
  useEffect(() => {
    if (flash !== "in") return;
    const raf = requestAnimationFrame(() => setFlash("out"));
    return () => cancelAnimationFrame(raf);
  }, [flash]);
  useEffect(() => {
    if (flash !== "out") return;
    const t = setTimeout(() => setFlash(undefined), 200);
    return () => clearTimeout(t);
  }, [flash]);

  const inAction = (target: EventTarget | null) =>
    target instanceof Element &&
    target.closest('[data-slot="list-item-action"]') !== null;

  // CC-27: an unavailable row keeps its action focusable and inert.
  const actionRef = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const el = actionRef.current;
    if (!el) return;
    for (const control of el.querySelectorAll("button, a")) {
      if (unavailable) control.setAttribute("aria-disabled", "true");
      else control.removeAttribute("aria-disabled");
    }
  });
  const block = (e: { preventDefault(): void; stopPropagation(): void }) => {
    e.preventDefault();
    e.stopPropagation();
  };

  const handleClick = (e: MouseEvent<HTMLLIElement>) => {
    onClick?.(e);
    if (e.defaultPrevented || !isOption || inAction(e.target)) return;
    ctx.select(id);
    if (!unavailable) onSelect?.(new Event("select", { cancelable: true }));
  };
  const handleKeyDown = (e: KeyboardEvent<HTMLLIElement>) => {
    onKeyDown?.(e);
    if (e.defaultPrevented || !isOption) return;
    if (e.key === "Enter" && e.target === e.currentTarget && !unavailable) {
      onSelect?.(new Event("select", { cancelable: true }));
    }
  };

  const main = hasLeading ? 2 : 1;
  const metaCol = main + 1;
  const wide = [
    hasLeading && "24px",
    "minmax(0,1fr)",
    hasMeta && "auto",
    hasAction && "auto",
  ];
  const narrow = [hasLeading && "24px", "minmax(0,1fr)", hasAction && "auto"];
  const vars = {
    "--x-cols-wide": wide.filter(Boolean).join(" "),
    "--x-cols-narrow": narrow.filter(Boolean).join(" "),
    "--x-main": main,
    "--x-meta": metaCol,
    "--x-act-wide": main + (hasMeta ? 2 : 1),
    "--x-act-narrow": main + 1,
  } as CSSProperties;
  const defaultMessages = useListMessages();
  const m = ctx?.messages ?? defaultMessages;
  const [expanded, setExpanded] = useState(false);
  const facts =
    Array.isArray(secondary) && secondary.length > 1 ? secondary : null;
  const span = variant === "two-line" ? "row-span-2" : "";

  const Comp = (isOption ? "div" : "li") as "li";
  const row = (
    <Comp
      data-slot="list-item"
      data-id={id}
      data-selected={selected ? "" : undefined}
      data-unavailable={unavailable ? "" : undefined}
      data-disabled={unavailable ? "" : undefined}
      data-flash={flash}
      {...(isOption
        ? {
            role: "option",
            "aria-selected": selected,
            "aria-disabled": unavailable ? true : undefined,
            tabIndex: active ? 0 : -1,
          }
        : {})}
      aria-describedby={unavailable ? reasonId : undefined}
      aria-setsize={virt?.count}
      aria-posinset={virt ? virt.index + 1 : undefined}
      data-index={virt?.index}
      {...props}
      ref={useMergedRef<HTMLLIElement>(
        ref,
        virt?.measureRef as React.Ref<HTMLLIElement> | undefined,
      )}
      style={{ ...vars, ...style }}
      onClick={handleClick}
      onKeyDown={handleKeyDown}
      onFocus={(e) => {
        onFocus?.(e);
        if (isOption && e.target === e.currentTarget) ctx.activate(id);
      }}
      className={cn(
        listItemVariants({ variant }),
        isOption && !unavailable && "cursor-pointer",
        className,
      )}
    >
      {hasLeading && (
        <>
          <span
            data-slot="list-item-leading"
            aria-hidden="true"
            className={cn("col-start-1 row-start-1 flex", span)}
          >
            {leading}
          </span>
          {glyphLabel && <span className="sr-only">{`${glyphLabel}: `}</span>}
        </>
      )}
      <Truncating
        slot="list-item-primary"
        mono
        className="col-start-(--x-main) row-start-1 block min-w-0 truncate text-mono text-fg-default"
      >
        {children}
      </Truncating>
      {variant === "two-line" && isReason(secondary) && (
        <Truncating
          slot="list-item-secondary"
          className="col-start-(--x-main) row-start-2 block min-w-0 truncate text-small text-fg-muted"
        >
          {facts ? (
            <>
              <span className={cn(!expanded && "@max-cq-xs/x-list:hidden")}>
                {facts.map((f, i) => (
                  <Fragment key={i}>
                    {i > 0 && " · "}
                    {f}
                  </Fragment>
                ))}
              </span>
              {!expanded && (
                <span className="hidden @max-cq-xs/x-list:inline">
                  {facts[0]}{" "}
                  <button
                    type="button"
                    aria-label={m.moreFactsLabel(facts.length - 1)}
                    aria-expanded={false}
                    onClick={() => setExpanded(true)}
                    className="text-small text-fg-muted underline focus-ring"
                  >
                    {m.moreFactsText(facts.length - 1)}
                  </button>
                </span>
              )}
            </>
          ) : (
            secondary
          )}
        </Truncating>
      )}
      {hasMeta && (
        <span
          data-slot="list-item-meta"
          className={cn(
            "col-start-(--x-meta) row-start-1 whitespace-nowrap text-small text-fg-muted @max-cq-md/x-list:hidden",
            span,
          )}
        >
          {meta}
        </span>
      )}
      {hasAction && (
        <span
          data-slot="list-item-action"
          ref={actionRef}
          onClickCapture={unavailable ? block : undefined}
          onKeyDownCapture={
            unavailable
              ? (e) => {
                  if (e.key === "Enter" || e.key === " ") block(e);
                }
              : undefined
          }
          className={cn(
            "col-start-(--x-act-wide) row-start-1 opacity-0 @max-cq-md/x-list:col-start-(--x-act-narrow) @max-cq-md/x-list:opacity-100 pointer-coarse:opacity-100",
            "group-hover/li:opacity-100 group-focus-within/li:opacity-100 group-aria-selected/li:opacity-100",
            span,
          )}
        >
          {action}
        </span>
      )}
      {unavailable && (
        <span id={reasonId} className="sr-only">
          {unavailable.reason}
        </span>
      )}
    </Comp>
  );
  // The reason shows on hover and focus; the row's own aria-describedby already carries it (CC-27).
  if (unavailable && typeof unavailable.reason === "string") {
    return (
      <Tooltip kind="explanation" describedBy="never">
        <TooltipTrigger>{row}</TooltipTrigger>
        <TooltipContent>{unavailable.reason}</TooltipContent>
      </Tooltip>
    );
  }
  return row;
}

export function ListGroup({
  label,
  level = 3,
  children,
  className,
  ref,
  ...props
}: ListGroupProps) {
  const labelId = useId();
  const mode = useContext(ListContext)?.mode ?? "list";
  if (mode === "listbox") {
    return (
      <div
        role="group"
        aria-labelledby={labelId}
        data-slot="list-group"
        className={className}
      >
        <div
          id={labelId}
          role="presentation"
          data-slot="list-group-label"
          className="border-b border-border-default px-4 py-2 text-small text-fg-muted"
        >
          {label}
        </div>
        {children}
      </div>
    );
  }
  const Heading = `h${level}` as "h3";
  return (
    <li data-slot="list-group" {...props} ref={ref} className={className}>
      <Heading
        id={labelId}
        data-slot="list-group-label"
        className="border-b border-border-default px-4 py-2 text-small text-fg-muted"
      >
        {label}
      </Heading>
      <ul aria-labelledby={labelId} className="m-0 list-none p-0">
        <ListGroupContext.Provider value="list">
          {children}
        </ListGroupContext.Provider>
      </ul>
    </li>
  );
}

const SKELETON_COLS = {
  "--x-cols-wide": "24px minmax(0,1fr) auto auto",
  "--x-cols-narrow": "24px minmax(0,1fr) auto",
} as CSSProperties;

function SkeletonRows({
  rows,
  variant,
}: {
  rows: number;
  variant: ListVariant;
}) {
  return Array.from(
    { length: Math.min(Math.max(rows, 1), MAX_SKELETON_ROWS) },
    (_, i) => (
      <li
        key={i}
        data-slot="list-loading-row"
        aria-hidden="true"
        className={cn(
          "grid grid-cols-(--x-cols-wide) items-center gap-x-3 border-b border-border-default px-4 py-2 last:border-b-0 @max-cq-md/x-list:grid-cols-(--x-cols-narrow)",
          variant === "two-line" ? "min-h-row2" : "min-h-row",
        )}
        // Same tracks as a full row (leading, main, meta, action) so bars sit where the content lands.
        style={SKELETON_COLS}
      >
        <Skeleton
          variant="avatar"
          className="col-start-1 row-span-2 row-start-1 size-4"
        />
        <Skeleton
          className="col-start-2 row-start-1"
          style={{ width: "50%" }}
        />
        <Skeleton
          className="col-start-2 row-start-2"
          style={{ width: "80%" }}
        />
      </li>
    ),
  );
}

type Id = { id: string };

export function List<TItem extends Id>(props: ListProps<TItem>) {
  const {
    variant = "two-line",
    density,
    status = "ready",
    error,
    selectionMode = "none",
    selected,
    defaultSelected,
    onSelectedChange,
    shortcuts = false,
    virtualize,
    items,
    renderItem,
    empty,
    footer,
    skeletonRows = 5,
    messages,
    children,
    className,
    style,
    ref,
    onKeyDown,
    ...rest
  } = props as ListProps<TItem> & { shortcuts?: boolean };
  const defaultMessages = useListMessages();
  const m = { ...defaultMessages, ...messages };
  const own = useRef<HTMLElement>(null);
  const merged = useMergedRef<HTMLUListElement>(
    ref,
    own as React.Ref<HTMLUListElement>,
  );
  const isListbox = selectionMode === "single";
  const windowed = Boolean(virtualize) && items !== undefined;

  const [selectedIds, setSelectedIds] = useControllableState<readonly string[]>(
    {
      value: selected,
      defaultValue: defaultSelected,
      fallback: [],
      onChange: onSelectedChange,
      // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing prop name used in warnings
      name: "List selected",
    },
  );
  const [activeId, setActiveId] = useState<string | undefined>();
  const [firstId, setFirstId] = useState<string | undefined>();
  const pendingFocus = useRef<string | undefined>(undefined);
  const armed = useRef(false);

  const loading = status === "loading";
  const { busy, showSkeleton } = useSkeleton({ loading });

  const count = items ? items.length : Children.count(children);
  useEffect(() => {
    if (items || virtualize) return;
    if (count > MAX_STATIC_ITEMS && !footer) {
      warnOnce(
        "list-size",
        "A List over 100 items needs `virtualize` or a `footer` with pagination (LST-05).",
      );
    }
  }, [items, virtualize, count, footer]);

  const virtualizer = useVirtualizer({
    count: windowed && items ? items.length : 0,
    getScrollElement: () => own.current,
    estimateSize: () => ESTIMATE[variant],
    overscan: virtualize ? (virtualize.overscan ?? 5) : 5,
    getItemKey: (i) => items?.[i]?.id ?? i,
    enabled: windowed,
  });

  const optionIds = useCallback((): string[] => {
    if (items) return items.map((it) => it.id);
    const root = own.current;
    if (!root) return [];
    return [...root.querySelectorAll<HTMLElement>('[role="option"]')].flatMap(
      (el) => (el.dataset.id ? [el.dataset.id] : []),
    );
  }, [items]);

  // eslint-disable-next-line react-hooks/exhaustive-deps -- reconciles roving focus after every render
  useLayoutEffect(() => {
    if (!isListbox) return;
    const ids = optionIds();
    if (ids[0] !== firstId) setFirstId(ids[0]);
    if (activeId !== undefined && !ids.includes(activeId)) {
      setActiveId(undefined);
    }
    const target = pendingFocus.current;
    if (target !== undefined) {
      const el = [
        ...(own.current?.querySelectorAll<HTMLElement>('[role="option"]') ??
          []),
      ].find((o) => o.dataset.id === target);
      if (el) {
        pendingFocus.current = undefined;
        el.focus();
      }
    }
  });

  useEffect(() => {
    armed.current = status === "ready";
  });

  const select = useCallback(
    (id: string) => {
      setActiveId(id);
      setSelectedIds([id]);
    },
    [setSelectedIds],
  );
  const activate = useCallback((id: string) => setActiveId(id), []);

  const move = (to: "next" | "prev" | "first" | "last") => {
    const ids = optionIds();
    if (ids.length === 0) return;
    const current = ids.indexOf(activeId ?? selectedIds[0] ?? ids[0] ?? "");
    let next = current < 0 ? 0 : current;
    if (to === "next") next = Math.min(next + 1, ids.length - 1);
    if (to === "prev") next = Math.max(next - 1, 0);
    if (to === "first") next = 0;
    if (to === "last") next = ids.length - 1;
    const id = ids[next];
    if (id === undefined) return;
    if (windowed) virtualizer.scrollToIndex(next);
    pendingFocus.current = id;
    select(id);
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLUListElement>) => {
    onKeyDown?.(e);
    if (e.defaultPrevented || !isListbox) return;
    if (
      e.target instanceof HTMLElement &&
      e.target.getAttribute("role") !== "option"
    )
      return;
    const keys: Record<string, "next" | "prev" | "first" | "last"> = {
      ArrowDown: "next",
      ArrowUp: "prev",
      Home: "first",
      End: "last",
      ...(shortcuts ? { j: "next", k: "prev" } : {}),
    };
    const to = keys[e.key];
    if (to === undefined || e.altKey || e.ctrlKey || e.metaKey) return;
    e.preventDefault();
    move(to);
  };

  const ctx: ListContextValue = {
    mode: isListbox ? "listbox" : "list",
    variant,
    messages: m,
    selectedIds,
    activeId: activeId ?? selectedIds[0] ?? firstId,
    select,
    activate,
    armed,
  };

  const rootProps = {
    "data-slot": "list",
    "data-variant": variant,
    "data-density": density,
    ...rest,
    ref: merged,
    className: cn(
      listVariants({ variant, density: density ?? "comfortable", windowed }),
      className,
    ),
  };

  if (status === "error" && error) {
    return (
      <>
        <div {...(rootProps as object)} style={style}>
          <div data-slot="list-error" className="p-3">
            <InlineAlert
              tone="error"
              insertion="after-action"
              {...(error.onRetry
                ? {
                    action: { label: m.retryLabel, onClick: error.onRetry },
                  }
                : {})}
            >
              {error.message}
            </InlineAlert>
          </div>
        </div>
        {footer}
      </>
    );
  }

  const isEmpty = count === 0;
  if (!busy && isEmpty) {
    return (
      <>
        <div {...(rootProps as object)} style={style}>
          <div data-slot="list-empty">
            {empty ?? (
              <p className="px-4 py-8 text-center text-body text-fg-muted">
                {m.emptyLabel}
              </p>
            )}
          </div>
        </div>
        {footer}
      </>
    );
  }

  const base = ctx.mode === "listbox" ? { role: "listbox" } : {};
  const Root = (isListbox ? "div" : "ul") as "ul";
  const virtualItems = windowed ? virtualizer.getVirtualItems() : [];
  const first = virtualItems[0];
  const last = virtualItems[virtualItems.length - 1];
  const before = first?.start ?? 0;
  // An empty window still reserves the full height: the viewport is sized by its content, and at 0px
  // the virtualizer would never mount a row.
  const after = windowed ? virtualizer.getTotalSize() - (last?.end ?? 0) : 0;
  const Spacer = (isListbox ? "div" : "li") as "li";

  let body: ReactNode;
  if (showSkeleton) {
    body = (
      <>
        <li className="sr-only">{m.loadingLabel}</li>
        <SkeletonRows rows={skeletonRows} variant={variant} />
      </>
    );
  } else if (items && renderItem) {
    body = windowed
      ? [
          before > 0 && (
            <Spacer
              key="before"
              aria-hidden="true"
              style={{ height: before }}
            />
          ),
          ...virtualItems.map((v) => {
            const item = items[v.index];
            if (!item) return null;
            return (
              <VirtualItemContext.Provider
                key={v.key}
                value={{
                  index: v.index,
                  count: items.length,
                  measureRef: virtualizer.measureElement as never,
                }}
              >
                {renderItem(item, { index: v.index })}
              </VirtualItemContext.Provider>
            );
          }),
          after > 0 && (
            <Spacer key="after" aria-hidden="true" style={{ height: after }} />
          ),
        ]
      : items.map((item, index) => (
          <Fragment key={item.id}>{renderItem(item, { index })}</Fragment>
        ));
  } else {
    body = children;
  }

  return (
    <>
      <ListContext.Provider value={ctx}>
        <Root
          {...(base as object)}
          {...(rootProps as object)}
          aria-busy={busy ? true : undefined}
          data-loading={busy ? "" : undefined}
          onKeyDown={handleKeyDown}
          style={style}
        >
          {body}
        </Root>
      </ListContext.Provider>
      {footer}
    </>
  );
}
