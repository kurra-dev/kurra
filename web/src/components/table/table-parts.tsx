import type { ComponentProps } from "react";

import { Button } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuGroupLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";

import { useTableInternal } from "./table-context";
import type { TableMessages } from "./table.messages";

type MessagesProp = { messages?: Partial<TableMessages> };

/** Sort control for two-line rows (under 720), where the header row is hidden. */
export function TableSortMenu({
  messages,
  ...props
}: ComponentProps<"button"> & MessagesProp) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const table = useTableInternal("TableSortMenu");
  const m = { ...table.messages, ...messages };
  const { sort, setSort, sortableColumns } = table;
  return (
    <span data-slot="table-sort-menu">
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="secondary"
            leading={<Icon name="sort" size={16} />}
            {...(props as Record<string, unknown>)}
          >
            {m.sortMenuLabel}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          <DropdownMenuRadioGroup
            aria-label={m.sortMenuLabel}
            value={sort?.key ?? null}
            onValueChange={(key) => {
              if (key) setSort({ key, direction: sort?.direction ?? "asc" });
            }}
          >
            {sortableColumns.map((c) => (
              <DropdownMenuRadioItem key={c.id} value={c.id}>
                {c.header}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
          <DropdownMenuSeparator />
          <DropdownMenuRadioGroup
            aria-label={m.sortMenuLabel}
            value={sort?.direction ?? "asc"}
            onValueChange={(direction) => {
              const key = sort?.key ?? sortableColumns[0]?.id;
              if (key && (direction === "asc" || direction === "desc"))
                setSort({ key, direction });
            }}
          >
            <DropdownMenuRadioItem value="asc">
              {m.sortAscendingLabel}
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="desc">
              {m.sortDescendingLabel}
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    </span>
  );
}

/** Enters selection mode where hover cannot (under 720 or a coarse pointer, TBL-11). */
export function TableSelectToggle({
  messages,
  ...props
}: Omit<ComponentProps<"button">, "type" | "children"> & MessagesProp) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const table = useTableInternal("TableSelectToggle");
  const m = { ...table.messages, ...messages };
  return (
    <span data-slot="table-select-toggle">
      <Button
        variant="secondary"
        {...(props as Record<string, unknown>)}
        aria-pressed={table.selecting}
        onClick={() => table.setSelecting(!table.selecting)}
      >
        {m.selectToggleLabel}
      </Button>
    </span>
  );
}

/** Lists every column; a priority 1 column stays on and is aria-disabled (TBL-04). */
export function TableColumnChooser({
  messages,
  ...props
}: Omit<ComponentProps<"button">, "type" | "children"> & MessagesProp) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const table = useTableInternal("TableColumnChooser");
  const m = { ...table.messages, ...messages };
  const { columns, columnVisibility, setColumnVisibility } = table;
  return (
    <span data-slot="table-column-chooser">
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="secondary"
            trailing="chevron"
            {...(props as Record<string, unknown>)}
          >
            {m.columnChooserLabel}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuGroup>
            <DropdownMenuGroupLabel>
              {m.columnChooserLabel}
            </DropdownMenuGroupLabel>
            {columns.map((c) => {
              const required = c.priority === 1;
              return (
                <DropdownMenuCheckboxItem
                  key={c.id}
                  checked={required || columnVisibility[c.id] !== false}
                  onCheckedChange={(checked) =>
                    setColumnVisibility({
                      ...columnVisibility,
                      [c.id]: checked,
                    })
                  }
                  {...(required
                    ? { unavailable: { reason: m.columnRequiredReason } }
                    : {})}
                >
                  {c.header}
                </DropdownMenuCheckboxItem>
              );
            })}
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    </span>
  );
}
