import {
  Children,
  Fragment,
  isValidElement,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from "react";

import { StickyRegion } from "@/components/sticky-regions";
import { warnOnce } from "@/hooks";
import { useMergedRef } from "@/hooks";
import { cn } from "@/lib/utils";

import { ToolbarApplied } from "./toolbar.applied";
import { ToolbarPartCtx, type ToolbarPartContext } from "./toolbar.context";
import { FiltersDrawer, type DrawerFilter } from "./toolbar.drawer";
import { useToolbarMessages } from "./toolbar.messages";
import { ToolbarMore } from "./toolbar.more";
import {
  ToolbarAction,
  ToolbarFilter,
  ToolbarSearch,
  ToolbarSort,
  ToolbarView,
} from "./toolbar.parts";
import {
  TOOLBAR_TIERS,
  resolveToolbarTier,
  validateTiers,
} from "./toolbar.tiers";
import type {
  ToolbarActionItem,
  ToolbarActionProps,
  ToolbarFilterProps,
  ToolbarProps,
  ToolbarSortProps,
} from "./toolbar.types";
import {
  appliedClass,
  innerVariants,
  rowClass,
  spacerClass,
  toolbarVariants,
} from "./toolbar.variants";

type Slot = "search" | "filter" | "sort" | "view" | "action" | "other";
const SLOT_ORDER: Record<Slot, number> = {
  search: 0,
  filter: 1,
  sort: 2,
  view: 3,
  action: 4,
  other: 5,
};

function slotOf(element: ReactElement): Slot {
  if (element.type === ToolbarSearch) return "search";
  if (element.type === ToolbarFilter) return "filter";
  if (element.type === ToolbarSort) return "sort";
  if (element.type === ToolbarView) return "view";
  if (element.type === ToolbarAction) return "action";
  return "other";
}

function flatten(children: ReactNode): ReactElement[] {
  return Children.toArray(children).flatMap((child) => {
    if (!isValidElement(child)) return [];
    if (child.type === Fragment)
      return flatten((child.props as { children?: ReactNode }).children);
    return [child];
  });
}

/** Content-box width of the root, read before paint and on every resize; `null` until it has a width (CC-63). */
function useOwnWidth(ref: RefObject<HTMLElement | null>): number | null {
  const [width, setWidth] = useState<number | null>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const read = (entry?: ResizeObserverEntry) => {
      const w =
        entry?.contentBoxSize?.[0]?.inlineSize ??
        entry?.contentRect?.width ??
        el.getBoundingClientRect().width;
      setWidth(w > 0 ? w : null);
    };
    read();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver((entries) =>
      read(entries[entries.length - 1]),
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref]);
  return width;
}

/**
 * The row above a list or table (TLB-01 to TLB-14). Parts are direct children, in any order; the root arranges them
 * by slot and by the tier its own width selects. Controlled only: the URL owns query, filters and sort.
 */
export function Toolbar({
  density = "comfortable",
  status = "ready",
  applied = [],
  sticky = false,
  tiers = TOOLBAR_TIERS,
  scope,
  onClearAll,
  onCriteriaChange,
  messages,
  children,
  className,
  ref,
  ...rest
}: ToolbarProps): ReactNode {
  const defaultMessages = useToolbarMessages();
  const msg = { ...defaultMessages, ...messages };
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  const width = useOwnWidth(own);

  const tiersError = useMemo(() => validateTiers(tiers), [tiers]);
  useEffect(() => {
    if (tiersError && import.meta.env.DEV)
      console.error(`[kurra] ${tiersError}`);
  }, [tiersError]);
  const tier = resolveToolbarTier(width, tiersError ? TOOLBAR_TIERS : tiers);

  const criteria = useRef(onCriteriaChange);
  criteria.current = onCriteriaChange;
  const notifyChange = useCallback(() => criteria.current?.(), []);

  const parts = flatten(children);
  const order = parts.map((part) => SLOT_ORDER[slotOf(part)]);
  const sorted = order.every(
    (n, i) => i === 0 || (order[i - 1] as number) <= n,
  );
  useEffect(() => {
    if (!sorted && import.meta.env.DEV)
      warnOnce(
        "toolbar:order",
        "Toolbar parts are out of visual order in JSX; the root arranges them, but write search, filters, sort, view, actions (G-31).",
      );
  }, [sorted]);

  const search = parts.find((p) => slotOf(p) === "search") ?? null;
  const filters = parts
    .filter((p) => slotOf(p) === "filter")
    .map((el) => el as ReactElement<ToolbarFilterProps>)
    .sort((a, b) => a.props.priority - b.props.priority);
  const sort = (parts.find((p) => slotOf(p) === "sort") ??
    null) as ReactElement<ToolbarSortProps> | null;
  const view = parts.find((p) => slotOf(p) === "view") ?? null;
  const actions = parts
    .filter((p) => slotOf(p) === "action")
    .map((el) => el as ReactElement<ToolbarActionProps>)
    .sort((a, b) => (a.props.priority ?? 1) - (b.props.priority ?? 1));
  const extras = parts.filter((p) => slotOf(p) === "other");

  const priorities = filters.map((f) => f.props.priority);
  useEffect(() => {
    if (new Set(priorities).size !== priorities.length && import.meta.env.DEV)
      warnOnce(
        "toolbar:priority",
        "Toolbar filter priorities must be unique (TLB-03).",
      );
  }, [priorities.join(",")]); // eslint-disable-line react-hooks/exhaustive-deps

  const inlineFilters = filters.slice(0, tier.inline.filters);
  const drawerFilters = filters.slice(tier.inline.filters);
  const sortInline = sort !== null && tier.inline.sort;
  const sortTo = sort?.props.collapseTo ?? "more";
  const sortInMore = sort !== null && !tier.inline.sort && sortTo === "more";
  const sortInDrawer =
    sort !== null && !tier.inline.sort && sortTo === "drawer";
  const actionsInline = tier.inline.actions;
  const moreActions: ToolbarActionItem[] = actionsInline
    ? []
    : actions.map((a) => a.props.action);
  const showFilters = drawerFilters.length > 0 || sortInDrawer;
  const showMore = sortInMore || moreActions.length > 0;
  const loading = status === "loading";

  const base: ToolbarPartContext = {
    placement: "inline",
    tier: tier.id,
    dense: tier.inline.filters === 0,
    notifyChange,
  };

  const drawerItems: DrawerFilter[] = drawerFilters.map((el) => ({
    id: el.props.id,
    element: el,
    value: el.props.value,
    onValueChange: el.props.onValueChange,
  }));

  const inner = (
    <div
      {...rest}
      ref={merged}
      role="group"
      data-slot="toolbar"
      data-density={density}
      data-loading={loading ? "" : undefined}
      aria-busy={loading ? true : undefined}
      data-overflowing={showFilters || showMore ? "" : undefined}
      className={cn(toolbarVariants(), className)}
    >
      <div data-slot="toolbar-inner" className={innerVariants({ density })}>
        <fieldset
          role="none"
          disabled={loading}
          data-slot="toolbar-row"
          className={rowClass}
        >
          <ToolbarPartCtx.Provider value={base}>
            {search}
            {inlineFilters}
            {showFilters ? (
              <FiltersDrawer
                filters={drawerItems}
                sort={sortInDrawer ? sort : null}
                count={applied.length}
                messages={msg}
                base={base}
                onClearAll={onClearAll}
                disabled={loading}
              />
            ) : null}
            {sortInline ? sort : null}
            <span
              aria-hidden
              data-slot="toolbar-spacer"
              className={spacerClass}
            />
            {view}
            {actionsInline ? actions : null}
            {extras}
            {showMore ? (
              <ToolbarMore
                sort={sortInMore ? sort : null}
                actions={moreActions}
                messages={msg}
                base={base}
                disabled={loading}
              />
            ) : null}
            {scope ? (
              <span data-slot="toolbar-scope" className="inline-flex shrink-0">
                {scope}
              </span>
            ) : null}
          </ToolbarPartCtx.Provider>
        </fieldset>
        {applied.length > 0 ? (
          <ToolbarApplied
            applied={applied}
            messages={msg}
            onClearAll={onClearAll}
            notify={notifyChange}
            className={appliedClass}
          />
        ) : null}
      </div>
    </div>
  );

  return sticky ? (
    <StickyRegion kind="toolbar" asChild>
      {inner}
    </StickyRegion>
  ) : (
    inner
  );
}
