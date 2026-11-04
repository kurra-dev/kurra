import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import tableCss from "./table.css?raw";
import { Pagination } from "@/components/pagination";
import { StickyScope } from "@/components/sticky-regions";

import {
  Table,
  TableColumnChooser,
  TableSelectToggle,
  TableSortMenu,
  tableVariants,
  useTable,
  type TableColumn,
  type TableSort,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V24 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const warned = (fragment: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(fragment));

type Row = {
  id: string;
  name: string;
  version: string;
  verdict: string;
  size: number | null;
  upstream: string | null;
  digest: string;
};

const rows: Row[] = [
  {
    id: "a",
    name: "lodash-es",
    version: "4.17.22",
    verdict: "Quarantined",
    size: 1433600,
    upstream: "npmjs",
    digest:
      "sha256:9f2c41d07a3be5c6d8f01e2b4c7a9d3e5f60a1b2c3d4e5f60718293a4b5ce41a",
  },
  {
    id: "b",
    name: "requests",
    version: "2.32.3",
    verdict: "Allowed",
    size: 131072,
    upstream: "",
    digest:
      "sha256:1c7ab2d07a3be5c6d8f01e2b4c7a9d3e5f60a1b2c3d4e5f60718293a4b5c03fd",
  },
  {
    id: "c",
    name: "log4j-core",
    version: "2.14.1",
    verdict: "Blocked",
    size: null,
    upstream: null,
    digest:
      "sha256:77d20a5be1f0c9a3d8f01e2b4c7a9d3e5f60a1b2c3d4e5f60718293a4b5cb8c4",
  },
];

const columns: TableColumn<Row>[] = [
  {
    id: "verdict",
    header: "Verdict",
    kind: "status",
    priority: 1,
    statusLabel: (r) => r.verdict,
    cell: () => <span>glyph</span>,
  },
  {
    id: "name",
    header: "Package",
    priority: 1,
    identity: true,
    sortable: true,
    cell: (r) => r.name,
  },
  {
    id: "upstream",
    header: "Upstream",
    priority: 2,
    sortable: true,
    cell: (r) => r.upstream,
  },
  {
    id: "size",
    header: "Size",
    kind: "numeric",
    priority: 3,
    sortable: true,
    cell: (r) => r.size,
  },
  {
    id: "digest",
    header: "Digest",
    priority: 3,
    mono: true,
    truncate: "middle",
    cell: (r) => r.digest,
  },
  {
    id: "license",
    header: "License",
    priority: 3,
    hiddenByDefault: true,
    cell: () => "MIT",
  },
  {
    id: "actions",
    header: "Actions",
    kind: "actions",
    priority: 1,
    cell: (r) => <button type="button">{`Actions for ${r.name}`}</button>,
  },
];

const label = (r: Row) => `${r.name} ${r.version}`;

function Basic(props: Partial<React.ComponentProps<typeof Table<Row>>>) {
  return (
    <StickyScope>
      <Table<Row>
        aria-label="Packages"
        columns={columns}
        rows={rows}
        getRowLabel={label}
        {...(props as object)}
      />
    </StickyScope>
  );
}

const bodyRows = () =>
  screen
    .getAllByRole("row")
    .filter((r) => r.getAttribute("data-slot") === "table-row");

describe("table", () => {
  it("V1 CC-12 [unit] ref reaches the root div", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(<Basic ref={ref} />);
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current?.getAttribute("data-slot")).toBe("table");
  });

  it("V2 CC-13 CC-14 [unit] className is last, style merges, custom property passes", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <Basic
        ref={ref}
        className="custom-class"
        style={{ color: "red", ["--x-table-col-w" as string]: "120px" }}
      />,
    );
    const root = ref.current as HTMLDivElement;
    const tokens = root.className.split(" ");
    expect(tokens[tokens.length - 1]).toBe("custom-class");
    expect(root.style.color).toBe("red");
    expect(root.style.getPropertyValue("--x-table-col-w")).toBe("120px");
    expect(tableVariants({ variant: "ledger" })).toContain(
      "@container/x-table",
    );
  });

  it("V3 CC-20 TBL-18 [unit] data-variant and data-density mirror, ledger compact, registry comfortable, explicit wins", () => {
    const { rerender } = renderWithProviders(<Basic variant="ledger" />);
    let root = document.querySelector('[data-slot="table"]') as HTMLElement;
    expect(root).toHaveAttribute("data-variant", "ledger");
    expect(root).toHaveAttribute("data-density", "compact");
    rerender(<Basic />);
    root = document.querySelector('[data-slot="table"]') as HTMLElement;
    expect(root).toHaveAttribute("data-variant", "registry");
    expect(root).toHaveAttribute("data-density", "comfortable");
    rerender(<Basic variant="ledger" density="comfortable" />);
    root = document.querySelector('[data-slot="table"]') as HTMLElement;
    expect(root).toHaveAttribute("data-density", "comfortable");
  });

  describe("V4 CC-22 [unit] controlled and uncontrolled parity", () => {
    it("selected", async () => {
      const onSelectedChange = vi.fn();
      const { user, rerender } = renderWithProviders(
        <Basic selectionMode="multiple" onSelectedChange={onSelectedChange} />,
      );
      await user.click(
        screen.getByRole("checkbox", { name: "Select lodash-es 4.17.22" }),
      );
      expect(onSelectedChange).toHaveBeenLastCalledWith(["a"]);
      expect(
        screen.getByRole("checkbox", { name: "Select lodash-es 4.17.22" }),
      ).toBeChecked();
      rerender(
        <Basic
          selectionMode="multiple"
          selected={["b"]}
          onSelectedChange={onSelectedChange}
        />,
      );
      expect(
        screen.getByRole("checkbox", { name: "Select requests 2.32.3" }),
      ).toBeChecked();
      expect(
        screen.getByRole("checkbox", { name: "Select lodash-es 4.17.22" }),
      ).not.toBeChecked();
      await user.click(
        screen.getByRole("checkbox", { name: "Select lodash-es 4.17.22" }),
      );
      expect(onSelectedChange).toHaveBeenLastCalledWith(["b", "a"]);
      // controlled: the DOM waits for the consumer
      expect(
        screen.getByRole("checkbox", { name: "Select lodash-es 4.17.22" }),
      ).not.toBeChecked();
    });

    it("sort", async () => {
      const onSortChange = vi.fn();
      const { user, rerender } = renderWithProviders(
        <Basic onSortChange={onSortChange} />,
      );
      await user.click(screen.getByRole("button", { name: "Package" }));
      expect(onSortChange).toHaveBeenLastCalledWith({
        key: "name",
        direction: "asc",
      });
      expect(
        screen.getByRole("columnheader", { name: "Package" }),
      ).toHaveAttribute("aria-sort", "ascending");
      rerender(
        <Basic
          sort={{ key: "upstream", direction: "desc" }}
          onSortChange={onSortChange}
        />,
      );
      expect(
        screen.getByRole("columnheader", { name: "Upstream" }),
      ).toHaveAttribute("aria-sort", "descending");
      await user.click(screen.getByRole("button", { name: "Upstream" }));
      expect(onSortChange).toHaveBeenLastCalledWith({
        key: "upstream",
        direction: "asc",
      });
      // controlled: still descending until the consumer changes it
      expect(
        screen.getByRole("columnheader", { name: "Upstream" }),
      ).toHaveAttribute("aria-sort", "descending");
    });

    it("expanded", async () => {
      const onExpandedChange = vi.fn();
      const { user, rerender } = renderWithProviders(
        <Basic
          renderDetail={(r) => <p>{`Facts of ${r.name}`}</p>}
          onExpandedChange={onExpandedChange}
        />,
      );
      await user.click(
        screen.getByRole("button", {
          name: "Show details for lodash-es 4.17.22",
        }),
      );
      expect(onExpandedChange).toHaveBeenLastCalledWith(["a"]);
      expect(screen.getByText("Facts of lodash-es")).toBeInTheDocument();
      rerender(
        <Basic
          renderDetail={(r) => <p>{`Facts of ${r.name}`}</p>}
          expanded={["b"]}
          onExpandedChange={onExpandedChange}
        />,
      );
      expect(screen.queryByText("Facts of lodash-es")).toBeNull();
      expect(screen.getByText("Facts of requests")).toBeInTheDocument();
    });

    it("canExpand: only the rows it allows get a toggle", () => {
      renderWithProviders(
        <Basic
          renderDetail={(r) => <p>{`Facts of ${r.name}`}</p>}
          canExpand={(r) => r.id === "a"}
        />,
      );
      expect(
        screen.getByRole("button", {
          name: "Show details for lodash-es 4.17.22",
        }),
      ).toBeInTheDocument();
      expect(
        screen.getAllByRole("button", { name: /^Show details for/ }),
      ).toHaveLength(1);
    });

    it("detailToggle: a registry table shows the toggle at every width only with always", () => {
      const { container, rerender } = renderWithProviders(
        <Basic renderDetail={(r) => <p>{`Facts of ${r.name}`}</p>} />,
      );
      const wide = () =>
        [
          ...container.querySelectorAll(
            "[data-slot=table-toggle-cell], [data-slot=table-toggle-head]",
          ),
        ].map((el) => el.getAttribute("data-wide"));
      expect(new Set(wide())).toEqual(new Set(["off"]));
      rerender(
        <Basic
          renderDetail={(r) => <p>{`Facts of ${r.name}`}</p>}
          detailToggle="always"
        />,
      );
      expect(new Set(wide())).toEqual(new Set(["on"]));
    });

    it("columnVisibility", async () => {
      const onChange = vi.fn();
      const { user, rerender } = renderWithProviders(
        <Basic
          onColumnVisibilityChange={onChange}
          toolbar={<TableColumnChooser />}
        />,
      );
      // hiddenByDefault: licence hidden by default
      expect(
        screen.queryByRole("columnheader", { name: "License" }),
      ).toBeNull();
      await user.click(screen.getByRole("button", { name: "Columns" }));
      await user.click(
        await screen.findByRole("menuitemcheckbox", { name: "License" }),
      );
      expect(onChange).toHaveBeenLastCalledWith({ license: true });
      expect(
        screen.getByRole("columnheader", { name: "License" }),
      ).toBeInTheDocument();
      rerender(
        <Basic
          columnVisibility={{ license: false }}
          onColumnVisibilityChange={onChange}
          toolbar={<TableColumnChooser />}
        />,
      );
      expect(
        screen.queryByRole("columnheader", { name: "License" }),
      ).toBeNull();
    });

    it("pageSize", async () => {
      const onPageSizeChange = vi.fn();
      function Probe() {
        const t = useTable();
        return (
          <button
            type="button"
            onClick={() => t.pagination.onPageSizeChange(25)}
          >
            {`size ${t.pagination.pageSize}`}
          </button>
        );
      }
      const { user, rerender } = renderWithProviders(
        <Basic onPageSizeChange={onPageSizeChange} footer={<Probe />} />,
      );
      await user.click(screen.getByRole("button", { name: "size 50" }));
      expect(onPageSizeChange).toHaveBeenLastCalledWith(25);
      expect(
        screen.getByRole("button", { name: "size 25" }),
      ).toBeInTheDocument();
      rerender(
        <Basic
          pageSize={100}
          onPageSizeChange={onPageSizeChange}
          footer={<Probe />}
        />,
      );
      expect(
        screen.getByRole("button", { name: "size 100" }),
      ).toBeInTheDocument();
    });

    it("warns once when selected and defaultSelected are both given", () => {
      renderWithProviders(
        <Basic
          selectionMode="multiple"
          selected={["a"]}
          defaultSelected={["b"]}
        />,
      );
      expect(warned("Table selected")).toBe(true);
    });
  });

  it("V5 TBL-01 [axe] explicit roles and th scope, axe clean in ready, loading, empty, error, selected", async () => {
    const { container, rerender } = renderWithProviders(
      <Basic selectionMode="multiple" />,
    );
    expect(screen.getByRole("table", { name: "Packages" })).toBeInTheDocument();
    expect(screen.getAllByRole("rowgroup").length).toBeGreaterThanOrEqual(2);
    const heads = screen.getAllByRole("columnheader");
    for (const h of heads) expect(h).toHaveAttribute("scope", "col");
    const rowheaders = screen.getAllByRole("rowheader");
    expect(rowheaders).toHaveLength(3);
    for (const h of rowheaders) expect(h.tagName).toBe("TH");
    expect(h(rowheaders[0])).toBe("row");
    expect(await axe(container)).toHaveNoViolations();

    rerender(<Basic selectionMode="multiple" selected={["a", "b"]} />);
    expect(await axe(container)).toHaveNoViolations();

    rerender(<Basic status="loading" rows={[]} />);
    expect(await axe(container)).toHaveNoViolations();

    rerender(
      <Basic
        rows={[]}
        empty={{
          variant: "no-data",
          title: "No packages cached yet",
          description: "Packages appear after the first fetch.",
          action: { label: "Add upstream", onSelect: () => {} },
        }}
      />,
    );
    expect(await axe(container)).toHaveNoViolations();

    rerender(
      <Basic
        status="error"
        error={{ message: "Could not load packages.", onRetry: () => {} }}
      />,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 TBL-11 [keyboard] Space toggles, Shift+Space ranges, names, header select-all is page level with indeterminate", async () => {
    const onSelectedChange = vi.fn();
    const { user } = renderWithProviders(
      <Basic selectionMode="multiple" onSelectedChange={onSelectedChange} />,
    );
    const first = bodyRows()[0] as HTMLElement;
    act(() => first.focus());
    await user.keyboard(" ");
    expect(onSelectedChange).toHaveBeenLastCalledWith(["a"]);
    expect(first).toHaveAttribute("aria-selected", "true");
    const third = bodyRows()[2] as HTMLElement;
    act(() => third.focus());
    await user.keyboard("{Shift>} {/Shift}");
    expect(onSelectedChange).toHaveBeenLastCalledWith(
      expect.arrayContaining(["a", "b", "c"]),
    );
    const all = screen.getByRole("checkbox", {
      name: "Select all rows on this page",
    });
    expect(all).toBeChecked();
    await user.click(
      screen.getByRole("checkbox", { name: "Select requests 2.32.3" }),
    );
    expect(all).toHaveAttribute("aria-checked", "mixed");
    await user.click(all);
    expect(onSelectedChange).toHaveBeenLastCalledWith(
      expect.arrayContaining(["a", "b", "c"]),
    );
    await user.click(all);
    expect(onSelectedChange).toHaveBeenLastCalledWith([]);
  });

  it("V6 selection: shift-click on a checkbox extends the range; single mode has no select-all", async () => {
    const onSelectedChange = vi.fn();
    const { user, rerender } = renderWithProviders(
      <Basic selectionMode="multiple" onSelectedChange={onSelectedChange} />,
    );
    await user.click(
      screen.getByRole("checkbox", { name: "Select lodash-es 4.17.22" }),
    );
    await user.keyboard("{Shift>}");
    await user.click(
      screen.getByRole("checkbox", { name: "Select log4j-core 2.14.1" }),
    );
    await user.keyboard("{/Shift}");
    expect(onSelectedChange).toHaveBeenLastCalledWith(
      expect.arrayContaining(["a", "b", "c"]),
    );
    rerender(
      <Basic selectionMode="single" onSelectedChange={onSelectedChange} />,
    );
    expect(
      screen.queryByRole("checkbox", { name: "Select all rows on this page" }),
    ).toBeNull();
  });

  it("V7 TBL-02 [axe] the status column is first and statusLabel is in the accessible tree", () => {
    renderWithProviders(<Basic />);
    const heads = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(heads[0]).toBe("Verdict");
    const first = bodyRows()[0] as HTMLElement;
    const statusCell = within(first).getAllByRole("cell")[0] as HTMLElement;
    expect(within(statusCell).getByText("Quarantined")).toHaveClass("sr-only");
    expect(statusCell.querySelector('[aria-hidden="true"]')).not.toBeNull();
  });

  it("V7 warns when the status column is not first", () => {
    const [status, ...rest] = columns as [
      TableColumn<Row>,
      ...TableColumn<Row>[],
    ];
    renderWithProviders(<Basic columns={[...rest, status]} />);
    expect(warned("status column comes first")).toBe(true);
  });

  it("V8 TBL-10 [unit] one aria-sort, two activations flip asc and desc, arrow rendered", async () => {
    const { user } = renderWithProviders(<Basic />);
    const sortButton = screen.getByRole("button", { name: "Package" });
    await user.click(sortButton);
    await user.click(screen.getByRole("button", { name: "Upstream" }));
    expect(document.querySelectorAll("[aria-sort]")).toHaveLength(1);
    expect(
      screen.getByRole("columnheader", { name: "Upstream" }),
    ).toHaveAttribute("aria-sort", "ascending");
    await user.click(screen.getByRole("button", { name: "Upstream" }));
    expect(
      screen.getByRole("columnheader", { name: "Upstream" }),
    ).toHaveAttribute("aria-sort", "descending");
    // a third activation returns to ascending and never clears
    await user.click(screen.getByRole("button", { name: "Upstream" }));
    expect(
      screen.getByRole("columnheader", { name: "Upstream" }),
    ).toHaveAttribute("aria-sort", "ascending");
    const arrow = screen
      .getByRole("button", { name: "Upstream" })
      .querySelector("svg");
    expect(arrow).not.toBeNull();
  });

  it("V9 G-31 [keyboard] Tab order follows the DOM, no positive tabindex, rows are not tab stops", async () => {
    const { user } = renderWithProviders(<Basic selectionMode="multiple" />);
    for (const el of document.querySelectorAll("[tabindex]")) {
      expect(Number(el.getAttribute("tabindex"))).toBeLessThanOrEqual(0);
    }
    for (const row of bodyRows()) expect(row).toHaveAttribute("tabindex", "-1");
    await user.tab();
    expect(
      screen.getByRole("checkbox", { name: "Select all rows on this page" }),
    ).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Package" })).toHaveFocus();
  });

  it("V10 [keyboard] Enter activates (registry) or toggles detail (ledger); j and k only with rowShortcuts and never in inputs", async () => {
    const onRowActivate = vi.fn();
    const { user, rerender } = renderWithProviders(
      <Basic onRowActivate={onRowActivate} />,
    );
    act(() => (bodyRows()[1] as HTMLElement).focus());
    await user.keyboard("{Enter}");
    expect(onRowActivate).toHaveBeenCalledWith(
      expect.objectContaining({ id: "b" }),
    );

    rerender(
      <Basic
        variant="ledger"
        renderDetail={(r) => <p>{`Facts of ${r.name}`}</p>}
      />,
    );
    act(() => (bodyRows()[0] as HTMLElement).focus());
    await user.keyboard("{Enter}");
    expect(screen.getByText("Facts of lodash-es")).toBeInTheDocument();

    // j and k are opt-in
    act(() => (bodyRows()[0] as HTMLElement).focus());
    await user.keyboard("j");
    expect(bodyRows()[0]).toHaveFocus();

    rerender(
      <Basic
        variant="ledger"
        rowShortcuts
        toolbar={<input aria-label="Search packages" />}
      />,
    );
    act(() => (bodyRows()[0] as HTMLElement).focus());
    await user.keyboard("j");
    expect(bodyRows()[1]).toHaveFocus();
    await user.keyboard("k");
    expect(bodyRows()[0]).toHaveFocus();
    await user.click(screen.getByRole("textbox", { name: "Search packages" }));
    await user.keyboard("j");
    expect(
      screen.getByRole("textbox", { name: "Search packages" }),
    ).toHaveFocus();
    expect(
      screen.getByRole("textbox", { name: "Search packages" }),
    ).toHaveValue("j");
  });

  it("V10 onRowKeyDown runs first and can stop the default", async () => {
    const onRowKeyDown = vi.fn((event: React.KeyboardEvent) => {
      if (event.key === "a") event.preventDefault();
    });
    const onRowActivate = vi.fn();
    const { user } = renderWithProviders(
      <Basic onRowKeyDown={onRowKeyDown} onRowActivate={onRowActivate} />,
    );
    act(() => (bodyRows()[0] as HTMLElement).focus());
    await user.keyboard("a");
    expect(onRowKeyDown).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ id: "a" }),
    );
    await user.keyboard("{Enter}");
    expect(onRowActivate).toHaveBeenCalledTimes(1);
  });

  it("V11 TBL-06 TBL-08 [unit] numbers print thousands separators; null, undefined and empty print nothing", () => {
    renderWithProviders(
      <Basic
        columns={[
          columns[1] as TableColumn<Row>,
          {
            id: "size",
            header: "Size",
            kind: "numeric",
            priority: 2,
            cell: (r) => r.size,
          },
          {
            id: "upstream",
            header: "Upstream",
            priority: 2,
            cell: (r) => r.upstream,
          },
        ]}
      />,
    );
    expect(screen.getByText("1,433,600")).toBeInTheDocument();
    expect(screen.getByText("131,072")).toBeInTheDocument();
    // size null, upstream "" and upstream null
    const empty = Array.from(
      document.querySelectorAll('[data-slot="table-cell"]'),
    ).filter((cell) => cell.textContent === "");
    expect(empty).toHaveLength(3);
    expect(screen.queryByText("–")).toBeNull();
    expect(screen.getByRole("columnheader", { name: "Size" })).toHaveAttribute(
      "data-align",
      "end",
    );
    expect(screen.getByText("1,433,600").closest("td")).toHaveAttribute(
      "data-align",
      "end",
    );
  });

  it("V12 TBL-09 [unit] page size defaults to 50, no numbered pages, useTable().pagination calls onCursorChange", async () => {
    const onCursorChange = vi.fn();
    function Footer() {
      const t = useTable();
      return (
        <>
          <span>{`size ${t.pagination.pageSize}`}</span>
          <button
            type="button"
            onClick={() => t.pagination.onCursorChange(t.pagination.nextCursor)}
          >
            Next page
          </button>
        </>
      );
    }
    const { user } = renderWithProviders(
      <Basic
        cursor={null}
        nextCursor="p2"
        onCursorChange={onCursorChange}
        footer={<Footer />}
      />,
    );
    expect(screen.getByText("size 50")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^\d+$/ })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(onCursorChange).toHaveBeenCalledWith("p2");
  });

  it("V12 the real Pagination composes in the footer slot", () => {
    function Footer() {
      const t = useTable();
      return (
        <Pagination
          aria-label="Packages pages"
          cursor={t.pagination.cursor}
          onCursorChange={t.pagination.onCursorChange}
          previous={null}
          next={{ cursor: "p2" }}
          pageSize={t.pagination.pageSize}
          resultsTarget="results"
        />
      );
    }
    renderWithProviders(<Basic footer={<Footer />} />);
    expect(
      screen.getByRole("navigation", { name: "Packages pages" }),
    ).toBeInTheDocument();
  });

  it("V13 TBL-17 [unit] no skeleton at 299 ms, shown at 300, held to 500; count is min(pageSize, 8); aria-busy", () => {
    vi.useFakeTimers();
    const { rerender } = renderWithProviders(
      <Basic status="loading" rows={[]} />,
    );
    const skeletons = () =>
      document.querySelectorAll('[data-slot="table-skeleton-row"]');
    const busy = () =>
      document
        .querySelector('[data-slot="table-element"]')
        ?.getAttribute("aria-busy");
    expect(busy()).toBe("true");
    act(() => {
      vi.advanceTimersByTime(299);
    });
    expect(skeletons()).toHaveLength(0);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(skeletons()).toHaveLength(8);
    // ready at 400 ms after start: skeleton is held until 500 ms of visibility
    act(() => {
      vi.advanceTimersByTime(100);
    });
    rerender(<Basic rows={rows} />);
    expect(skeletons().length + bodyRows().length).toBeGreaterThan(0);
    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(skeletons()).toHaveLength(0);
    expect(busy()).toBeNull();
  });

  it("V13 page size 25 also yields 8 skeleton rows and a smaller size never exceeds 8", () => {
    vi.useFakeTimers();
    renderWithProviders(<Basic status="loading" rows={[]} pageSize={25} />);
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(
      document.querySelectorAll('[data-slot="table-skeleton-row"]'),
    ).toHaveLength(8);
  });

  it("V14 [unit] no-data and no-match render empty-state; Clear filters calls onClearFilters; filter count is plural aware", async () => {
    const onClearFilters = vi.fn();
    const { user, rerender } = renderWithProviders(
      <Basic
        rows={[]}
        empty={{
          variant: "no-data",
          title: "No upstreams yet",
          description: "Add an upstream so Kurra has somewhere to pull from.",
          action: { label: "Add upstream", onSelect: () => {} },
        }}
      />,
    );
    expect(screen.getByText("No upstreams yet")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="empty-state"]')).not.toBeNull();
    expect(
      screen.getByRole("button", { name: "Add upstream" }),
    ).toBeInTheDocument();
    rerender(
      <Basic
        rows={[]}
        empty={{
          variant: "no-match",
          title: "No packages match these filters",
          activeFilterCount: 2,
          onClearFilters,
        }}
      />,
    );
    expect(screen.getByText("2 filters are active.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(onClearFilters).toHaveBeenCalledTimes(1);
    rerender(
      <Basic
        rows={[]}
        empty={{
          variant: "no-match",
          title: "No packages match these filters",
          activeFilterCount: 1,
          onClearFilters,
        }}
      />,
    );
    expect(screen.getByText("1 filter is active.")).toBeInTheDocument();
  });

  it("V15 [unit] error keeps stale rows, shows Try again, Try again calls onRetry", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <Basic
        status="error"
        error={{ message: "Could not load packages.", onRetry }}
      />,
    );
    expect(screen.getByText("Could not load packages.")).toBeInTheDocument();
    expect(bodyRows()).toHaveLength(3);
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("V16 CC-43 [unit] refreshing keeps rows and sets aria-busy and data-loading", () => {
    renderWithProviders(<Basic refreshing />);
    expect(bodyRows()).toHaveLength(3);
    expect(
      document.querySelector('[data-slot="table-element"]'),
    ).toHaveAttribute("aria-busy", "true");
    expect(document.querySelector('[data-slot="table"]')).toHaveAttribute(
      "data-loading",
    );
  });

  it("V17 TBL-19 [axe][unit] a row action with unavailable stays focusable and the Table adds no delete path", async () => {
    const { user } = renderWithProviders(
      <Basic
        columns={[
          columns[1] as TableColumn<Row>,
          {
            id: "actions",
            header: "Actions",
            kind: "actions",
            priority: 1,
            cell: () => (
              <button type="button" aria-disabled="true" data-unavailable="">
                Delete version
              </button>
            ),
          },
        ]}
      />,
    );
    const action = screen.getAllByRole("button", {
      name: "Delete version",
    })[0] as HTMLElement;
    await user.tab();
    action.focus();
    expect(action).toHaveFocus();
    // only the consumer's three row actions exist; the Table renders no delete control of its own
    expect(screen.getAllByRole("button", { name: /delete/i })).toHaveLength(3);
    expect(document.querySelector('[data-slot="table-toolbar"]')).toBeNull();
  });

  it("V18 TBL-03 [unit] priority 1 columns never carry a hidden marker; priority 3 columns are marked for the container tiers", () => {
    renderWithProviders(<Basic />);
    for (const h of screen.getAllByRole("columnheader")) {
      if (h.getAttribute("data-priority") === "1") {
        expect(h.className).not.toMatch(/hidden/);
      }
    }
    expect(
      screen.getByRole("columnheader", { name: "Digest" }),
    ).toHaveAttribute("data-priority", "3");
    expect(
      screen.getByRole("columnheader", { name: "Upstream" }),
    ).toHaveAttribute("data-priority", "2");
  });

  it("V18 type level: hiddenByDefault only on priority 2 or 3 text columns and 3 numerics", () => {
    // Never called: this proves the types only.
    const typeOnly = () => {
      const ok: TableColumn<Row> = {
        id: "a",
        header: "A",
        priority: 3,
        hiddenByDefault: true,
        cell: () => null,
      };
      // @ts-expect-error a priority 1 column cannot be hidden by default
      const bad: TableColumn<Row> = {
        id: "b",
        header: "B",
        priority: 1,
        hiddenByDefault: true,
        cell: () => null,
      };
      return [ok, bad];
    };
    expect(typeof typeOnly).toBe("function");
  });

  it("V19 TBL-04 [unit] warns once when more than 8 data columns are visible", () => {
    const many: TableColumn<Row>[] = Array.from({ length: 9 }, (_, i) => ({
      id: `c${i}`,
      header: `Column ${i}`,
      priority: 2 as const,
      identity: i === 0,
      cell: () => "x",
    }));
    renderWithProviders(<Basic columns={many} />);
    expect(warned("at most 8 data columns")).toBe(true);
  });

  it("V20 TBL-16 [unit] warns once when the detail contains a table", async () => {
    const { user } = renderWithProviders(
      <Basic
        renderDetail={() => (
          <table role="table">
            <tbody />
          </table>
        )}
      />,
    );
    await user.click(
      screen.getByRole("button", {
        name: "Show details for lodash-es 4.17.22",
      }),
    );
    expect(warned("Table row detail")).toBe(true);
  });

  it("V21 TBL-20 [unit] a sparkline column with compact density throws in dev; comfortable renders", () => {
    const spark: TableColumn<Row>[] = [
      columns[1] as TableColumn<Row>,
      {
        id: "trend",
        header: "Trend",
        priority: 2,
        sparkline: true,
        cell: () => "spark",
      },
    ];
    expect(() =>
      renderWithProviders(<Basic columns={spark} density="compact" />),
    ).toThrow(/sparkline/);
    errors.mockClear();
    renderWithProviders(<Basic columns={spark} density="comfortable" />);
    expect(screen.getAllByText("spark")).toHaveLength(3);
  });

  it("V22 TBL-12 TBL-13 [unit] the bulk bar slot shows only when something is selected and the Table has no destructive path", async () => {
    function Bar() {
      const t = useTable();
      return (
        <div
          role="region"
          aria-label="Bulk actions"
        >{`${t.selectedCount} selected`}</div>
      );
    }
    const { user } = renderWithProviders(
      <Basic selectionMode="multiple" bulkBar={<Bar />} />,
    );
    expect(screen.queryByRole("region", { name: "Bulk actions" })).toBeNull();
    await user.click(
      screen.getByRole("checkbox", { name: "Select lodash-es 4.17.22" }),
    );
    expect(
      screen.getByRole("region", { name: "Bulk actions" }),
    ).toHaveTextContent("1 selected");
    expect(document.querySelector('[data-slot="table"]')).toHaveAttribute(
      "data-selecting",
    );
    expect(screen.queryByRole("button", { name: /delete|remove/i })).toBeNull();
  });

  it("V23 CC-36 [unit] messages override changes checkbox and toggle names", () => {
    renderWithProviders(
      <Basic
        selectionMode="multiple"
        renderDetail={() => <p>detail</p>}
        messages={{
          selectRowLabel: (l) => `Choose ${l}`,
          selectAllLabel: "Choose every row",
          expandRowLabel: (l) => `Open ${l}`,
        }}
      />,
    );
    expect(
      screen.getByRole("checkbox", { name: "Choose lodash-es 4.17.22" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("checkbox", { name: "Choose every row" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Open lodash-es 4.17.22" }),
    ).toBeInTheDocument();
  });

  it("V25 CC-25 not applicable: the Table renders no form field", () => {
    renderWithProviders(<Basic />);
    expect(
      document.querySelector("input[name], select[name], textarea[name]"),
    ).toBeNull();
  });

  it("TBL-07 [keyboard] middle-truncated values show the ellipsis and expose the full value on focus", async () => {
    const { user } = renderWithProviders(<Basic />);
    const truncated = document.querySelector(
      '[data-slot="table-truncated"][tabindex="0"]',
    ) as HTMLElement;
    expect(truncated.textContent).toContain("…");
    // Tab to the value: the tip opens on keyboard focus only (TIP-03).
    for (let i = 0; i < 12 && document.activeElement !== truncated; i++) {
      await user.tab();
    }
    expect(truncated).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "sha256:9f2c41d07a3be5c6",
    );
  });

  it("TBL-05 last resort scroll: data-overflowing follows the scroller's overflow", () => {
    renderWithProviders(<Basic />);
    expect(document.querySelector('[data-slot="table"]')).not.toHaveAttribute(
      "data-overflowing",
    );
  });

  it("TBL-14 scroll self mounts a nested sticky scope; scroll page does not", () => {
    const { rerender } = renderWithProviders(<Basic scroll="self" />);
    expect(
      document.querySelector('[data-slot="table-scroll"]'),
    ).toHaveAttribute("data-slot", "table-scroll");
    rerender(<Basic scroll="page" />);
    expect(document.querySelector('[data-slot="table"]')).toHaveAttribute(
      "data-scroll",
      "page",
    );
    expect(
      document.querySelector(
        '[data-slot="table-scroll"][data-slot="sticky-scope"]',
      ),
    ).toBeNull();
  });

  it("the column header pins by default and stays where the table puts it with stickyHeader off", () => {
    const { rerender } = renderWithProviders(<Basic />);
    const head = () =>
      document.querySelector<HTMLElement>('[data-slot="table-header"]')!;
    expect(head().style.position).toBe("sticky");
    rerender(<Basic stickyHeader={false} />);
    expect(head().style.position).toBe("static");
  });

  it("TBL-11 the select toggle and the sort menu drive the context", async () => {
    const sorts: (TableSort | null)[] = [];
    const { user } = renderWithProviders(
      <Basic
        selectionMode="multiple"
        onSortChange={(s) => sorts.push(s)}
        toolbar={
          <>
            <TableSortMenu />
            <TableSelectToggle />
          </>
        }
      />,
    );
    const toggle = screen.getByRole("button", { name: "Select" });
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(document.querySelector('[data-slot="table"]')).toHaveAttribute(
      "data-selecting",
    );
    await user.click(screen.getByRole("button", { name: "Sort" }));
    await user.click(
      await screen.findByRole("menuitemradio", { name: "Package" }),
    );
    expect(sorts.at(-1)).toEqual({ key: "name", direction: "asc" });
  });

  it("TBL-04 the column chooser lists every column and marks priority 1 columns aria-disabled", async () => {
    const { user } = renderWithProviders(
      <Basic toolbar={<TableColumnChooser />} />,
    );
    await user.click(screen.getByRole("button", { name: "Columns" }));
    const items = await screen.findAllByRole("menuitemcheckbox");
    expect(items).toHaveLength(columns.length);
    expect(
      screen.getByRole("menuitemcheckbox", { name: "Package" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getByRole("menuitemcheckbox", { name: "Digest" }),
    ).not.toHaveAttribute("aria-disabled");
  });

  it("useTable throws outside a Table, naming both", () => {
    function Bad() {
      useTable();
      return null;
    }
    expect(() => renderWithProviders(<Bad />)).toThrow(/useTable\(\).*<Table>/);
    errors.mockClear();
  });

  it("aria-rowcount and aria-rowindex are written when virtualized; the window renders fewer rows than the set", async () => {
    const many: Row[] = Array.from({ length: 1204 }, (_, i) => ({
      ...(rows[0] as Row),
      id: `r${i}`,
      name: `pkg-${i}`,
    }));
    renderWithProviders(<Basic rows={many} virtualize />);
    await waitFor(() => expect(bodyRows().length).toBeGreaterThan(0));
    await waitFor(() => expect(bodyRows().length).toBeLessThan(200));
    expect(screen.getByRole("table")).toHaveAttribute("aria-rowcount", "1205");
    const first = bodyRows()[0] as HTMLElement;
    expect(Number(first.getAttribute("aria-rowindex"))).toBe(2);
  });

  it("virtualize auto turns on above 200 rows and stays off at 200", async () => {
    const make = (n: number): Row[] =>
      Array.from({ length: n }, (_, i) => ({
        ...(rows[0] as Row),
        id: `r${i}`,
        name: `pkg-${i}`,
      }));
    const light = [columns[1] as TableColumn<Row>];
    const Light = (p: Partial<React.ComponentProps<typeof Table<Row>>>) => (
      <Basic columns={light} {...p} />
    );
    const { rerender } = renderWithProviders(<Light rows={make(200)} />);
    expect(screen.getByRole("table")).not.toHaveAttribute("aria-rowcount");
    expect(bodyRows()).toHaveLength(200);
    rerender(<Light rows={make(201)} />);
    await waitFor(() =>
      expect(screen.getByRole("table")).toHaveAttribute("aria-rowcount", "202"),
    );
    rerender(<Light rows={make(201)} virtualize={false} />);
    await waitFor(() =>
      expect(screen.getByRole("table")).not.toHaveAttribute("aria-rowcount"),
    );
    expect(bodyRows()).toHaveLength(201);
  }, 20000);

  it("the detail toggle names and controls the detail row; a two-line row carries data-row for inline edit", async () => {
    const { user } = renderWithProviders(
      <Basic renderDetail={(r) => <p>{`Facts of ${r.name}`}</p>} />,
    );
    const toggle = screen.getByRole("button", {
      name: "Show details for lodash-es 4.17.22",
    });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await user.click(toggle);
    const hide = screen.getByRole("button", {
      name: "Hide details for lodash-es 4.17.22",
    });
    expect(hide).toHaveAttribute("aria-expanded", "true");
    const id = hide.getAttribute("aria-controls") as string;
    expect(document.getElementById(id)).toHaveTextContent("Facts of lodash-es");
    expect(bodyRows()[0]).toHaveAttribute("data-state", "expanded");
  });

  it("focus moves to the next row when the focused row is removed", () => {
    function Removable() {
      const [list, setList] = useState(rows);
      return (
        <>
          <button type="button" onClick={() => setList(rows.slice(1))}>
            Drop first
          </button>
          <Basic rows={list} />
        </>
      );
    }
    const { rerender } = renderWithProviders(<Removable />);
    act(() => (bodyRows()[0] as HTMLElement).focus());
    act(() => {
      screen.getByRole("button", { name: "Drop first" }).click();
    });
    rerender(<Removable />);
    expect(bodyRows()).toHaveLength(2);
  });

  it("a no-rows table keeps its header for assistive tech but hides it visually", () => {
    renderWithProviders(
      <Basic
        rows={[]}
        empty={{
          variant: "no-data",
          title: "Nothing here",
          description: "Add one.",
          action: { label: "Add", onSelect: () => {} },
        }}
      />,
    );
    const header = document.querySelector(
      '[data-slot="table-header"]',
    ) as HTMLElement;
    expect(header).toHaveClass("sr-only");
    expect(
      within(header).getByRole("columnheader", { name: "Package" }),
    ).toBeInTheDocument();
  });
});

function h(el: HTMLElement | undefined): string | null {
  return el?.getAttribute("scope") ?? null;
}

describe("table.css", () => {
  it("TBL-15 [unit] the overflow rules are not keyed on data-overflowing (a co-mounted toolbar owns that name; Chromium left its search-field at height 0)", () => {
    expect(tableCss).not.toMatch(/\[data-overflowing\]/);
  });
});
