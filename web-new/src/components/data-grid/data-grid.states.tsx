import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";
import { cn } from "@/lib/utils";

import { popoverContentVariants } from "../popover";
import {
  ACTIVITY,
  PERMISSIONS,
  manyActivity,
  FIELDS,
  activityColumns,
  fieldColumns,
  permissionColumns,
  useMatrix,
} from "./data-grid.demo";
import { DataGridColumnList } from "./data-grid-chooser";
import type { GridColumn } from "./data-grid.types";
import { DEFECTS } from "./data-grid.defects";
import { DataGrid } from "./index";

// mask: the specimen draws its check and verdict glyphs with a stand-in sprite; production uses lucide.
const MASK = ["svg.lucide"];
const WIDTHS = [840, 1280];

// The specimen's caption under each grid (.x-data1-gstat) is annotation, not a part; drawn here as scaffolding.
function Caption({ children }: { children: ReactNode }) {
  return (
    <span className="block py-2 text-small text-fg-muted">{children}</span>
  );
}

function Matrix() {
  const { rows, isChecked, onCheckedChange } = useMatrix();
  return (
    <>
      <DataGrid
        variant="matrix"
        control="checkbox"
        aria-label="Roles by permissions"
        columns={permissionColumns}
        rows={rows}
        getRowLabel={(r) => r.name}
        isChecked={isChecked}
        onCheckedChange={onCheckedChange}
        unavailable={(row, col) =>
          row.id === "p5" && col.id === "owner"
            ? { reason: "Requires roles:write" }
            : undefined
        }
      />
      <Caption>
        Active cell forced on row one. tokens:write for Owner is disabled:
        requires roles:write.
      </Caption>
    </>
  );
}

// The static chooser box: the real list and Reset on the popover surface, drawn in flow (the live popover is a browser case).
function ChooserBox() {
  return (
    <div
      role="dialog"
      aria-label="Choose columns"
      className={cn(
        "flex w-[min(100%,240px)] flex-col overflow-hidden rounded-dialog border border-border-default bg-bg-raised text-small text-fg-default shadow-menu",
        popoverContentVariants(),
      )}
    >
      <h3 className="m-0 mb-2 text-body-strong">Columns</h3>
      <DataGridColumnList />
    </div>
  );
}

// `part` narrows the state for the `-wide` comparisons: the grid alone, or the chooser box alone.
function Selection({ part = "all" }: { part?: "all" | "grid" | "chooser" }) {
  const root = useRef<HTMLDivElement>(null);
  // Mark the Timestamp separator for the pointer-down that shows the resize line.
  useLayoutEffect(() => {
    root.current
      ?.querySelector('[data-slot="data-grid-resize-handle"]')
      ?.setAttribute("data-visual-target", "");
  }, []);
  return (
    <div ref={root} className="contents">
      <DataGrid
        density="compact"
        aria-label="Activity"
        columns={activityColumns}
        rows={ACTIVITY}
        getRowLabel={(r) => r.action}
        selectionMode="multiple"
        defaultSelected={["a1"]}
        defaultColumnVisibility={{ ip: false }}
        range={{
          anchor: { rowId: "a2", columnId: "time" },
          focus: { rowId: "a3", columnId: "action" },
        }}
        className={
          part === "chooser"
            ? "[&>:not([data-slot=data-grid-footer])]:hidden"
            : undefined
        }
        footer={part === "grid" ? undefined : <ChooserBox />}
      />
    </div>
  );
}

// Enter on the value cell through the real keyboard path opens edit mode (there is no prop to force it).
function Editing() {
  const root = useRef<HTMLDivElement>(null);
  const [ready, setReady] = useState(false);
  useLayoutEffect(() => {
    const cell = root.current?.querySelector<HTMLElement>(
      '[data-r="1"][data-c="1"]',
    );
    if (!cell || ready) return;
    cell.focus();
    cell.dispatchEvent(
      new KeyboardEvent("keydown", {
        key: "Enter",
        bubbles: true,
        cancelable: true,
      }),
    );
    setReady(true);
  }, [ready]);
  return (
    <div ref={root} className="contents">
      <DataGrid
        variant="editable"
        aria-label="Tenant profile"
        columns={fieldColumns}
        rows={FIELDS}
        getRowLabel={(r) => r.field}
        onCommit={() => undefined}
      />
    </div>
  );
}

// Browser cases (e2e/components/data-grid.spec.ts): no specimen cell, opened with openState.
const many = manyActivity(8);
const label = (r: { action: string }) => r.action;

function Thresholds() {
  const few = activityColumns.slice(0, 3);
  const columns = [
    ...activityColumns,
    {
      id: "actor",
      header: "Actor",
      priority: 2 as const,
      getValue: (r: { id: string }) => r.id,
    },
  ];
  return (
    <div className="grid gap-4">
      {[719, 720, 959, 960].map((w) => (
        <div key={w} data-width={w} style={{ width: w }}>
          <DataGrid
            aria-label={`Activity at ${w}`}
            columns={columns}
            rows={many}
            getRowLabel={label}
          />
        </div>
      ))}
      <div data-width="few" style={{ width: 959 }}>
        <DataGrid
          aria-label="Few columns at 959"
          columns={few}
          rows={many}
          getRowLabel={label}
        />
      </div>
      <div data-width="matrix" style={{ width: 719 }}>
        <NarrowMatrix />
      </div>
    </div>
  );
}

function NarrowMatrix() {
  const { rows, isChecked, onCheckedChange } = useMatrix([
    ...PERMISSIONS,
    { id: "p6", name: "audit:read", grants: [] },
  ]);
  return (
    <DataGrid
      variant="matrix"
      control="switch"
      aria-label="Roles by permissions"
      columns={permissionColumns}
      rows={rows}
      getRowLabel={(r) => r.name}
      isChecked={isChecked}
      onCheckedChange={onCheckedChange}
      renderNarrow={({ rows: list }) => (
        <div data-slot="narrow-panels" className="grid gap-2">
          {list.map((r) => (
            <section
              key={r.id}
              aria-label={r.name}
              className="rounded-panel border border-border-default p-3"
            >
              {r.name}
            </section>
          ))}
        </div>
      )}
    />
  );
}

const twelve: GridColumn<(typeof many)[number]>[] = Array.from(
  { length: 12 },
  (_, i) => ({
    id: `c${i}`,
    header: `Column ${i + 1}`,
    priority: i < 2 ? 1 : i < 8 ? 2 : 3,
    defaultVisible: i < 8,
    getValue: (r) => r.time,
  }),
);

const frozen: GridColumn<(typeof many)[number]>[] = Array.from(
  { length: 8 },
  (_, i) => ({
    id: `f${i}`,
    header: `Field ${i + 1}`,
    priority: 1,
    width: 220,
    mono: i === 0,
    getValue: (r) => `${r.id}-${i}`,
  }),
);

// The specimen draws its grids in ~400px cells, where GRD-07 requires the table form. The `-wide` states render the
// same content at a container of 720 or more; e2e/components/data-grid.spec.ts recaptures the specimen in one column
// to compare them (visual: false, so the standard suite skips them).
export const states = defineStates([
  {
    id: "matrix-grid",
    label: "matrix grid: arrow keys move, Space toggles (script-driven)",
    widths: WIDTHS,
    mask: MASK,

    knownSpecDefect: DEFECTS["matrix-grid"],
    render: () => <Matrix />,
  },
  {
    id: "selection-grid",
    label: "selection grid: range, resize, chooser",
    widths: WIDTHS,
    mask: MASK,

    knownSpecDefect: DEFECTS["selection-grid"],
    render: () => <Selection />,
  },
  {
    id: "editing-cell",
    label: "editing cell",
    widths: WIDTHS,
    mask: MASK,

    knownSpecDefect: DEFECTS["editing-cell"],
    render: () => <Editing />,
  },
  {
    id: "matrix-grid-wide",
    label: "matrix grid, container 720 and wider",
    visual: false,
    widths: WIDTHS,
    knownSpecDefect: DEFECTS["matrix-grid-wide"],
    render: () => <Matrix />,
  },
  {
    id: "selection-grid-wide",
    label: "selection grid, container 720 and wider",
    visual: false,
    widths: WIDTHS,
    interaction: "active",
    knownSpecDefect: DEFECTS["selection-grid-wide"],
    render: () => <Selection />,
  },
  {
    id: "selection-grid-only-wide",
    label: "selection grid, grid alone, container 720 and wider",
    visual: false,
    widths: WIDTHS,
    interaction: "active",
    knownSpecDefect: DEFECTS["selection-grid-only-wide"],
    render: () => <Selection part="grid" />,
  },
  {
    id: "chooser-wide",
    label: "chooser box alone, container 720 and wider",
    visual: false,
    widths: WIDTHS,
    knownSpecDefect: DEFECTS["chooser-wide"],
    render: () => <Selection part="chooser" />,
  },
  {
    id: "editing-cell-wide",
    label: "editing cell, container 720 and wider",
    visual: false,
    widths: WIDTHS,
    knownSpecDefect: DEFECTS["editing-cell-wide"],
    render: () => <Editing />,
  },
  {
    id: "live-thresholds",
    label: "container thresholds",
    visual: false,
    widths: [1280],
    render: () => <Thresholds />,
  },
  {
    id: "live-wide-columns",
    label: "twelve columns",
    visual: false,
    widths: [1280],
    render: () => (
      <DataGrid
        aria-label="Twelve columns"
        columns={twelve}
        rows={many}
        getRowLabel={label}
      />
    ),
  },
  {
    id: "live-frozen",
    label: "frozen first column",
    visual: false,
    widths: [840, 1280],
    render: () => (
      <DataGrid
        aria-label="Frozen"
        columns={frozen}
        rows={many}
        getRowLabel={(r) => r.id}
        selectionMode="multiple"
      />
    ),
  },
  {
    id: "live-plain",
    label: "plain selection grid",
    visual: false,
    widths: [840],
    render: () => (
      <DataGrid
        aria-label="Activity"
        columns={activityColumns}
        rows={many}
        getRowLabel={label}
        selectionMode="multiple"
        defaultSelected={["row-1"]}
        range={{
          anchor: { rowId: "row-2", columnId: "time" },
          focus: { rowId: "row-3", columnId: "action" },
        }}
      />
    ),
  },
]);
