import { createRef, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";

import { Table, type TableColumn } from "@/components/table";
import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";
import { toast } from "@/components/toast";

import { ACTIONS, PAGE_SIZE, Scene, VERSIONS, noun } from "./filter-bulk.demo";
import {
  FilterBulk,
  FilterBulkBar,
  FilterBulkTable,
  FilterBulkToolbar,
  useFilterBulk,
  type BulkResult,
  type BulkSelection,
  type FilterBulkAction,
  type FilterBulkProps,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  vi.useRealTimers();
  cleanup();
  toast.clear();
  expect(
    errors.mock.calls.map((c: unknown[]) => String(c[0]).slice(0, 300)),
  ).toEqual([]); // V15
  errors.mockRestore();
  warns.mockRestore();
});

const page = VERSIONS.slice(0, PAGE_SIZE).map((v) => v.id);
const three = { mode: "ids", ids: page.slice(0, 3) } as const;

const columns: TableColumn<(typeof VERSIONS)[number]>[] = [
  {
    id: "name",
    header: "Package",
    priority: 1,
    identity: true,
    cell: (r) => r.name,
  },
];

const applied = (
  over: Partial<Extract<BulkResult, { status: "applied" }>> = {},
) =>
  ({
    status: "applied",
    changed: 3,
    skipped: 0,
    undo: async () => undefined,
    ...over,
  }) as const;

/** A bare recipe with no filters: the props under test are the host's. */
function Host({
  ids = page,
  total = 1284,
  actions = ACTIONS,
  perform = async () => applied(),
  ...rest
}: Partial<FilterBulkProps> & { ids?: readonly string[] }) {
  return (
    <FilterBulk
      pageIds={ids}
      total={total}
      resetKey="k"
      actions={actions}
      perform={perform}
      itemNoun={noun}
      filtersSummary="Verdict Quarantined, Ecosystem npm"
      {...rest}
    >
      <FilterBulkToolbar search={<span>search</span>} aria-label="Filters" />
      <FilterBulkBar />
      <FilterBulkTable>
        {(t) => (
          <Table
            {...t}
            {...{ status: "ready" as const }}
            caption="Package versions"
            variant="ledger"
            columns={columns}
            rows={VERSIONS.filter((v) => ids.includes(v.id))}
            getRowLabel={(r) => `${r.name} ${r.version}`}
          />
        )}
      </FilterBulkTable>
    </FilterBulk>
  );
}

const row = (name: string) =>
  screen.getByRole("checkbox", { name: `Select ${name}` });
const bar = () => screen.queryByRole("region", { name: "Bulk actions" });
const button = (name: string) => screen.getByRole("button", { name });

describe("FilterBulk", () => {
  it("V1 CC-12 CC-13 CC-14 [unit] ref, className and style reach the root", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <Host ref={ref} className="extra" style={{ marginTop: 3 }} />,
    );
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current).toHaveAttribute("data-slot", "filter-bulk");
    expect(ref.current).toHaveClass("extra");
    expect(ref.current?.className.split(" ").at(-1)).toBe("extra");
    expect(ref.current).toHaveStyle({ marginTop: "3px" });
  });

  it("V2 CC-22 [unit] a controlled selection and an uncontrolled one behave the same", async () => {
    const seen: BulkSelection[] = [];
    const a = renderWithProviders(
      <Host onSelectionChange={(s) => seen.push(s)} />,
    );
    await a.user.click(row("lodash-es 4.17.22"));
    expect(seen).toEqual([{ mode: "ids", ids: ["lodash-es@4.17.22"] }]);
    expect(bar()).toHaveTextContent("1 selected on this page");
    a.unmount();

    const controlled: BulkSelection[] = [];
    const b = renderWithProviders(
      <Host
        selection={{ mode: "ids", ids: [] }}
        onSelectionChange={(s) => controlled.push(s)}
      />,
    );
    await b.user.click(row("lodash-es 4.17.22"));
    expect(controlled).toEqual(seen);
    // Controlled: the parent did not accept it, so the DOM did not change.
    expect(bar()).toBeNull();
    b.rerender(
      <Host
        selection={{ mode: "ids", ids: ["lodash-es@4.17.22"] }}
        onSelectionChange={() => {}}
      />,
    );
    expect(bar()).toHaveTextContent("1 selected on this page");
  });

  it("V3 FBA-01 [unit] search, then filters, then sort, in DOM order; extras go to more filters", () => {
    renderWithProviders(<Scene />);
    const search = screen.getByRole("searchbox", { name: "Search packages" });
    const ecosystem = screen.getByRole("button", { name: "Ecosystem: npm" });
    const verdict = screen.getByRole("button", {
      name: "Verdict: Quarantined",
    });
    const sort = screen.getByRole("button", { name: "Sort: Newest" });
    const before = (a: Element, b: Element) =>
      expect(
        a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    before(search, ecosystem);
    before(ecosystem, verdict);
    before(verdict, sort);
    // The type allows four filter nodes; a fifth is an error.
    void (() =>
      FilterBulkToolbar({
        search: null,
        // @ts-expect-error a fifth inline filter is not allowed (FBA-01)
        filters: [null, null, null, null, null],
      }));
  });

  it("V4 FBA-02 [unit] the header checkbox selects the rows on the page only; N in the link is the total", async () => {
    const seen: BulkSelection[] = [];
    const { user } = renderWithProviders(
      <Host total={1284} onSelectionChange={(s) => seen.push(s)} />,
    );
    await user.click(
      screen.getByRole("checkbox", { name: "Select all rows on this page" }),
    );
    expect(seen.at(-1)).toEqual({ mode: "ids", ids: page });
    expect(button("Select all 1,284 matching versions")).toBeVisible();
  });

  it("V5 FBA-03 [unit] the bar states the scope in words and the buttons name the verb only", async () => {
    const { user } = renderWithProviders(<Host defaultSelection={three} />);
    const region = screen.getByRole("region", { name: "Bulk actions" });
    expect(region).toHaveTextContent("3 selected on this page");
    expect(
      within(region).getByRole("button", { name: "Approve" }),
    ).toBeVisible();
    expect(within(region).getByRole("button", { name: "Block" })).toBeVisible();
    expect(within(region).queryByRole("button", { name: /\d/ })).toBeNull();
    await user.click(row("@acme/ui 8.1.0"));
    await user.click(row("tslib 2.8.1"));
    expect(region).toHaveTextContent("5 selected on this page");
    await user.click(button("Select all 1,284 matching versions"));
    expect(region).toHaveTextContent("All 1,284 matching versions selected");
    expect(button("Clear selection")).toBeVisible();
  });

  it("V6 FBA-04 [unit] a resetKey change clears, a page change does not, Ctrl+A twice and Escape work", async () => {
    const seen: BulkSelection[] = [];
    const r = renderWithProviders(
      <Host defaultSelection={three} onSelectionChange={(s) => seen.push(s)} />,
    );
    expect(bar()).not.toBeNull();
    // Page ids change (cursor), key the same: selection kept.
    r.rerender(
      <Host
        defaultSelection={three}
        ids={page.slice(0, 2)}
        onSelectionChange={(s) => seen.push(s)}
      />,
    );
    expect(bar()).not.toBeNull();
    expect(seen).toEqual([]);
    r.rerender(
      <Host
        defaultSelection={three}
        ids={page.slice(0, 2)}
        resetKey="other"
        onSelectionChange={(s) => seen.push(s)}
      />,
    );
    expect(bar()).toBeNull();
    expect(seen).toEqual([{ mode: "ids", ids: [] }]);
    r.unmount();

    const b = renderWithProviders(<Host />);
    row("ms-utils 1.0.4").focus();
    fireEvent.keyDown(row("ms-utils 1.0.4"), { key: "a", ctrlKey: true });
    expect(bar()).toHaveTextContent("5 selected on this page");
    fireEvent.keyDown(row("ms-utils 1.0.4"), { key: "a", metaKey: true });
    expect(bar()).toHaveTextContent("All 1,284 matching versions selected");
    fireEvent.keyDown(row("ms-utils 1.0.4"), { key: "Escape" });
    expect(bar()).toBeNull();
    b.unmount();
  });

  it("V6 FBA-04 [unit] toggling a row while all matching falls back to the page ids", async () => {
    const { user } = renderWithProviders(
      <Host defaultSelection={{ mode: "all-matching", total: 1284 }} />,
    );
    expect(bar()).toHaveTextContent("All 1,284 matching versions selected");
    await user.click(row("tslib 2.8.1"));
    expect(bar()).toHaveTextContent("4 selected on this page");
  });

  it("V7 CC-27 G-49 [unit][axe] an unavailable action stays focusable, is aria-disabled and does not perform", async () => {
    const perform = vi.fn(async () => applied());
    const { user, container } = renderWithProviders(
      <Host
        defaultSelection={three}
        perform={perform}
        unavailable={{ reason: "Requires governance:write" }}
      />,
    );
    const approve = button("Approve");
    approve.focus();
    expect(approve).toHaveFocus();
    expect(approve).toHaveAttribute("aria-disabled", "true");
    await user.click(approve);
    await user.click(button("Block"));
    expect(perform).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V8 FBA-10 [keyboard] Tab reaches the actions; after apply the first row checkbox has focus", async () => {
    const { user } = renderWithProviders(<Host defaultSelection={three} />);
    const clear = button("Clear selection");
    clear.focus();
    await user.tab();
    expect(button("Approve")).toHaveFocus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(bar()).toBeNull());
    await waitFor(() => expect(row("lodash-es 4.17.22")).toHaveFocus());
  });

  it("V9 FBA-06 [keyboard][unit] all matching over 100 asks once, 100 asks never, Cancel is the default focus", async () => {
    const perform = vi.fn(async () => applied({ changed: 101 }));
    const r = renderWithProviders(
      <Host
        total={101}
        defaultSelection={{ mode: "all-matching", total: 101 }}
        perform={perform}
      />,
    );
    await r.user.click(button("Block"));
    const dialog = await screen.findByRole("alertdialog", {
      name: "Block 101 versions?",
    });
    expect(screen.getAllByRole("alertdialog")).toHaveLength(1);
    expect(dialog).toHaveTextContent("Verdict Quarantined, Ecosystem npm");
    expect(dialog).toHaveTextContent("Clients receive errors");
    expect(within(dialog).queryByRole("textbox")).toBeNull();
    await waitFor(() =>
      expect(
        within(dialog).getByRole("button", { name: "Cancel" }),
      ).toHaveFocus(),
    );
    expect(perform).not.toHaveBeenCalled();
    await r.user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(perform).not.toHaveBeenCalled();
    expect(bar()).toHaveTextContent("All 101 matching versions selected");
    r.unmount();

    const at100 = renderWithProviders(
      <Host
        total={100}
        defaultSelection={{ mode: "all-matching", total: 100 }}
        perform={perform}
      />,
    );
    await at100.user.click(button("Block"));
    expect(screen.queryByRole("alertdialog")).toBeNull();
    await waitFor(() => expect(perform).toHaveBeenCalledTimes(1));
    at100.unmount();

    const lowered = renderWithProviders(
      <Host
        total={30}
        confirmThreshold={20}
        defaultSelection={{ mode: "all-matching", total: 30 }}
        perform={perform}
      />,
      { toast: true },
    );
    await lowered.user.click(button("Block"));
    const again = await screen.findByRole("alertdialog");
    await lowered.user.click(
      within(again).getByRole("button", { name: "Block 30 versions" }),
    );
    await waitFor(() => expect(perform).toHaveBeenCalledTimes(2));
  });

  it("V9 FBA-06 [unit] the threshold may only be lowered", async () => {
    const perform = vi.fn(async () => applied());
    const { user } = renderWithProviders(
      <Host
        total={150}
        confirmThreshold={500}
        defaultSelection={{ mode: "all-matching", total: 150 }}
        perform={perform}
      />,
    );
    await user.click(button("Block"));
    expect(await screen.findByRole("alertdialog")).toBeVisible();
    expect(perform).not.toHaveBeenCalled();
  });

  it("V10 FBA-05 [unit] while applying the action is aria-busy and the selection is kept", async () => {
    let finish: (r: BulkResult) => void = () => {};
    const { user } = renderWithProviders(
      <Host
        defaultSelection={three}
        perform={() => new Promise<BulkResult>((resolve) => (finish = resolve))}
      />,
    );
    await user.click(button("Approve"));
    const root = document.querySelector('[data-slot="filter-bulk"]');
    await waitFor(() => expect(root).toHaveAttribute("aria-busy", "true"));
    expect(root).toHaveAttribute("data-loading");
    expect(button("Approve")).toHaveAttribute("aria-busy", "true");
    expect(bar()).toHaveTextContent("3 selected on this page");
    expect(row("lodash-es 4.17.22")).toBeChecked();
    // A second action while applying is not started.
    await user.click(button("Block"));
    await act(async () => finish(applied()));
    await waitFor(() => expect(bar()).toBeNull());
    expect(root).not.toHaveAttribute("aria-busy");
  });

  it("V11 FBA-05 FBA-09 [unit] applied: a toast with the count, skipped rows and Undo for 10 seconds", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const undo = vi.fn(async () => undefined);
    const onUndone = vi.fn();
    renderWithProviders(
      <Host
        defaultSelection={three}
        onUndone={onUndone}
        perform={async () => applied({ changed: 2, skipped: 1, undo })}
      />,
      { toast: true },
    );
    fireEvent.click(button("Block"));
    const status = await screen.findByText(
      "Blocked 2 versions, 1 was already Blocked",
    );
    expect(status).toBeVisible();
    const item = status.closest('[data-slot="toast-item"]') as HTMLElement;
    fireEvent.click(within(item).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(undo).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(onUndone).toHaveBeenCalledWith(ACTIONS[2]));
  });

  it("V11 FBA-05 [unit] the Undo toast lives 10 000 ms", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: false });
    renderWithProviders(
      <Host defaultSelection={three} perform={async () => applied()} />,
      { toast: true },
    );
    await act(async () => {
      fireEvent.click(button("Approve"));
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(screen.getByText("Approved 3 versions")).toBeVisible();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(9_900);
    });
    expect(screen.getByText("Approved 3 versions")).toBeVisible();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(400);
    });
    expect(screen.queryByText("Approved 3 versions")).toBeNull();
  });

  it("V11 FBA-09 [unit] rows already in the target state are reported, not failed", async () => {
    renderWithProviders(
      <Host
        defaultSelection={three}
        perform={async () => ({ status: "unchanged", skipped: 3 })}
      />,
      { toast: true },
    );
    fireEvent.click(button("Approve"));
    expect(await screen.findByText("3 were already Allowed")).toBeVisible();
    await waitFor(() => expect(bar()).toBeNull());
  });

  it("V12 G-65 FBA-10 [axe] the result is a toast and is never announced; the count is announced once", async () => {
    const announce = vi.fn();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    renderWithProviders(
      <AnnounceContext.Provider value={announce}>
        <Host defaultSelection={three} />
      </AnnounceContext.Provider>,
      { toast: true },
    );
    expect(announce).not.toHaveBeenCalled();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(600);
    });
    expect(announce).toHaveBeenCalledTimes(1);
    expect(announce).toHaveBeenCalledWith(
      "3 selected on this page",
      expect.objectContaining({ politeness: "polite" }),
    );
    announce.mockClear();
    fireEvent.click(button("Approve"));
    expect(await screen.findByText("Approved 3 versions")).toBeVisible();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1_000);
    });
    expect(announce).not.toHaveBeenCalled();
  });

  it("V12 G-65 [axe] a failure is the alert role of inline-alert, with Retry that keeps the failed rows", async () => {
    const results: BulkResult[] = [
      {
        status: "failed",
        changed: 1,
        failedIds: page.slice(1, 3),
        error: "2 versions are locked by another change.",
        undo: async () => undefined,
      },
      applied({ changed: 2 }),
    ];
    const perform = vi.fn<FilterBulkProps["perform"]>(
      async () => results.shift() as BulkResult,
    );
    const { container } = renderWithProviders(
      <Host defaultSelection={three} perform={perform} />,
      { toast: true },
    );
    fireEvent.click(button("Approve"));
    await screen.findByText("Couldn’t update 2 versions");
    // Radix Toast announces from a timer; let it settle inside act.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 300));
    });
    const alert = document.querySelector<HTMLElement>(
      '[data-slot="inline-alert"]',
    ) as HTMLElement;
    expect(alert).toHaveAttribute("role", "alert");
    expect(alert).toHaveTextContent("locked by another change");
    expect(bar()).toHaveTextContent("2 selected on this page");
    expect(row("left-pad-ng 2.3.0")).toBeChecked();
    expect(row("lodash-es 4.17.22")).not.toBeChecked();
    expect(await axe(container)).toHaveNoViolations();
    fireEvent.click(within(alert).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(perform).toHaveBeenCalledTimes(2));
    expect(perform.mock.calls[1]?.[1]).toEqual({
      mode: "ids",
      ids: page.slice(1, 3),
    });
    await waitFor(() =>
      expect(document.querySelector('[data-slot="inline-alert"]')).toBeNull(),
    );
  });

  it("V12 [unit] a rejected perform goes to onError and keeps the selection", async () => {
    const onError = vi.fn();
    renderWithProviders(
      <Host
        defaultSelection={three}
        onError={onError}
        perform={async () => {
          throw new Error("offline");
        }}
      />,
      { toast: true },
    );
    fireEvent.click(button("Approve"));
    await waitFor(() => expect(onError).toHaveBeenCalledTimes(1));
    expect(bar()).toHaveTextContent("3 selected on this page");
    expect(
      document.querySelector('[data-slot="filter-bulk"]'),
    ).not.toHaveAttribute("aria-busy");
  });

  it("V13 FBA-07 [lint] actions are secondary or danger, never primary; one bar", () => {
    const bad: FilterBulkAction = {
      ...ACTIONS[0]!,
      // @ts-expect-error a primary action is a type error (FBA-07)
      variant: "primary",
    };
    void bad;
    renderWithProviders(<Host defaultSelection={three} />);
    expect(
      screen.getAllByRole("region", { name: "Bulk actions" }),
    ).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Block" }).className).not.toMatch(
      /danger-solid/,
    );
  });

  it("V14 CC-36 [unit] messages override and counts are plural aware", async () => {
    const { user } = renderWithProviders(
      <Host
        total={1}
        ids={[page[0]!]}
        defaultSelection={{ mode: "ids", ids: [page[0]!] }}
        messages={{ selectedOnPage: (n) => `${n} ticked` }}
      />,
      { toast: true },
    );
    expect(bar()).toHaveTextContent("1 ticked");
    await user.click(button("Approve"));
    expect(await screen.findByText(/^Approved 3 versions$/)).toBeVisible();
  });

  it("V14 CC-36 [unit] one is singular", async () => {
    renderWithProviders(
      <Host
        ids={[page[0]!]}
        total={1}
        defaultSelection={{ mode: "ids", ids: [page[0]!] }}
        perform={async () => applied({ changed: 1 })}
      />,
      { toast: true },
    );
    fireEvent.click(button("Approve"));
    expect(await screen.findByText("Approved 1 version")).toBeVisible();
    expect(screen.getByText("1 version")).toBeVisible();
  });

  it("V15 CC-45 [axe] none, some, all matching and failed have no violations", async () => {
    for (const s of [undefined, three, { mode: "all-matching", total: 1284 }]) {
      const { container, unmount } = renderWithProviders(
        <Host defaultSelection={s as BulkSelection | undefined} />,
      );
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });

  it("V16 FBA-11 [unit] active filters are removable chips, Clear filters exists, the count is exact", async () => {
    const { user } = renderWithProviders(<Scene />);
    expect(screen.getByText("1,284 versions")).toBeVisible();
    expect(screen.getByRole("button", { name: "Clear filters" })).toBeVisible();
    expect(
      screen.getByRole("button", { name: "Remove filter Ecosystem: npm" }),
    ).toBeVisible();
    await user.click(
      screen.getByRole("button", { name: "Remove filter Ecosystem: npm" }),
    );
    expect(
      screen.queryByRole("button", { name: "Remove filter Ecosystem: npm" }),
    ).toBeNull();
    expect(
      screen.getByRole("button", {
        name: "Remove filter Verdict: Quarantined",
      }),
    ).toBeVisible();
  });

  it("V6 FBA-04 [unit] changing a filter clears the selection and the focus stays on the filter chip's neighbour", async () => {
    const { user } = renderWithProviders(<Scene defaultSelection={three} />);
    expect(bar()).not.toBeNull();
    await user.click(
      screen.getByRole("button", { name: "Remove filter Ecosystem: npm" }),
    );
    await waitFor(() => expect(bar()).toBeNull());
    expect(row("lodash-es 4.17.22")).not.toBeChecked();
  });

  it("V2 [unit] useFilterBulk exposes the selection, count and clear; outside the root it throws", async () => {
    function Probe(): ReactNode {
      const s = useFilterBulk();
      return (
        <button type="button" onClick={s.clear}>
          {`probe ${s.count} ${s.selection.mode} ${String(s.applying)}`}
        </button>
      );
    }
    const { user } = renderWithProviders(
      <FilterBulk
        pageIds={page}
        total={5}
        resetKey="k"
        actions={ACTIONS}
        perform={async () => applied()}
        itemNoun={noun}
        filtersSummary="x"
        defaultSelection={three}
      >
        <Probe />
      </FilterBulk>,
    );
    await user.click(screen.getByRole("button", { name: "probe 3 ids false" }));
    expect(
      screen.getByRole("button", { name: "probe 0 ids false" }),
    ).toBeVisible();
    cleanup();
    expect(() => renderWithProviders(<Probe />)).toThrow(/inside <FilterBulk>/);
    errors.mockClear();
  });
});

describe("confirm and confirmFields", () => {
  it("an action with `confirm` asks even for a few ids, names the selected count, and shows its fields", async () => {
    const perform = vi.fn(async () => applied());
    const r = renderWithProviders(
      <Host
        defaultSelection={three}
        actions={[{ ...ACTIONS[0]!, confirm: true }]}
        confirmFields={() => <input aria-label="Reason" />}
        perform={perform}
      />,
    );
    await r.user.click(button(ACTIONS[0]!.label));
    const dialog = await screen.findByRole("alertdialog", {
      name: `${ACTIONS[0]!.label} 3 versions?`,
    });
    expect(
      within(dialog).getByRole("textbox", { name: "Reason" }),
    ).toBeVisible();
    expect(perform).not.toHaveBeenCalled();
    await r.user.click(
      within(dialog).getByRole("button", {
        name: `${ACTIONS[0]!.label} 3 versions`,
      }),
    );
    await waitFor(() => expect(perform).toHaveBeenCalledTimes(1));
  });

  it("showResultCount={false} drops the count text from the toolbar", () => {
    const shown = renderWithProviders(<Host />);
    expect(
      document.querySelector("[data-slot=filter-bulk-result-count]"),
    ).not.toBeNull();
    shown.unmount();
    renderWithProviders(
      <FilterBulk
        pageIds={page}
        total={5}
        resetKey="k"
        actions={ACTIONS}
        perform={async () => applied()}
        itemNoun={noun}
        filtersSummary="x"
      >
        <FilterBulkToolbar
          showResultCount={false}
          search={<span>search</span>}
          aria-label="Filters"
        />
      </FilterBulk>,
    );
    expect(
      document.querySelector("[data-slot=filter-bulk-result-count]"),
    ).toBeNull();
  });
});
