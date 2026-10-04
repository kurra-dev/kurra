import {
  useEffect,
  useLayoutEffect,
  useRef,
  type ComponentProps,
  type KeyboardEvent,
} from "react";

import { Button } from "@/components/button";
import { Checkbox } from "@/components/checkbox";
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/popover";
import { suppressTooltipFocus } from "@/components/tooltip";

import { useDataGridInternal } from "./data-grid-context";
import {
  isColumnVisible,
  orderColumns,
  type AnyColumn,
} from "./data-grid-model";
import type { GridMessages } from "./data-grid.messages";

type ChooserProps = Omit<ComponentProps<"button">, "type" | "children"> & {
  messages?: Partial<GridMessages>;
};

/** The list and Reset of the chooser: every column, P1 locked, Alt+Arrow reorders (GRD-04, GRD-05). */
export function DataGridColumnList({
  messages,
}: {
  messages?: Partial<GridMessages>;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const g = useDataGridInternal("DataGridColumnChooser");
  const m = { ...g.messages, ...messages };
  const ordered = orderColumns(g.columns as readonly AnyColumn[], g.order);
  const refocus = useRef<string | null>(null);
  const list = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const id = refocus.current;
    if (!id) return;
    refocus.current = null;
    list.current
      ?.querySelector<HTMLElement>(
        `[data-column-id="${CSS.escape(id)}"] button`,
      )
      ?.focus();
  });

  const move = (id: string, delta: -1 | 1) => {
    const ids = ordered.map((c) => c.id);
    const from = ids.indexOf(id);
    const to = from + delta;
    if (from < 0 || to < 0 || to >= ids.length) return;
    ids.splice(to, 0, ...ids.splice(from, 1));
    refocus.current = id;
    g.setColumnOrder(ids);
    const header = ordered[from]?.header ?? id;
    g.announce(delta < 0 ? m.moveUpLabel(header) : m.moveDownLabel(header));
  };

  const onKeyDown = (event: KeyboardEvent<HTMLElement>, id: string) => {
    if (!event.altKey) return;
    if (event.key === "ArrowUp") {
      event.preventDefault();
      move(id, -1);
    } else if (event.key === "ArrowDown") {
      event.preventDefault();
      move(id, 1);
    }
  };

  return (
    <div className="grid">
      <div
        ref={list}
        role="group"
        aria-label={m.chooserLabel}
        data-slot="data-grid-chooser-list"
        className="grid"
      >
        {ordered.map((c) => {
          const required = c.priority === 1;
          return (
            <div
              key={c.id}
              data-column-id={c.id}
              onKeyDown={(e) => onKeyDown(e, c.id)}
            >
              <Checkbox
                checked={required || isColumnVisible(c, g.columnVisibility)}
                onCheckedChange={(checked) =>
                  g.setColumnVisibility({
                    ...g.columnVisibility,
                    [c.id]: checked,
                  })
                }
                {...(required
                  ? { unavailable: { reason: m.alwaysShownLabel(c.header) } }
                  : {})}
              >
                {required ? m.alwaysShownLabel(c.header) : c.header}
              </Checkbox>
            </div>
          );
        })}
      </div>
      {g.differsFromDefault ? (
        <>
          <hr className="m-0 my-1 w-full border-0 border-t border-border-default" />
          <Button
            variant="ghost"
            className="justify-self-start"
            onClick={g.resetColumns}
          >
            {m.resetColumnsLabel}
          </Button>
        </>
      ) : null}
    </div>
  );
}

/** The trigger and popover; the grid's own automatic chooser and a consumer-placed one share it. */
export function ChooserPopover({ messages, ...props }: ChooserProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const g = useDataGridInternal("DataGridColumnChooser");
  const m = { ...g.messages, ...messages };
  return (
    <span data-slot="data-grid-column-chooser">
      <Popover>
        <PopoverTrigger asChild>
          <Button
            variant="secondary"
            trailing="chevron"
            {...(props as Record<string, unknown>)}
          >
            {m.chooserLabel}
          </Button>
        </PopoverTrigger>
        <PopoverContent
          align="end"
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            suppressTooltipFocus();
            g.focusActiveCell();
          }}
        >
          <PopoverTitle>{m.chooserLabel}</PopoverTitle>
          <DataGridColumnList messages={messages} />
        </PopoverContent>
      </Popover>
    </span>
  );
}

/** Choose, order and reset columns (GRD-05); a popover at the menu layer. */
export function DataGridColumnChooser(props: ChooserProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const { registerChooser } = useDataGridInternal("DataGridColumnChooser");
  useEffect(() => registerChooser(), [registerChooser]);
  return <ChooserPopover {...props} />;
}
