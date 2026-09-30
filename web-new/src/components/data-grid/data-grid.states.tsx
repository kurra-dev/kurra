import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";
import { cn } from "@/lib/utils";

import { popoverContentVariants } from "../popover";
import {
  ACTIVITY,
  FIELDS,
  activityColumns,
  fieldColumns,
  permissionColumns,
  useMatrix,
} from "./data-grid.demo";
import { DataGridColumnList } from "./data-grid-chooser";
import { DataGrid } from "./index";

// mask: the specimen draws its check and verdict glyphs with a stand-in sprite; production uses lucide.
const MASK = ["svg.lucide"];
const WIDTHS = [840, 1280];

// The specimen's caption under each grid (.x-data1-gstat) is annotation, not a part; drawn here as scaffolding.
function Caption({ children }: { children: ReactNode }) {
  return <span className="block py-2 text-small text-fg-muted">{children}</span>;
}

function Matrix() {
  const { rows, isChecked, onCheckedChange } = useMatrix();
  return (
    <div>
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
    </div>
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

function Selection() {
  const root = useRef<HTMLDivElement>(null);
  // Mark the Timestamp separator for the pointer-down that shows the resize line.
  useLayoutEffect(() => {
    root
      .current?.querySelector('[data-slot="data-grid-resize-handle"]')
      ?.setAttribute("data-visual-target", "");
  }, []);
  return (
    <div ref={root}>
      <DataGrid
        density="compact"
        aria-label="Activity"
        columns={activityColumns}
        rows={ACTIVITY}
        getRowLabel={(r) => r.action}
        selectionMode="multiple"
        defaultSelected={["a1"]}
        range={{
          anchor: { rowId: "a2", columnId: "time" },
          focus: { rowId: "a3", columnId: "action" },
        }}
        footer={<ChooserBox />}
      />
    </div>
  );
}

// Enter on the value cell through the real keyboard path opens edit mode (there is no prop to force it).
function Editing() {
  const root = useRef<HTMLDivElement>(null);
  const [ready, setReady] = useState(false);
  useLayoutEffect(() => {
    const cell = root.current?.querySelector<HTMLElement>('[data-r="1"][data-c="1"]');
    if (!cell || ready) return;
    cell.focus();
    cell.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }),
    );
    setReady(true);
  }, [ready]);
  return (
    <div ref={root}>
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

export const states = defineStates([
  {
    id: "matrix-grid",
    label: "matrix grid: arrow keys move, Space toggles (script-driven)",
    widths: WIDTHS,
    mask: MASK,
    render: () => <Matrix />,
  },
  {
    id: "selection-grid",
    label: "selection grid: range, resize, chooser",
    widths: WIDTHS,
    mask: MASK,
    interaction: "active",
    render: () => <Selection />,
  },
  {
    id: "editing-cell",
    label: "editing cell",
    widths: WIDTHS,
    mask: MASK,
    render: () => <Editing />,
  },
]);
