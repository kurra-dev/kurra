import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import userEvent from "@testing-library/user-event";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { mockResizeObserver } from "@/test/resize-observer";
import { axe, renderWithProviders } from "@/test/render";

import {
  ACTIVITY,
  PERMISSIONS,
  activityColumns,
  fieldColumns,
  manyActivity,
  permissionColumns,
  type ActivityRow,
  type FieldRow,
  type PermissionRow,
} from "./data-grid.demo";
import {
  DataGrid,
  DataGridColumnChooser,
  useDataGrid,
  type GridColumn,
  type GridRange,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(async () => {
  // Close an open chooser while it is mounted: an overlay unmounted open leaves its Tab handler behind.
  vi.useRealTimers();
  if (document.querySelector('[role="dialog"]')) {
    await userEvent.setup({ delay: null }).keyboard("{Escape}");
    await waitFor(() =>
      expect(document.querySelector('[role="dialog"]')).toBeNull(),
    ).catch(() => undefined);
  }
  // V16 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});
const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));

const many = manyActivity(8);
const label = (r: ActivityRow) => r.action;
const cols = activityColumns;

function Selection(
  props: Partial<Parameters<typeof DataGrid<ActivityRow>>[0]>,
) {
  return (
    <DataGrid<ActivityRow>
      aria-label="Activity"
      columns={cols}
      rows={many}
      getRowLabel={label}
      {...(props as object)}
    />
  );
}

function Matrix(
  props: {
    control?: "switch" | "checkbox";
    unavailable?: boolean;
    onChange?: (
      cell: { rowId: string; columnId: string },
      on: boolean,
    ) => void | Promise<void>;
    rows?: PermissionRow[];
    columns?: GridColumn<PermissionRow>[];
  } = {},
) {
  const [rows, setRows] = useState(props.rows ?? PERMISSIONS);
  // 6 rows keep GRD-01 quiet
  const padded =
    rows.length < 6
      ? [...rows, { id: "p6", name: "audit:read", grants: [] }]
      : rows;
  return (
    <DataGrid<PermissionRow>
      variant="matrix"
      control={props.control ?? "checkbox"}
      messages={{ matrixCellLabel: (row, column) => `${column}, ${row}` }}
      aria-label="Roles by permissions"
      columns={props.columns ?? permissionColumns}
      rows={padded}
      getRowLabel={(r) => r.name}
      isChecked={(row, col) => row.grants.includes(col.id)}
      onCheckedChange={(cell, on) => {
        const result = props.onChange?.(cell, on);
        setRows(
          padded.map((r) =>
            r.id === cell.rowId
              ? {
                  ...r,
                  grants: on
                    ? [...r.grants, cell.columnId]
                    : r.grants.filter((g) => g !== cell.columnId),
                }
              : r,
          ),
        );
        return result;
      }}
      unavailable={
        props.unavailable
          ? (row, col) =>
              row.id === "p5" && col.id === "owner"
                ? { reason: "Requires roles:write" }
                : undefined
          : undefined
      }
    />
  );
}

const fieldRows: FieldRow[] = Array.from({ length: 6 }, (_, i) => ({
  id: `f${i}`,
  field: `Field ${i}`,
  value: `value-${i}`,
}));

const focus = (el: HTMLElement | null) => act(() => el?.focus());

const tabStops = (root: HTMLElement) =>
  root.querySelectorAll('[role="grid"] [tabindex="0"]');

describe("data-grid", () => {
  it("V1 CC-12 CC-13 CC-14: ref reaches the root, className and style merge", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <Selection ref={ref} className="extra" style={{ color: "red" }} />,
    );
    const root = container.querySelector('[data-slot="data-grid"]');
    expect(ref.current).toBe(root);
    expect(root).toHaveClass("extra");
    expect(root?.className.split(" ").at(-1)).toBe("extra");
    expect(root).toHaveAttribute(
      "style",
      expect.stringContaining("color: red"),
    );
  });

  it("V2 CC-20: data-variant and data-density mirror the props", () => {
    const { container, rerender } = renderWithProviders(
      <Selection density="compact" />,
    );
    const root = container.querySelector('[data-slot="data-grid"]');
    expect(root).toHaveAttribute("data-variant", "selection");
    expect(root).toHaveAttribute("data-density", "compact");
    rerender(<Matrix />);
    expect(container.querySelector('[data-slot="data-grid"]')).toHaveAttribute(
      "data-variant",
      "matrix",
    );
  });

  describe("V2 CC-22 state parity", () => {
    it("selected: uncontrolled and controlled", async () => {
      const onChange = vi.fn();
      const { user, unmount } = renderWithProviders(
        <Selection selectionMode="multiple" onSelectedChange={onChange} />,
      );
      await user.click(
        screen.getAllByRole("checkbox", { name: /Select artifact/ })[0]!,
      );
      expect(onChange).toHaveBeenLastCalledWith(["row-0"]);
      expect(screen.getAllByRole("row")[1]).toHaveAttribute(
        "aria-selected",
        "true",
      );
      unmount();
      const onControlled = vi.fn();
      const view = renderWithProviders(
        <Selection
          selectionMode="multiple"
          selected={[]}
          onSelectedChange={onControlled}
        />,
      );
      await view.user.click(
        screen.getAllByRole("checkbox", { name: /Select artifact/ })[0]!,
      );
      expect(onControlled).toHaveBeenLastCalledWith(["row-0"]);
      expect(screen.getAllByRole("row")[1]).toHaveAttribute(
        "aria-selected",
        "false",
      );
    });

    it("sort: click cycles asc then desc, controlled stays", async () => {
      const onSort = vi.fn();
      const { user } = renderWithProviders(
        <Selection
          columns={cols.map((c) =>
            c.id === "action" ? { ...c, sortable: true } : c,
          )}
          onSortChange={onSort}
        />,
      );
      const btn = screen.getByRole("button", { name: "Action" });
      await user.click(btn);
      expect(onSort).toHaveBeenLastCalledWith({
        key: "action",
        direction: "asc",
      });
      expect(
        screen.getByRole("columnheader", { name: "Action" }),
      ).toHaveAttribute("aria-sort", "ascending");
      await user.click(btn);
      expect(onSort).toHaveBeenLastCalledWith({
        key: "action",
        direction: "desc",
      });
    });

    it("sort controlled: the prop wins", async () => {
      const onSort = vi.fn();
      const { user } = renderWithProviders(
        <Selection
          sort={{ key: "action", direction: "desc" }}
          columns={cols.map((c) =>
            c.id === "action" ? { ...c, sortable: true } : c,
          )}
          onSortChange={onSort}
        />,
      );
      expect(
        screen.getByRole("columnheader", { name: "Action" }),
      ).toHaveAttribute("aria-sort", "descending");
      await user.click(screen.getByRole("button", { name: "Action" }));
      expect(onSort).toHaveBeenLastCalledWith({
        key: "action",
        direction: "asc",
      });
      expect(
        screen.getByRole("columnheader", { name: "Action" }),
      ).toHaveAttribute("aria-sort", "descending");
    });

    it("range: Shift+Arrow calls onRangeChange; a controlled range marks cells", async () => {
      const onRange = vi.fn();
      const range: GridRange = {
        anchor: { rowId: "row-1", columnId: "time" },
        focus: { rowId: "row-2", columnId: "action" },
      };
      const { container, user } = renderWithProviders(
        <Selection range={range} onRangeChange={onRange} />,
      );
      expect(
        container.querySelectorAll(
          '[data-slot="data-grid-cell"][data-selected], [data-slot="data-grid-row-header"][data-selected]',
        ),
      ).toHaveLength(4);
      const cell = container.querySelector<HTMLElement>(
        '[data-r="1"][data-c="0"]',
      )!;
      focus(cell);
      await user.keyboard("{Shift>}{ArrowRight}{/Shift}");
      expect(onRange).toHaveBeenCalled();
      expect(
        container.querySelectorAll(
          '[data-selected][data-slot="data-grid-cell"], [data-slot="data-grid-row-header"][data-selected]',
        ),
      ).toHaveLength(4);
    });

    it("columnVisibility: the chooser hides a column", async () => {
      const onVis = vi.fn();
      const { user, container } = renderWithProviders(
        <Selection
          columns={cols.map((c) =>
            c.id === "ip" ? { ...c, defaultVisible: true } : c,
          )}
          onColumnVisibilityChange={onVis}
          toolbar={<DataGridColumnChooser />}
        />,
      );
      expect(screen.getAllByRole("columnheader")).toHaveLength(4);
      await user.click(screen.getByRole("button", { name: "Columns" }));
      await user.click(
        await screen.findByRole("checkbox", { name: "IP address" }),
      );
      expect(onVis).toHaveBeenLastCalledWith({ ip: false });
      expect(
        screen.queryByRole("columnheader", { name: "IP address" }),
      ).toBeNull();
      expect(
        container.querySelector('[data-slot="data-grid-status"]'),
      ).toHaveTextContent("1 column hidden");
    });

    it("columnSizing and columnOrder: controlled values apply", () => {
      renderWithProviders(
        <Selection
          columnSizing={{ action: 333 }}
          columnOrder={["action", "time", "result", "ip"]}
        />,
      );
      const heads = screen.getAllByRole("columnheader");
      expect(heads[0]).toHaveTextContent("Action");
      expect(
        screen.getByRole("separator", { name: "Resize Action" }),
      ).toHaveAttribute("aria-valuenow", "333");
    });

    it("columnOrder: the chooser reorders with Alt+Arrow and reports it", async () => {
      const onOrder = vi.fn();
      const { user } = renderWithProviders(
        <Selection
          onColumnOrderChange={onOrder}
          toolbar={<DataGridColumnChooser />}
        />,
      );
      await user.click(screen.getByRole("button", { name: "Columns" }));
      const item = await screen.findByRole("checkbox", {
        name: "Timestamp (UTC)",
      });
      focus(item);
      await user.keyboard("{Alt>}{ArrowDown}{/Alt}");
      expect(onOrder).toHaveBeenLastCalledWith([
        "action",
        "time",
        "result",
        "ip",
      ]);
      const heads = screen
        .getAllByRole("columnheader")
        .map((h) => h.textContent);
      expect(heads[0]).toBe("Action");
    });
  });

  it("V3 GRD-01: warns once below 6 rows or 3 columns", () => {
    const { rerender } = renderWithProviders(
      <DataGrid<ActivityRow>
        aria-label="A"
        columns={cols}
        rows={ACTIVITY}
        getRowLabel={label}
      />,
    );
    expect(warned("GRD-01")).toBe(true);
    warns.mockClear();
    rerender(
      <DataGrid<ActivityRow>
        aria-label="A"
        columns={cols}
        rows={ACTIVITY}
        getRowLabel={label}
      />,
    );
    expect(warned("GRD-01")).toBe(false);
  });

  it("V4 GRD-02: role grid, exactly one tab stop, Tab leaves", async () => {
    const { container, user } = renderWithProviders(
      <>
        <button type="button">before</button>
        <Selection selectionMode="multiple" />
        <button type="button">after</button>
      </>,
    );
    expect(screen.getByRole("grid", { name: "Activity" })).toBeInTheDocument();
    expect(tabStops(container)).toHaveLength(1);
    await user.tab();
    expect(screen.getByRole("button", { name: "before" })).toHaveFocus();
    await user.tab();
    const stop = tabStops(container)[0] as HTMLElement;
    expect(stop).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "after" })).toHaveFocus();
  });

  it("V4 GRD-02: one tab stop with a sortable header and in a matrix (the control carries it)", () => {
    const { container, unmount } = renderWithProviders(
      <Selection columns={cols.map((c) => ({ ...c, sortable: true }))} />,
    );
    expect(tabStops(container)).toHaveLength(1);
    unmount();
    const view = renderWithProviders(<Matrix />);
    expect(tabStops(view.container)).toHaveLength(1);
  });

  it("V4 GRD-02: axe in matrix, selection, editable and loading", async () => {
    const a = renderWithProviders(<Matrix />);
    expect(await axe(a.container)).toHaveNoViolations();
    a.unmount();
    const b = renderWithProviders(
      <Selection selectionMode="multiple" defaultSelected={["row-1"]} />,
    );
    await act(async () => {
      await new Promise((r) => setTimeout(r, 100));
    });
    expect(await axe(b.container)).toHaveNoViolations();
    b.unmount();
    const c = renderWithProviders(
      <DataGrid<FieldRow>
        variant="editable"
        aria-label="Profile"
        columns={fieldColumns}
        rows={fieldRows}
        getRowLabel={(r) => r.field}
        onCommit={() => undefined}
      />,
    );
    expect(await axe(c.container)).toHaveNoViolations();
    c.unmount();
    const d = renderWithProviders(<Selection status="loading" rows={[]} />);
    expect(await axe(d.container)).toHaveNoViolations();
  });

  describe("V5 GRD-03 keyboard", () => {
    const setup = () => {
      const view = renderWithProviders(<Selection />);
      const at = (r: number, c: number) =>
        view.container.querySelector<HTMLElement>(
          `[data-r="${r}"][data-c="${c}"]`,
        )!;
      focus(at(1, 0));
      return { ...view, at };
    };

    it("arrows move one step", async () => {
      const { at, user } = setup();
      await user.keyboard("{ArrowRight}");
      expect(at(1, 1)).toHaveFocus();
      await user.keyboard("{ArrowDown}");
      expect(at(2, 1)).toHaveFocus();
      await user.keyboard("{ArrowLeft}{ArrowUp}");
      expect(at(1, 0)).toHaveFocus();
    });

    it("Home and End move within the row, Ctrl+Home and Ctrl+End in the grid", async () => {
      const { at, user } = setup();
      await user.keyboard("{End}");
      expect(at(1, 3)).toHaveFocus();
      await user.keyboard("{Home}");
      expect(at(1, 0)).toHaveFocus();
      await user.keyboard("{Control>}{End}{/Control}");
      expect(at(8, 3)).toHaveFocus();
      await user.keyboard("{Control>}{Home}{/Control}");
      expect(at(0, 0)).toHaveFocus();
    });

    it("PageDown and PageUp move a page of rows", async () => {
      const { at, user } = setup();
      await user.keyboard("{PageDown}");
      expect(at(8, 0)).toHaveFocus();
      await user.keyboard("{PageUp}");
      expect(at(0, 0)).toHaveFocus();
    });

    it("stays inside the edges", async () => {
      const { at, user } = setup();
      await user.keyboard("{ArrowLeft}");
      expect(at(1, 0)).toHaveFocus();
      await user.keyboard("{Control>}{End}{/Control}{ArrowDown}{ArrowRight}");
      expect(at(8, 3)).toHaveFocus();
    });

    it("clicking a cell moves the tab stop there", async () => {
      const { at, user, container } = setup();
      await user.click(at(3, 1));
      expect(tabStops(container)[0]).toBe(at(3, 1));
    });
  });

  describe("V6 keyboard selection", () => {
    it("Space on a cell toggles its row", async () => {
      const onChange = vi.fn();
      const { container, user } = renderWithProviders(
        <Selection selectionMode="multiple" onSelectedChange={onChange} />,
      );
      focus(container.querySelector<HTMLElement>('[data-r="2"][data-c="1"]')!);
      await user.keyboard(" ");
      expect(onChange).toHaveBeenLastCalledWith(["row-1"]);
      expect(screen.getAllByRole("row")[2]).toHaveAttribute(
        "aria-selected",
        "true",
      );
      await user.keyboard(" ");
      expect(screen.getAllByRole("row")[2]).toHaveAttribute(
        "aria-selected",
        "false",
      );
    });

    it("Ctrl+A selects every row on the page", async () => {
      const onChange = vi.fn();
      const { container, user } = renderWithProviders(
        <Selection selectionMode="multiple" onSelectedChange={onChange} />,
      );
      focus(container.querySelector<HTMLElement>('[data-r="1"][data-c="1"]')!);
      await user.keyboard("{Control>}a{/Control}");
      expect(onChange).toHaveBeenLastCalledWith(many.map((r) => r.id));
      expect(
        container.querySelector('[data-slot="data-grid"]'),
      ).toHaveAttribute("data-selecting");
      expect(
        screen.getByRole("checkbox", { name: "Select all rows on this page" }),
      ).toBeChecked();
    });

    it("Space on a matrix control toggles it and aria-checked follows", async () => {
      const onChange = vi.fn();
      const { user } = renderWithProviders(<Matrix onChange={onChange} />);
      const box = screen.getByRole("checkbox", {
        name: "Auditor, upstreams:write",
      });
      expect(box).toHaveAttribute("aria-checked", "false");
      focus(box);
      await user.keyboard(" ");
      expect(onChange).toHaveBeenCalledWith(
        { rowId: "p2", columnId: "auditor" },
        true,
      );
      expect(
        screen.getByRole("checkbox", { name: "Auditor, upstreams:write" }),
      ).toHaveAttribute("aria-checked", "true");
    });

    it("a matrix switch toggles with Space", async () => {
      const { user } = renderWithProviders(<Matrix control="switch" />);
      const sw = screen.getByRole("switch", {
        name: "Viewer, upstreams:write",
      });
      focus(sw);
      await user.keyboard(" ");
      expect(
        screen.getByRole("switch", { name: "Viewer, upstreams:write" }),
      ).toHaveAttribute("aria-checked", "true");
    });
  });

  it("V7 GRD-04: Shift+Arrow extends the range from the active cell", async () => {
    const onRange = vi.fn();
    const { container, user } = renderWithProviders(
      <Selection onRangeChange={onRange} />,
    );
    focus(container.querySelector<HTMLElement>('[data-r="1"][data-c="0"]')!);
    await user.keyboard("{Shift>}{ArrowDown}{ArrowRight}{/Shift}");
    expect(onRange).toHaveBeenLastCalledWith({
      anchor: { rowId: "row-0", columnId: "time" },
      focus: { rowId: "row-1", columnId: "action" },
    });
    expect(container.querySelectorAll("[data-selected]")).toHaveLength(4);
    await user.keyboard("{ArrowDown}");
    expect(onRange).toHaveBeenLastCalledWith(null);
    expect(container.querySelectorAll("[data-selected]")).toHaveLength(0);
  });

  it("V7 GRD-04: Escape clears the range", async () => {
    const onRange = vi.fn();
    const { container, user } = renderWithProviders(
      <Selection onRangeChange={onRange} />,
    );
    focus(container.querySelector<HTMLElement>('[data-r="1"][data-c="0"]')!);
    await user.keyboard("{Shift>}{ArrowDown}{/Shift}{Escape}");
    expect(onRange).toHaveBeenLastCalledWith(null);
  });

  describe("V8 GRD-05 chooser", () => {
    const wide: GridColumn<ActivityRow>[] = Array.from(
      { length: 10 },
      (_, i) => ({
        id: `c${i}`,
        header: `Column ${i}`,
        priority: i === 0 ? 1 : 2,
        getValue: (r) => r.id,
      }),
    );

    it("appears above 8 available columns and lists every column", async () => {
      const { user } = renderWithProviders(<Selection columns={wide} />);
      await user.click(screen.getByRole("button", { name: "Columns" }));
      const group = await screen.findByRole("group", { name: "Columns" });
      expect(within(group).getAllByRole("checkbox")).toHaveLength(10);
    });

    it("is absent at 8 columns or fewer", () => {
      renderWithProviders(<Selection columns={wide.slice(0, 8)} />);
      expect(screen.queryByRole("button", { name: "Columns" })).toBeNull();
    });

    it("locks priority 1 with aria-disabled and offers Reset columns only when different", async () => {
      const { user } = renderWithProviders(<Selection columns={wide} />);
      await user.click(screen.getByRole("button", { name: "Columns" }));
      const locked = await screen.findByRole("checkbox", {
        name: "Column 0, always shown",
      });
      expect(locked).toHaveAttribute("aria-disabled", "true");
      expect(
        screen.queryByRole("button", { name: "Reset columns" }),
      ).toBeNull();
      await user.click(screen.getByRole("checkbox", { name: "Column 3" }));
      const reset = await screen.findByRole("button", {
        name: "Reset columns",
      });
      await user.click(reset);
      expect(
        screen.queryByRole("button", { name: "Reset columns" }),
      ).toBeNull();
      expect(screen.getAllByRole("columnheader")).toHaveLength(10);
    });

    it("a consumer-placed chooser replaces the automatic one", () => {
      renderWithProviders(
        <Selection columns={wide} toolbar={<DataGridColumnChooser />} />,
      );
      expect(screen.getAllByRole("button", { name: "Columns" })).toHaveLength(
        1,
      );
    });

    it("useDataGrid reports hidden columns", async () => {
      function Probe() {
        const g = useDataGrid();
        return <span data-testid="probe">{g.hiddenColumnCount}</span>;
      }
      const { user } = renderWithProviders(
        <Selection columns={wide} toolbar={<Probe />} />,
      );
      expect(screen.getByTestId("probe")).toHaveTextContent("0");
      await user.click(screen.getByRole("button", { name: "Columns" }));
      await user.click(
        await screen.findByRole("checkbox", { name: "Column 2" }),
      );
      expect(screen.getByTestId("probe")).toHaveTextContent("1");
    });
  });

  describe("V9 GRD-10 editing", () => {
    const secret: GridColumn<FieldRow>[] = [
      fieldColumns[0]!,
      {
        id: "value",
        header: "Value",
        priority: 1,
        sensitivity: "secret",
        onRequestEdit: vi.fn(),
        getValue: (r) => r.value,
      },
      { id: "note", header: "Note", priority: 2, getValue: (r) => r.value },
    ];

    it("Enter on a sensitivity cell calls onRequestEdit and mounts no input", async () => {
      const onRequestEdit = vi.fn();
      const columns: GridColumn<FieldRow>[] = [
        secret[0]!,
        {
          ...(secret[1] as GridColumn<FieldRow> & { sensitivity: "secret" }),
          onRequestEdit,
        },
        secret[2]!,
      ];
      const { container, user } = renderWithProviders(
        <DataGrid<FieldRow>
          variant="editable"
          aria-label="Profile"
          columns={columns}
          rows={fieldRows}
          getRowLabel={(r) => r.field}
          onCommit={() => undefined}
        />,
      );
      focus(container.querySelector<HTMLElement>('[data-r="1"][data-c="1"]')!);
      await user.keyboard("{Enter}");
      expect(onRequestEdit).toHaveBeenCalledWith(fieldRows[0]);
      expect(screen.queryByRole("textbox")).toBeNull();
    });

    it("editable: Enter opens an input, Enter commits", async () => {
      const onCommit = vi.fn();
      const { container, user } = renderWithProviders(
        <DataGrid<FieldRow>
          variant="editable"
          aria-label="Profile"
          columns={fieldColumns}
          rows={fieldRows}
          getRowLabel={(r) => r.field}
          onCommit={onCommit}
        />,
      );
      const cell = container.querySelector<HTMLElement>(
        '[data-r="1"][data-c="1"]',
      )!;
      focus(cell);
      await user.keyboard("{Enter}");
      const input = await screen.findByRole("textbox");
      expect(input).toHaveFocus();
      await user.clear(input);
      await user.type(input, "renamed{Enter}");
      expect(onCommit).toHaveBeenCalledWith(
        { rowId: "f0", columnId: "value" },
        "renamed",
      );
      await waitFor(() => expect(screen.queryByRole("textbox")).toBeNull());
      expect(container.querySelector('[data-r="1"][data-c="1"]')).toHaveFocus();
    });

    it("editable: Escape cancels and restores focus", async () => {
      const onCommit = vi.fn();
      const onCancel = vi.fn();
      const { container, user } = renderWithProviders(
        <DataGrid<FieldRow>
          variant="editable"
          aria-label="Profile"
          columns={fieldColumns}
          rows={fieldRows}
          getRowLabel={(r) => r.field}
          onCommit={onCommit}
          onCancel={onCancel}
        />,
      );
      focus(container.querySelector<HTMLElement>('[data-r="1"][data-c="1"]')!);
      await user.keyboard("{Enter}");
      const input = await screen.findByRole("textbox");
      await user.type(input, "zzz{Escape}");
      expect(onCommit).not.toHaveBeenCalled();
      expect(onCancel).toHaveBeenCalled();
      await waitFor(() => expect(screen.queryByRole("textbox")).toBeNull());
      expect(container.querySelector('[data-r="1"][data-c="1"]')).toHaveFocus();
    });

    it("the first column is a read-only label and Enter there opens nothing", async () => {
      const { container, user } = renderWithProviders(
        <DataGrid<FieldRow>
          variant="editable"
          aria-label="Profile"
          columns={fieldColumns}
          rows={fieldRows}
          getRowLabel={(r) => r.field}
          onCommit={() => undefined}
        />,
      );
      focus(container.querySelector<HTMLElement>('[data-r="1"][data-c="0"]')!);
      await user.keyboard("{Enter}");
      expect(screen.queryByRole("textbox")).toBeNull();
    });
  });

  it("V10 GRD-04: a focused separator resizes by 8 px, 32 with Shift", async () => {
    const onSize = vi.fn();
    const { user } = renderWithProviders(
      <Selection
        columnSizing={undefined}
        defaultColumnSizing={{ action: 200 }}
        onColumnSizingChange={onSize}
      />,
    );
    const sep = screen.getByRole("separator", { name: "Resize Action" });
    expect(sep).toHaveAttribute("aria-valuenow", "200");
    expect(sep).toHaveAttribute("aria-orientation", "vertical");
    expect(sep).toHaveAttribute("aria-valuemin", "96");
    focus(sep);
    await user.keyboard("{ArrowRight}");
    expect(sep).toHaveAttribute("aria-valuenow", "208");
    await user.keyboard("{Shift>}{ArrowRight}{/Shift}");
    expect(sep).toHaveAttribute("aria-valuenow", "240");
    await user.keyboard("{ArrowLeft}");
    expect(onSize).toHaveBeenLastCalledWith({ action: 232 });
    expect(sep).toHaveAttribute("aria-valuenow", "232");
  });

  it("V10 GRD-04: Enter on a header cell moves focus to its separator, Escape returns", async () => {
    const { container, user } = renderWithProviders(<Selection />);
    focus(container.querySelector<HTMLElement>('[data-r="0"][data-c="1"]')!);
    await user.keyboard("{Enter}");
    expect(
      screen.getByRole("separator", { name: "Resize Action" }),
    ).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(container.querySelector('[data-r="0"][data-c="1"]')).toHaveFocus();
  });

  it("V10 GRD-04: pointer resize and keyboard resize agree", () => {
    renderWithProviders(<Selection defaultColumnSizing={{ action: 200 }} />);
    const sep = screen.getByRole("separator", { name: "Resize Action" });
    // jsdom has no PointerEvent: a MouseEvent of the same type carries the coordinates.
    const fire = (type: string, x: number) =>
      act(() => {
        sep.dispatchEvent(
          new MouseEvent(type, { button: 0, clientX: x, bubbles: true }),
        );
      });
    fire("pointerdown", 100);
    expect(sep).toHaveAttribute("data-dragging");
    expect(sep).toHaveTextContent("200 px");
    fire("pointermove", 148);
    expect(sep).toHaveAttribute("aria-valuenow", "248");
    expect(sep).toHaveTextContent("248 px");
    fire("pointerup", 148);
    expect(sep).not.toHaveAttribute("data-dragging");
    expect(sep).toHaveAttribute("aria-valuenow", "248");
  });

  it("V10: resize is not offered on a coarse pointer", () => {
    const mm = mockMatchMedia({ "(pointer: coarse)": true });
    renderWithProviders(<Selection />);
    expect(screen.queryAllByRole("separator")).toHaveLength(0);
    mm.restore();
  });

  it("V10: a column with resizable false has no separator", () => {
    renderWithProviders(
      <Selection
        columns={cols.map((c) =>
          c.id === "action" ? { ...c, resizable: false } : c,
        )}
      />,
    );
    expect(
      screen.queryByRole("separator", { name: "Resize Action" }),
    ).toBeNull();
  });

  it("V11 entry 6: read-only cells carry aria-readonly", () => {
    const { container } = renderWithProviders(
      <DataGrid<FieldRow>
        variant="editable"
        aria-label="Profile"
        columns={fieldColumns}
        rows={fieldRows}
        getRowLabel={(r) => r.field}
        onCommit={() => undefined}
      />,
    );
    const label = container.querySelector('[data-r="1"][data-c="0"]');
    const value = container.querySelector('[data-r="1"][data-c="1"]');
    expect(label).toHaveAttribute("aria-readonly", "true");
    expect(label).toHaveAttribute("data-readonly");
    expect(value).not.toHaveAttribute("aria-readonly");
    expect(value).not.toHaveAttribute("data-readonly");
  });

  describe("V12 GRD-09 matrix", () => {
    it("names every control 'row, column' with aria-checked", () => {
      renderWithProviders(<Matrix />);
      const box = screen.getByRole("checkbox", {
        name: "Auditor, governance:read",
      });
      expect(box).toHaveAttribute("aria-checked", "true");
      expect(
        screen.getByRole("checkbox", { name: "Viewer, governance:read" }),
      ).toHaveAttribute("aria-checked", "false");
      expect(screen.getAllByRole("checkbox")).toHaveLength(6 * 3);
    });

    it("the default label is 'row, column' (Auditor, governance:read)", () => {
      const roles = [
        { id: "r1", name: "Owner", grants: ["governance:read"] },
        { id: "r2", name: "Auditor", grants: ["governance:read"] },
        { id: "r3", name: "Viewer", grants: [] },
        { id: "r4", name: "Builder", grants: [] },
        { id: "r5", name: "Guest", grants: [] },
        { id: "r6", name: "Bot", grants: [] },
      ];
      renderWithProviders(
        <DataGrid<{ id: string; name: string; grants: string[] }>
          variant="matrix"
          control="checkbox"
          aria-label="Permissions by roles"
          columns={[
            { id: "role", header: "Role", priority: 1 },
            { id: "governance:read", header: "governance:read", priority: 1 },
            { id: "governance:write", header: "governance:write", priority: 1 },
          ]}
          rows={roles}
          getRowLabel={(r) => r.name}
          isChecked={(row, col) => row.grants.includes(col.id)}
          onCheckedChange={() => undefined}
        />,
      );
      expect(
        screen.getByRole("checkbox", { name: "Auditor, governance:read" }),
      ).toHaveAttribute("aria-checked", "true");
    });

    it("unavailable keeps focus and blocks the change", async () => {
      const onChange = vi.fn();
      const { user } = renderWithProviders(
        <Matrix unavailable onChange={onChange} />,
      );
      const box = screen.getByRole("checkbox", { name: "Owner, tokens:write" });
      expect(box).toHaveAttribute("aria-disabled", "true");
      focus(box);
      expect(box).toHaveFocus();
      await user.keyboard(" ");
      await user.click(box);
      expect(onChange).not.toHaveBeenCalled();
      expect(box).toHaveFocus();
    });

    it("a pending promise marks the cell and blocks re-activation", async () => {
      let resolve!: () => void;
      const onChange = vi.fn(() => new Promise<void>((r) => (resolve = r)));
      const { user, container } = renderWithProviders(
        <Matrix control="switch" onChange={onChange} />,
      );
      const sw = screen.getByRole("switch", {
        name: "Viewer, upstreams:write",
      });
      await user.click(sw);
      expect(container.querySelector("[data-loading]")).not.toBeNull();
      await user.click(
        screen.getByRole("switch", { name: "Viewer, upstreams:write" }),
      );
      expect(onChange).toHaveBeenCalledTimes(1);
      await act(async () => resolve());
      await waitFor(() =>
        expect(
          container.querySelector('[data-slot="data-grid-cell"][data-loading]'),
        ).toBeNull(),
      );
    });

    it("the label column is a rowheader and controls carry the tab stop", () => {
      const { container } = renderWithProviders(<Matrix />);
      expect(screen.getAllByRole("rowheader")).toHaveLength(6);
      const stop = tabStops(container)[0]!;
      expect(stop.getAttribute("role")).toBe("rowheader");
    });

    it("arrow keys land on the control of a matrix cell", async () => {
      const { container, user } = renderWithProviders(<Matrix />);
      focus(container.querySelector<HTMLElement>('[data-r="1"][data-c="0"]')!);
      await user.keyboard("{ArrowRight}");
      expect(
        screen.getByRole("checkbox", { name: "Owner, upstreams:read" }),
      ).toHaveFocus();
      expect(tabStops(container)[0]).toBe(
        screen.getByRole("checkbox", { name: "Owner, upstreams:read" }),
      );
    });
  });

  describe("V13 CC-43 states", () => {
    it("shows the loading skeleton only after 300 ms", () => {
      vi.useFakeTimers();
      const { container } = renderWithProviders(
        <Selection status="loading" rows={[]} />,
      );
      expect(
        container.querySelector('[data-slot="data-grid-row"][data-skeleton]'),
      ).toBeNull();
      expect(screen.getByRole("grid")).toHaveAttribute("aria-busy", "true");
      act(() => {
        vi.advanceTimersByTime(320);
      });
      expect(
        container.querySelectorAll("[data-skeleton]").length,
      ).toBeGreaterThan(0);
      expect(
        container.querySelector('[data-slot="data-grid"]'),
      ).toHaveAttribute("data-loading");
    });

    it("renders the empty region", () => {
      const { container } = renderWithProviders(<Selection rows={[]} />);
      expect(
        container.querySelector('[data-slot="data-grid-empty"]'),
      ).toHaveTextContent("No rows to show");
    });

    it("renders the error with Try again", async () => {
      const onRetry = vi.fn();
      const { user } = renderWithProviders(
        <Selection
          status="error"
          error={{ message: "Could not load activity.", onRetry }}
          rows={[]}
        />,
      );
      expect(screen.getByText("Could not load activity.")).toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: "Try again" }));
      expect(onRetry).toHaveBeenCalled();
    });
  });

  describe("V14 GRD-08 matrix limits", () => {
    it("throws in dev for 13 columns", () => {
      const columns: GridColumn<PermissionRow>[] = Array.from(
        { length: 13 },
        (_, i) => ({
          id: `c${i}`,
          header: `Role ${i}`,
          priority: 1,
        }),
      );
      expect(() => renderWithProviders(<Matrix columns={columns} />)).toThrow(
        /GRD-08/,
      );
    });

    it("throws in dev for 41 rows", () => {
      const rows = Array.from({ length: 41 }, (_, i) => ({
        id: `r${i}`,
        name: `p${i}:read`,
        grants: [],
      }));
      expect(() => renderWithProviders(<Matrix rows={rows} />)).toThrow(
        /GRD-08/,
      );
    });

    it("accepts 12 columns and 40 rows", () => {
      const columns: GridColumn<PermissionRow>[] = Array.from(
        { length: 12 },
        (_, i) => ({
          id: `c${i}`,
          header: `Role ${i}`,
          priority: 1,
        }),
      );
      const rows = Array.from({ length: 40 }, (_, i) => ({
        id: `r${i}`,
        name: `p${i}:read`,
        grants: [],
      }));
      expect(() =>
        renderWithProviders(<Matrix columns={columns} rows={rows} />),
      ).not.toThrow();
    });
  });

  describe("V15 GRD-07 narrow form", () => {
    const at = (width: number, ui: React.ReactElement) => {
      const ro = mockResizeObserver();
      const view = renderWithProviders(ui);
      const root = view.container.querySelector<HTMLElement>(
        '[data-slot="data-grid"]',
      )!;
      ro.fire(root, { width });
      return { ...view, ro };
    };

    it("719 renders a table and no grid; 720 renders the grid", () => {
      const a = at(719, <Selection />);
      expect(screen.queryByRole("grid")).toBeNull();
      expect(
        screen.getByRole("table", { name: "Activity" }),
      ).toBeInTheDocument();
      a.ro.restore();
      a.unmount();
      const b = at(720, <Selection />);
      expect(screen.getByRole("grid")).toBeInTheDocument();
      expect(screen.queryByRole("table")).toBeNull();
      b.ro.restore();
    });

    it("editing moves to a drawer below 720", async () => {
      const onCommit = vi.fn();
      const view = at(
        600,
        <DataGrid<FieldRow>
          variant="editable"
          aria-label="Profile"
          columns={fieldColumns}
          rows={fieldRows}
          getRowLabel={(r) => r.field}
          onCommit={onCommit}
        />,
      );
      await view.user.click(
        screen.getByRole("button", { name: "Edit Field 0" }),
      );
      const dialog = await screen.findByRole("dialog", {
        name: "Edit Field 0",
      });
      const input = within(dialog).getByRole("textbox", { name: "Value" });
      await view.user.clear(input);
      await view.user.type(input, "changed");
      await view.user.click(
        within(dialog).getByRole("button", { name: "Save changes" }),
      );
      expect(onCommit).toHaveBeenCalledWith(
        { rowId: "f0", columnId: "value" },
        "changed",
      );
      view.ro.restore();
    });

    it("a matrix uses renderNarrow", () => {
      const ro = mockResizeObserver();
      const { container } = renderWithProviders(
        <DataGrid<PermissionRow>
          variant="matrix"
          control="switch"
          aria-label="Roles"
          columns={permissionColumns}
          rows={PERMISSIONS}
          getRowLabel={(r) => r.name}
          isChecked={() => false}
          onCheckedChange={() => undefined}
          renderNarrow={({ rows }) => (
            <ul>
              {rows.map((r) => (
                <li key={r.id}>{r.name}</li>
              ))}
            </ul>
          )}
        />,
      );
      ro.fire(
        container.querySelector<HTMLElement>('[data-slot="data-grid"]')!,
        { width: 500 },
      );
      expect(screen.queryByRole("grid")).toBeNull();
      expect(screen.getAllByRole("listitem")).toHaveLength(5);
      ro.restore();
    });

    it("720 to 959 removes priority 3 columns and 960 restores them", () => {
      const ro = mockResizeObserver();
      const { container } = renderWithProviders(
        <Selection
          columns={cols.map((c) =>
            c.id === "ip" ? { ...c, defaultVisible: true } : c,
          )}
        />,
      );
      const root = container.querySelector<HTMLElement>(
        '[data-slot="data-grid"]',
      )!;
      ro.fire(root, { width: 959 });
      expect(
        screen.queryByRole("columnheader", { name: "IP address" }),
      ).toBeNull();
      ro.fire(root, { width: 960 });
      expect(
        screen.getByRole("columnheader", { name: "IP address" }),
      ).toBeInTheDocument();
      ro.restore();
    });

    it("resize is off between 720 and 959 when fewer than 4 columns fit", () => {
      const ro = mockResizeObserver();
      const { container } = renderWithProviders(
        <Selection columns={cols.slice(0, 3)} />,
      );
      const root = container.querySelector<HTMLElement>(
        '[data-slot="data-grid"]',
      )!;
      ro.fire(root, { width: 900 });
      expect(screen.queryAllByRole("separator")).toHaveLength(0);
      ro.fire(root, { width: 1000 });
      expect(screen.queryAllByRole("separator").length).toBeGreaterThan(0);
      ro.restore();
    });
  });

  it("virtualize: sets aria-rowcount and aria-rowindex on windowed rows", async () => {
    const rect = vi
      .spyOn(HTMLElement.prototype, "getBoundingClientRect")
      .mockReturnValue({
        x: 0,
        y: 0,
        top: 0,
        left: 0,
        right: 1000,
        bottom: 400,
        width: 1000,
        height: 400,
        toJSON: () => ({}),
      });
    // The virtualizer reads offsetHeight and offsetWidth of the scroll element.
    const oh = vi
      .spyOn(HTMLElement.prototype, "offsetHeight", "get")
      .mockReturnValue(400);
    const ow = vi
      .spyOn(HTMLElement.prototype, "offsetWidth", "get")
      .mockReturnValue(1000);
    const rows = manyActivity(300);
    renderWithProviders(
      <DataGrid<ActivityRow>
        aria-label="Big"
        columns={cols}
        rows={rows}
        getRowLabel={label}
        totalRowCount={300}
        virtualize={{ overscan: 2 }}
      />,
    );
    const grid = screen.getByRole("grid");
    expect(grid).toHaveAttribute("aria-rowcount", "301");
    await waitFor(() => {
      const windowed = screen.getAllByRole("row");
      expect(windowed.length).toBeLessThan(301);
      expect(windowed[0]).toHaveAttribute("aria-rowindex", "1");
      expect(windowed[1]).toHaveAttribute("aria-rowindex", "2");
    });
    rect.mockRestore();
    oh.mockRestore();
    ow.mockRestore();
  });

  it("aria-rowcount is -1 when the total is unknown and aria-colcount counts every column", () => {
    renderWithProviders(<Selection selectionMode="multiple" />);
    const grid = screen.getByRole("grid");
    expect(grid).toHaveAttribute("aria-rowcount", "-1");
    expect(grid).toHaveAttribute("aria-colcount", "5");
    expect(grid).toHaveAttribute("aria-multiselectable", "true");
  });

  it("aria-colindex refers to the full column set when columns are hidden", () => {
    renderWithProviders(<Selection />);
    expect(
      screen.getByRole("columnheader", { name: "Result" }),
    ).toHaveAttribute("aria-colindex", "3");
  });

  it("E-02: a sparkline column in a compact grid throws in dev", () => {
    expect(() =>
      renderWithProviders(
        <Selection
          density="compact"
          columns={cols.map((c) =>
            c.id === "ip" ? { ...c, sparkline: true } : c,
          )}
        />,
      ),
    ).toThrow(/E-02/);
    expect(() =>
      renderWithProviders(
        <Selection
          columns={cols.map((c) =>
            c.id === "ip" ? { ...c, sparkline: true } : c,
          )}
        />,
      ),
    ).not.toThrow();
  });

  it("a range menu renders the consumer content", () => {
    renderWithProviders(
      <Selection
        defaultRange={{
          anchor: { rowId: "row-0", columnId: "time" },
          focus: { rowId: "row-1", columnId: "time" },
        }}
        rangeMenu={(r) => <button type="button">Copy {r.focus.rowId}</button>}
      />,
    );
    expect(screen.getByText("Copy row-1")).toBeInTheDocument();
  });

  it("status strip: shows counts and announces on change", async () => {
    const { user, container } = renderWithProviders(
      <Selection selectionMode="multiple" />,
    );
    expect(
      container.querySelector('[data-slot="data-grid-status"]'),
    ).toBeNull();
    await user.click(
      screen.getAllByRole("checkbox", { name: /Select artifact/ })[0]!,
    );
    expect(
      container.querySelector('[data-slot="data-grid-status"]'),
    ).toHaveTextContent("1 selected");
  });

  it("V7 GRD-04: dragging a header onto another reorders the columns", () => {
    const onOrder = vi.fn();
    renderWithProviders(<Selection onColumnOrderChange={onOrder} />);
    const from = screen.getByRole("columnheader", { name: "Result" });
    const to = screen.getByRole("columnheader", { name: "Timestamp (UTC)" });
    fireEvent.dragStart(from, { dataTransfer: { effectAllowed: "" } });
    fireEvent.dragOver(to);
    fireEvent.drop(to);
    expect(onOrder).toHaveBeenLastCalledWith([
      "result",
      "time",
      "action",
      "ip",
    ]);
    expect(screen.getAllByRole("columnheader")[0]).toHaveTextContent("Result");
  });

  it("V7: headers are not draggable on a coarse pointer", () => {
    const mm = mockMatchMedia({ "(pointer: coarse)": true });
    renderWithProviders(<Selection />);
    expect(
      screen.getByRole("columnheader", { name: "Result" }),
    ).not.toHaveAttribute("draggable");
    mm.restore();
  });

  it("V4 GRD-02: axe with the chooser open, a range menu and the narrow form", async () => {
    const wide = Array.from({ length: 10 }, (_, i) => ({
      id: `c${i}`,
      header: `Column ${i}`,
      priority: (i === 0 ? 1 : 2) as 1 | 2,
      getValue: (r: ActivityRow) => r.id,
    }));
    const a = renderWithProviders(<Selection columns={wide} />);
    await a.user.click(screen.getByRole("button", { name: "Columns" }));
    await screen.findByRole("group", { name: "Columns" });
    // Let the popper finish positioning (its state updates arrive after the open).
    await act(async () => {
      await new Promise((r) => setTimeout(r, 100));
    });
    expect(await axe(document.body)).toHaveNoViolations();
    a.unmount();
    const b = renderWithProviders(
      <Selection
        defaultRange={{
          anchor: { rowId: "row-0", columnId: "time" },
          focus: { rowId: "row-1", columnId: "action" },
        }}
        rangeMenu={() => <button type="button">Copy</button>}
      />,
    );
    await act(async () => {
      await new Promise((r) => setTimeout(r, 100));
    });
    expect(await axe(b.container)).toHaveNoViolations();
    b.unmount();
    const ro = mockResizeObserver();
    const c = renderWithProviders(<Selection selectionMode="multiple" />);
    ro.fire(
      c.container.querySelector<HTMLElement>('[data-slot="data-grid"]')!,
      { width: 500 },
    );
    expect(await axe(c.container)).toHaveNoViolations();
    ro.restore();
  });

  it("the Enter key moves from a range to its menu in a non-editable grid", async () => {
    const { container, user } = renderWithProviders(
      <Selection
        defaultRange={{
          anchor: { rowId: "row-0", columnId: "time" },
          focus: { rowId: "row-1", columnId: "action" },
        }}
        rangeMenu={() => <button type="button">Copy</button>}
      />,
    );
    await act(async () => {
      await new Promise((r) => setTimeout(r, 100));
    });
    focus(container.querySelector<HTMLElement>('[data-r="2"][data-c="1"]'));
    await user.keyboard("{Enter}");
    expect(screen.getByText("Copy")).toHaveFocus();
  });

  it("focus returns to the active cell after the chooser closes and after the rows change", async () => {
    const wide = Array.from({ length: 10 }, (_, i) => ({
      id: `c${i}`,
      header: `Column ${i}`,
      priority: (i === 0 ? 1 : 2) as 1 | 2,
      getValue: (r: ActivityRow) => r.id,
    }));
    const { container, user, rerender } = renderWithProviders(
      <Selection columns={wide} />,
    );
    const cell = () =>
      container.querySelector<HTMLElement>('[data-r="2"][data-c="1"]');
    focus(cell());
    await user.click(screen.getByRole("button", { name: "Columns" }));
    await screen.findByRole("group", { name: "Columns" });
    await user.keyboard("{Escape}");
    await waitFor(() => expect(cell()).toHaveFocus());
    rerender(
      <Selection
        columns={wide}
        rows={manyActivity(8).map((r) => ({ ...r, id: `next-${r.id}` }))}
      />,
    );
    await waitFor(() => expect(cell()).toHaveFocus());
  });

  it("V16 CC-36: messages override the copy", async () => {
    renderWithProviders(
      <Selection
        selectionMode="multiple"
        messages={{
          selectAllLabel: "Alle auswaehlen",
          resizeLabel: (h) => `Breite ${h}`,
          statusStrip: (n) => `${n} gewaehlt`,
        }}
      />,
    );
    expect(
      screen.getByRole("checkbox", { name: "Alle auswaehlen" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("separator", { name: "Breite Action" }),
    ).toBeInTheDocument();
  });

  it("exposes the default messages", () => {
    const { container } = renderWithProviders(
      <Selection
        selectionMode="multiple"
        defaultSelected={[many[0]!.id, many[1]!.id, many[2]!.id]}
      />,
    );
    expect(
      container.querySelector('[data-slot="data-grid-status"]'),
    ).toHaveTextContent("3 selected");
  });
});
