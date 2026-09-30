import { useId, useState, type ReactElement, type ReactNode } from "react";

import { Button } from "@/components/button";
import { CountBadge } from "@/components/count-badge";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
  DrawerTrigger,
} from "@/components/drawer";
import { Icon } from "@/components/icon";

import { ToolbarPartCtx, type ToolbarPartContext } from "./toolbar.context";
import type { ToolbarMessages } from "./toolbar.messages";
import type { FilterValue, ToolbarFilterProps } from "./toolbar.types";

export type DrawerFilter = {
  id: string;
  element: ReactElement<ToolbarFilterProps>;
  value: FilterValue;
  onValueChange: (value: FilterValue) => void;
};

const same = (a: FilterValue, b: FilterValue): boolean =>
  Array.isArray(a) || Array.isArray(b)
    ? JSON.stringify(a ?? []) === JSON.stringify(b ?? [])
    : (a ?? null) === (b ?? null);

type FiltersDrawerProps = {
  filters: readonly DrawerFilter[];
  sort: ReactElement | null;
  count: number;
  messages: ToolbarMessages;
  base: ToolbarPartContext;
  onClearAll: (() => void) | undefined;
  disabled: boolean;
};

/** The Filters button and its drawer: edits a draft, commits on Apply, discards on close (TLB-09). */
export function FiltersDrawer({
  filters,
  sort,
  count,
  messages,
  base,
  onClearAll,
  disabled,
}: FiltersDrawerProps): ReactNode {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<Record<string, FilterValue>>({});
  const contentId = useId();

  const change = (next: boolean) => {
    if (next) setDraft({});
    setOpen(next);
  };
  const apply = () => {
    let changed = false;
    for (const filter of filters) {
      if (filter.id in draft && !same(draft[filter.id] ?? null, filter.value)) {
        filter.onValueChange(draft[filter.id] ?? null);
        changed = true;
      }
    }
    if (changed) base.notifyChange();
    setOpen(false);
  };
  const clearAll = () => {
    onClearAll?.();
    base.notifyChange();
    setOpen(false);
  };

  const ctx: ToolbarPartContext = {
    ...base,
    placement: "drawer",
    draft,
    setDraft: (id, value) => setDraft((prev) => ({ ...prev, [id]: value })),
  };

  return (
    <Drawer open={open} onOpenChange={change}>
      <span data-slot="toolbar-filters-button" className="inline-flex">
        <DrawerTrigger asChild>
          <Button
            variant="secondary"
            disabled={disabled}
            aria-controls={contentId}
            aria-expanded={open}
            data-state={open ? "open" : "closed"}
            leading={<Icon name="filter" size={16} />}
          >
            <span className="inline-flex items-center gap-2">
              {messages.filtersLabel}
              {count > 0 ? (
                <CountBadge count={count} />
              ) : (
                <span aria-hidden className="invisible inline-flex">
                  <CountBadge count={0} />
                </span>
              )}
            </span>
          </Button>
        </DrawerTrigger>
      </span>
      <DrawerContent id={contentId} scoped={false}>
        <DrawerHeader>
          <DrawerTitle>{messages.filtersDrawerTitle}</DrawerTitle>
        </DrawerHeader>
        <DrawerBody data-slot="toolbar-drawer-body">
          <ToolbarPartCtx.Provider value={ctx}>
            {filters.map((filter) => filter.element)}
            {sort}
          </ToolbarPartCtx.Provider>
        </DrawerBody>
        <DrawerFooter>
          <Button variant="secondary" disabled={count === 0} onClick={clearAll}>
            {messages.clearAllLabel}
          </Button>
          <Button variant="primary" onClick={apply}>
            {messages.applyFiltersLabel}
          </Button>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}
