import { useEffect, useId, useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { SearchField } from "@/components/search-field";
import { SegmentedControl } from "@/components/segmented-control";
import { useAnnounce } from "@/hooks";
import { cn } from "@/lib/utils";

import { useToolbarPart } from "./toolbar.context";
import { searchItemVariants } from "./toolbar.variants";
import type {
  FilterValue,
  ToolbarActionProps,
  ToolbarFilterProps,
  ToolbarSearchProps,
  ToolbarSortProps,
  ToolbarViewProps,
} from "./toolbar.types";

const DEBOUNCE_MS = 300;

export const hasValue = (value: FilterValue): boolean =>
  Array.isArray(value) ? value.length > 0 : value !== null && value !== "";

/** Search: the debounce, Enter and the count announcement live here; the field is `search-field`. */
export function ToolbarSearch({
  query,
  onQueryChange,
  placeholder,
  searching = false,
  resultCount,
  resultLabel,
  "aria-label": ariaLabel,
  className,
  ref,
  ...rest
}: ToolbarSearchProps): ReactNode {
  const part = useToolbarPart();
  const announce = useAnnounce();
  const [draft, setDraft] = useState(query);
  const committed = useRef(query);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const latest = useRef({ onQueryChange, notify: part.notifyChange });
  latest.current = { onQueryChange, notify: part.notifyChange };

  const cancel = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
  };
  const commit = (next: string) => {
    cancel();
    if (next === committed.current) return;
    committed.current = next;
    latest.current.onQueryChange(next);
    latest.current.notify();
  };
  useEffect(() => cancel, []);

  // The URL owns the query: an outside change replaces the draft.
  useEffect(() => {
    if (query === committed.current) return;
    cancel();
    committed.current = query;
    setDraft(query);
  }, [query]);

  const handleChange = (next: string) => {
    setDraft(next);
    cancel();
    if (next === "") commit(next);
    else timer.current = setTimeout(() => commit(next), DEBOUNCE_MS);
  };

  // TLB-06: once per completed search, and when the count changes; never on mount.
  const seen = useRef({ searching, count: resultCount });
  useEffect(() => {
    const prev = seen.current;
    seen.current = { searching, count: resultCount };
    if (resultCount === undefined || searching) return;
    if ((prev.searching && !searching) || prev.count !== resultCount) {
      announce(resultLabel(resultCount), {
        politeness: "polite",
        key: "toolbar:count",
      });
    }
  });

  const layout =
    part.tier === "stacked" ? "stacked" : part.dense ? "wide" : "row";
  return (
    <div
      {...rest}
      ref={ref}
      data-slot="toolbar-search"
      className={cn(searchItemVariants({ layout }), className)}
    >
      <SearchField
        aria-label={ariaLabel ?? placeholder}
        placeholder={placeholder}
        query={draft}
        onQueryChange={handleChange}
        loading={searching}
        onKeyDown={(event) => {
          if (event.key === "Enter") commit(event.currentTarget.value);
        }}
        className={part.dense ? "max-w-none" : undefined}
      />
    </div>
  );
}

/** One filter. Inline it commits at once; in the drawer it edits the draft (TLB-09). */
export function ToolbarFilter({
  id,
  priority,
  label,
  value,
  onValueChange,
  children,
  className,
  ref,
  ...rest
}: ToolbarFilterProps): ReactNode {
  void priority;
  const part = useToolbarPart();
  const labelId = useId();
  if (part.placement === "drawer") {
    const shown =
      part.draft && id in part.draft ? (part.draft[id] ?? null) : value;
    return (
      <div
        {...rest}
        ref={ref}
        data-slot="toolbar-filter"
        data-placement="drawer"
        data-filter-id={id}
        className={cn("grid gap-1", className)}
      >
        <span id={labelId} className="text-small-strong text-fg-default">
          {label}
        </span>
        <div role="group" aria-labelledby={labelId}>
          {children({
            placement: "drawer",
            value: shown,
            onValueChange: (next) => part.setDraft?.(id, next),
          })}
        </div>
      </div>
    );
  }
  return (
    <div
      {...rest}
      ref={ref}
      data-slot="toolbar-filter"
      data-filter-id={id}
      data-selected={hasValue(value) ? "" : undefined}
      className={cn(
        "inline-flex min-w-toolbar-filter max-w-toolbar-filter",
        className,
      )}
    >
      {children({
        placement: "inline",
        value,
        onValueChange: (next) => {
          onValueChange(next);
          part.notifyChange();
        },
      })}
    </div>
  );
}

/** Sort: a wrapper inline; in More or the drawer its control renders bare, as menu items or fields. */
export function ToolbarSort({
  priority,
  collapseTo,
  children,
  className,
  ref,
  ...rest
}: ToolbarSortProps): ReactNode {
  void priority;
  void collapseTo;
  const part = useToolbarPart();
  const ctx = { placement: part.placement, notifyChange: part.notifyChange };
  if (part.placement !== "inline") return <>{children(ctx)}</>;
  return (
    <div
      {...rest}
      ref={ref}
      data-slot="toolbar-sort"
      className={cn("inline-flex", className)}
    >
      {children(ctx)}
    </div>
  );
}

/** The view control: `segmented-control`, two or three options, never collapses. */
export function ToolbarView({
  options,
  value,
  onValueChange,
  className,
  ref,
  ...rest
}: ToolbarViewProps): ReactNode {
  const part = useToolbarPart();
  const {
    "aria-label": ariaLabel,
    "aria-labelledby": labelledBy,
    ...div
  } = rest;
  const name =
    ariaLabel !== undefined
      ? { "aria-label": ariaLabel }
      : { "aria-labelledby": labelledBy as string };
  const change = (next: string) => {
    onValueChange(next);
    part.notifyChange();
  };
  const withIcons = options.every((option) => option.icon !== undefined);
  return (
    <div
      {...div}
      ref={ref}
      data-slot="toolbar-view"
      className={cn("inline-flex shrink-0", className)}
    >
      {withIcons ? (
        <SegmentedControl
          {...name}
          variant="icon"
          value={value ?? ""}
          onValueChange={change}
          options={
            options.map((o) => ({
              value: o.value,
              label: o.label,
              icon: o.icon,
            })) as never
          }
        />
      ) : (
        <SegmentedControl
          {...name}
          value={value ?? ""}
          onValueChange={change}
          options={
            options.map((o) => ({ value: o.value, label: o.label })) as never
          }
        />
      )}
    </div>
  );
}

/** A trailing action, secondary or ghost. In More the root draws it as a menu item from `action`. */
export function ToolbarAction({
  action,
  priority,
  className,
  ref,
  ...rest
}: ToolbarActionProps): ReactNode {
  void priority;
  const variant = action.variant ?? "ghost";
  return (
    <span
      {...rest}
      ref={ref}
      data-slot="toolbar-action"
      data-action-id={action.id}
      className={cn("inline-flex shrink-0", className)}
    >
      {action.href !== undefined ? (
        <Button variant={variant} unavailable={action.unavailable} asChild>
          <a href={action.href}>
            {action.leading}
            {action.label}
          </a>
        </Button>
      ) : (
        <Button
          variant={variant}
          unavailable={action.unavailable}
          leading={action.leading}
          loading={action.loading}
          onClick={() => action.onSelect?.()}
        >
          {action.label}
        </Button>
      )}
    </span>
  );
}
