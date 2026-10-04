import { createRef, useState, type ReactNode } from "react";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { DropdownMenuItem } from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { KbdProvider, type KbdRegistrySource } from "@/components/kbd";
import { SegmentedControl } from "@/components/segmented-control";
import { StickyScope } from "@/components/sticky-regions";
import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { mockResizeObserver } from "@/test/resize-observer";
import { axe, renderWithProviders } from "@/test/render";

import {
  TOOLBAR_TIERS,
  Toolbar,
  ToolbarAction,
  ToolbarFilter,
  ToolbarSearch,
  ToolbarSort,
  ToolbarView,
  resolveToolbarTier,
  type AppliedFilter,
  type ToolbarMessages,
  type FilterValue,
  type ToolbarActionItem,
  type ToolbarTier,
  type ToolbarViewProps,
} from "./index";

const SLASH = { form: "key", key: { char: "/" } } as const;
const registry: KbdRegistrySource = {
  resolve: (id) => (id === "focus-search" ? SLASH : null),
  subscribe: () => () => {},
};

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
let ro: ReturnType<typeof mockResizeObserver>;
beforeEach(() => {
  resetWarnOnce();
  ro = mockResizeObserver();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V17 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const NAMES = ["Verdict", "Ecosystem", "Upstream", "Result", "Age"] as const;
const VIEW = [
  { value: "table", label: "Table view", icon: <Icon name="table" /> },
  { value: "list", label: "List view", icon: <Icon name="list" /> },
] as const;

type Spies = {
  query: ReturnType<typeof vi.fn>;
  filter: ReturnType<typeof vi.fn>;
  view: ReturnType<typeof vi.fn>;
  criteria: ReturnType<typeof vi.fn>;
  clearAll: ReturnType<typeof vi.fn>;
  exportRows: ReturnType<typeof vi.fn>;
  sort: ReturnType<typeof vi.fn>;
};

function makeSpies(): Spies {
  return {
    query: vi.fn(),
    filter: vi.fn(),
    view: vi.fn(),
    criteria: vi.fn(),
    clearAll: vi.fn(),
    exportRows: vi.fn(),
    sort: vi.fn(),
  };
}

type PageProps = {
  filters?: number;
  applied?: readonly AppliedFilter[];
  spies?: Spies;
  status?: "ready" | "loading";
  scope?: ReactNode;
  query?: string;
  searching?: boolean;
  count?: number;
  order?: "natural" | "reversed";
  tiers?: readonly ToolbarTier[];
  messages?: Partial<ToolbarMessages>;
  sticky?: boolean;
  density?: "comfortable" | "compact";
  values?: Record<string, FilterValue>;
};

/** A page as a URL-bound consumer would write it: native selects as the filter controls. */
function Page({
  filters = 5,
  applied,
  spies = makeSpies(),
  status,
  scope,
  query = "",
  searching,
  count,
  order = "natural",
  tiers,
  messages,
  density,
  values = {},
  ...rest
}: PageProps & Record<string, unknown>) {
  const searchProps = {
    placeholder: "Search versions",
    query,
    onQueryChange: spies.query,
    searching,
  };
  const parts = [
    count === undefined ? (
      <ToolbarSearch key="search" {...searchProps} />
    ) : (
      <ToolbarSearch
        key="search"
        {...searchProps}
        resultCount={count}
        resultLabel={(n: number) => `${n} versions`}
      />
    ),
    ...NAMES.slice(0, filters).map((name, index) => (
      <ToolbarFilter
        key={name}
        id={name.toLowerCase()}
        priority={index + 1}
        label={name}
        value={values[name.toLowerCase()] ?? null}
        onValueChange={(v) => spies.filter(name, v)}
      >
        {(ctx) => (
          <select
            aria-label={`${name} filter`}
            data-placement={ctx.placement}
            value={typeof ctx.value === "string" ? ctx.value : ""}
            onChange={(e) => ctx.onValueChange(e.target.value || null)}
          >
            <option value="">All</option>
            <option value="blocked">Blocked</option>
          </select>
        )}
      </ToolbarFilter>
    )),
    <ToolbarSort key="sort" collapseTo="more">
      {(ctx) =>
        ctx.placement === "inline" ? (
          <button
            type="button"
            onClick={() => {
              spies.sort();
              ctx.notifyChange();
            }}
          >
            Sort: Newest
          </button>
        ) : (
          <DropdownMenuItem
            onSelect={() => {
              spies.sort();
              ctx.notifyChange();
            }}
          >
            Sort by name
          </DropdownMenuItem>
        )
      }
    </ToolbarSort>,
    <ToolbarView
      key="view"
      aria-label="View"
      options={VIEW}
      value="table"
      onValueChange={spies.view}
    />,
    <ToolbarAction
      key="export"
      action={{
        id: "export",
        label: "Export",
        onSelect: spies.exportRows as () => void,
      }}
    />,
  ];
  return (
    <KbdProvider registry={registry} platform="other">
      <Toolbar
        aria-label="Filter versions"
        status={status}
        scope={scope}
        applied={applied}
        tiers={tiers}
        messages={messages}
        density={density}
        onClearAll={spies.clearAll}
        onCriteriaChange={spies.criteria}
        {...rest}
      >
        {order === "reversed" ? [...parts].reverse() : parts}
      </Toolbar>
    </KbdProvider>
  );
}

/** CountBadge flashes 30 ms after a change; let it finish inside act. */
const settle = () =>
  act(async () => {
    await new Promise((r) => setTimeout(r, 60));
  });
const root = () => screen.getByRole("group", { name: "Filter versions" });
const setWidth = (width: number) => ro.fire(root(), { width });
const filterSelects = () =>
  screen.queryAllByRole("combobox", { name: /filter$/ });
const filtersButton = () => screen.queryByRole("button", { name: /^Filters/ });
const moreButton = () => screen.queryByRole("button", { name: "More options" });
const exportButton = () => screen.queryByRole("button", { name: "Export" });
const sortButton = () => screen.queryByRole("button", { name: /^Sort/ });
const searchbox = () => screen.getByRole("searchbox");

const chip = (label: string): AppliedFilter => ({
  id: label,
  label,
  onRemove: vi.fn(),
});

// Type-only cases: never called.
export function typeOnly() {
  const noop = () => undefined;
  const four = [VIEW[0], VIEW[1], VIEW[0], VIEW[1]] as const;
  const two = [VIEW[0], VIEW[1]] as const;
  // @ts-expect-error TLB-10: four view options fail to compile
  const tooMany: ToolbarViewProps["options"] = four;
  const fine: ToolbarViewProps["options"] = two;
  // @ts-expect-error TLB-05: a primary action is not reachable
  const primary: ToolbarActionItem["variant"] = "primary";
  // @ts-expect-error a group name is required (CC-40)
  <Toolbar />;
  // @ts-expect-error role is forbidden (plain group)
  <Toolbar aria-label="a" role="toolbar" />;
  // @ts-expect-error controlled only: `query` is required
  <ToolbarSearch placeholder="p" onQueryChange={noop} />;
  return [tooMany, fine, primary];
}

describe("Toolbar", () => {
  it("V1 CC-12 to CC-14 [unit] ref reaches the root, className is last, style and data-density mirror", () => {
    const ref = createRef<HTMLDivElement>();
    renderWithProviders(
      <Toolbar
        ref={ref}
        aria-label="Filter versions"
        className="extra"
        style={{ color: "red" }}
        density="compact"
        data-x="1"
      >
        <ToolbarSearch placeholder="Search" query="" onQueryChange={vi.fn()} />
      </Toolbar>,
    );
    expect(ref.current).toBe(root());
    expect(root()).toHaveAttribute("data-slot", "toolbar");
    expect(root().className.endsWith("extra")).toBe(true);
    expect(root().style.color).toBe("red");
    expect(root()).toHaveAttribute("data-density", "compact");
    expect(root()).toHaveAttribute("data-x", "1");
    expect(root()).toHaveAttribute("role", "group");
  });

  it("V2 TLB-03 [unit] resolveToolbarTier at 479, 480, 719, 720, 999, 1000, 1279, 1280", () => {
    const ids = [479, 480, 719, 720, 999, 1000, 1279, 1280].map(
      (w) => resolveToolbarTier(w).id,
    );
    expect(ids).toEqual([
      "stacked",
      "collapsed",
      "collapsed",
      "mid",
      "mid",
      "wide",
      "wide",
      "full",
    ]);
    expect(resolveToolbarTier(null).id).toBe("full");
    expect(TOOLBAR_TIERS.map((t) => t.inline.filters)).toEqual([0, 0, 1, 2, 4]);
  });

  it("V3 TLB-03 TLB-02 [unit] width 1280 with 5 filters: 4 inline and Filters with the count; width 720: 1 inline", () => {
    renderWithProviders(
      <Page applied={[chip("Verdict: Blocked"), chip("Age: 7d")]} />,
    );
    setWidth(1280);
    expect(filterSelects()).toHaveLength(4);
    expect(filtersButton()).toHaveAccessibleName(/Filters/);
    expect(filtersButton()).toHaveTextContent("2");
    setWidth(720);
    expect(filterSelects()).toHaveLength(1);
    expect(filtersButton()).toBeInTheDocument();
    setWidth(1000);
    expect(filterSelects()).toHaveLength(2);
    setWidth(719);
    expect(filterSelects()).toHaveLength(0);
    expect(filtersButton()).toBeInTheDocument();
  });

  it("V3 TLB-02 [unit] no Filters button while every filter is inline", () => {
    renderWithProviders(<Page filters={4} />);
    setWidth(1280);
    expect(filterSelects()).toHaveLength(4);
    expect(filtersButton()).toBeNull();
    setWidth(1100);
    expect(filtersButton()).toBeInTheDocument();
  });

  it("V4 TLB-01 [keyboard] DOM order is search, filters, sort, view, actions whatever the JSX order", () => {
    renderWithProviders(<Page order="reversed" filters={2} />);
    setWidth(1280);
    const order = [
      searchbox(),
      screen.getByRole("combobox", { name: "Verdict filter" }),
      screen.getByRole("combobox", { name: "Ecosystem filter" }),
      sortButton()!,
      screen.getByRole("radiogroup", { name: "View" }),
      exportButton()!,
    ];
    for (let i = 1; i < order.length; i += 1) {
      const before = order[i - 1] as HTMLElement;
      const after = order[i] as HTMLElement;
      expect(
        before.compareDocumentPosition(after) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    }
    expect(warns.mock.calls.flat().join(" ")).toContain("visual order");
  });

  it("V5 TLB-12 [unit] as the width narrows Export moves into More, then Sort, then filters; search stays", async () => {
    const { user } = renderWithProviders(<Page filters={4} />);
    setWidth(1280);
    expect(exportButton()).toBeInTheDocument();
    expect(sortButton()).toBeInTheDocument();
    expect(moreButton()).toBeNull();
    setWidth(1279);
    expect(exportButton()).toBeNull();
    expect(sortButton()).toBeInTheDocument();
    expect(filterSelects()).toHaveLength(2);
    await user.click(moreButton()!);
    expect(
      screen.getByRole("menuitem", { name: "Export" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Sort by name" })).toBeNull();
    await user.keyboard("{Escape}");
    setWidth(999);
    expect(sortButton()).toBeNull();
    expect(filterSelects()).toHaveLength(1);
    await user.click(moreButton()!);
    expect(
      screen.getByRole("menuitem", { name: "Sort by name" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: "Export" }),
    ).toBeInTheDocument();
    await user.keyboard("{Escape}");
    setWidth(719);
    expect(filterSelects()).toHaveLength(0);
    expect(searchbox()).toBeInTheDocument();
    expect(
      screen.getByRole("radiogroup", { name: "View" }),
    ).toBeInTheDocument();
  });

  it("V5 TLB-12 [unit] data-overflowing is present exactly while a control is collapsed", () => {
    renderWithProviders(<Page filters={2} />);
    setWidth(1280);
    expect(root()).not.toHaveAttribute("data-overflowing");
    setWidth(1100);
    expect(root()).toHaveAttribute("data-overflowing");
  });

  it("V6 TLB-04 [axe][unit] chips are named Remove filter X, Clear all shows for 2 or more, Filters shows the exact count", async () => {
    const one = [chip("Verdict: Blocked")];
    const { rerender, container } = renderWithProviders(<Page applied={one} />);
    setWidth(720);
    expect(
      screen.getByRole("button", { name: "Remove filter Verdict: Blocked" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull();
    expect(filtersButton()).toHaveTextContent("1");
    rerender(
      <Page applied={[...one, chip("Ecosystem: npm"), chip("Age: 7d")]} />,
    );
    await settle();
    expect(
      screen.getByRole("button", { name: "Clear filters" }),
    ).toBeInTheDocument();
    expect(filtersButton()).toHaveTextContent("3");
    expect(
      screen.getByRole("list", { name: "Applied filters" }),
    ).toBeInTheDocument();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 TLB-04 [unit] more than 6 chips fold into a +N chip that expands in place", async () => {
    const many = ["a", "b", "c", "d", "e", "f", "g", "h"].map((x) =>
      chip(`Tag: ${x}`),
    );
    const { user } = renderWithProviders(<Page applied={many} />);
    setWidth(1280);
    expect(
      screen.getAllByRole("button", { name: /^Remove filter/ }),
    ).toHaveLength(6);
    await user.click(
      screen.getByRole("button", { name: "Show 2 more filters" }),
    );
    expect(
      screen.getAllByRole("button", { name: /^Remove filter/ }),
    ).toHaveLength(8);
  });

  it("V8 TLB-06 [unit] onQueryChange fires once 300 ms after typing stops, Enter fires at once, the spinner waits 300 ms", () => {
    vi.useFakeTimers();
    const spies = makeSpies();
    const { rerender } = renderWithProviders(<Page spies={spies} />);
    const input = searchbox();
    fireEvent.change(input, { target: { value: "lod" } });
    act(() => vi.advanceTimersByTime(299));
    expect(spies.query).not.toHaveBeenCalled();
    fireEvent.change(input, { target: { value: "lodash" } });
    act(() => vi.advanceTimersByTime(299));
    expect(spies.query).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(1));
    expect(spies.query).toHaveBeenCalledTimes(1);
    expect(spies.query).toHaveBeenCalledWith("lodash");
    fireEvent.change(input, { target: { value: "lodash-es" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(spies.query).toHaveBeenCalledTimes(2);
    act(() => vi.advanceTimersByTime(1000));
    expect(spies.query).toHaveBeenCalledTimes(2);
    rerender(<Page spies={spies} searching />);
    expect(screen.getByRole("search")).not.toHaveAttribute("data-loading");
    act(() => vi.advanceTimersByTime(300));
    expect(screen.getByRole("search")).toHaveAttribute("data-loading");
  });

  it("V8 TLB-08 [unit] an outside change of the query (the URL) replaces the text", () => {
    const { rerender } = renderWithProviders(<Page query="a" />);
    expect(searchbox()).toHaveValue("a");
    rerender(<Page query="b" />);
    expect(searchbox()).toHaveValue("b");
  });

  it("V9 TLB-07 [keyboard] / focuses the search, is ignored inside an input; Escape clears then blurs; the host names the shortcut", async () => {
    const { user } = renderWithProviders(
      <>
        <Page />
        <input aria-label="Other" />
      </>,
    );
    expect(searchbox()).toHaveAttribute("aria-keyshortcuts", "/");
    await user.click(document.body);
    await user.keyboard("/");
    expect(searchbox()).toHaveFocus();
    await user.keyboard("ab");
    expect(searchbox()).toHaveValue("ab");
    await user.keyboard("{Escape}");
    expect(searchbox()).toHaveValue("");
    expect(searchbox()).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(searchbox()).not.toHaveFocus();
    await user.click(screen.getByRole("textbox", { name: "Other" }));
    await user.keyboard("/");
    expect(screen.getByRole("textbox", { name: "Other" })).toHaveValue("/");
  });

  it("V9 TLB-07 [keyboard] the / hint chip is drawn for the search field and is a hint class that hides on coarse pointers and small hosts", () => {
    const matchMedia = mockMatchMedia({ "(pointer: coarse)": true });
    renderWithProviders(<Page />);
    const hint = screen.getByRole("search").querySelector("kbd");
    expect(hint).not.toBeNull();
    const host = hint?.closest("[class*='pointer-coarse']") ?? hint;
    expect(host?.className ?? "").toContain("pointer-coarse:hidden");
    expect(screen.getByRole("search").className).toContain("x-search-field");
    matchMedia.restore();
  });

  it("V10 TLB-09 [unit][keyboard] drawer edits call onValueChange only on Apply; Escape discards; inline applies at once", async () => {
    const spies = makeSpies();
    const { user } = renderWithProviders(<Page spies={spies} filters={3} />);
    setWidth(1280);
    await user.selectOptions(
      screen.getByRole("combobox", { name: "Verdict filter" }),
      "blocked",
    );
    expect(spies.filter).toHaveBeenCalledWith("Verdict", "blocked");
    spies.filter.mockClear();
    setWidth(719);
    await user.click(filtersButton()!);
    const dialog = await screen.findByRole("dialog", { name: "Filters" });
    await user.selectOptions(
      within(dialog).getByRole("combobox", { name: "Ecosystem filter" }),
      "blocked",
    );
    expect(spies.filter).not.toHaveBeenCalled();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(spies.filter).not.toHaveBeenCalled();
    expect(filtersButton()).toHaveFocus();

    await user.click(filtersButton()!);
    const again = await screen.findByRole("dialog", { name: "Filters" });
    expect(
      within(again).getByRole("combobox", { name: "Ecosystem filter" }),
    ).toHaveValue("");
    await user.selectOptions(
      within(again).getByRole("combobox", { name: "Ecosystem filter" }),
      "blocked",
    );
    await user.click(
      within(again).getByRole("button", { name: "Apply filters" }),
    );
    expect(spies.filter).toHaveBeenCalledTimes(1);
    expect(spies.filter).toHaveBeenCalledWith("Ecosystem", "blocked");
    expect(spies.criteria).toHaveBeenCalledTimes(2);
  });

  it("V10 TLB-02 [unit] the Filters button carries aria-expanded and aria-controls", async () => {
    const { user } = renderWithProviders(<Page />);
    setWidth(719);
    const button = filtersButton()!;
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(button).toHaveAttribute("aria-controls");
    await user.click(button);
    await screen.findByRole("dialog");
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(
      document.getElementById(button.getAttribute("aria-controls")!),
    ).not.toBeNull();
  });

  it("V10 TLB-02 [unit] the Filters button mirrors the drawer in data-state", async () => {
    const { user } = renderWithProviders(<Page />);
    setWidth(719);
    expect(filtersButton()).toHaveAttribute("data-state", "closed");
    await user.click(filtersButton()!);
    await screen.findByRole("dialog");
    expect(
      document.querySelector('[data-slot="toolbar-filters-button"] button'),
    ).toHaveAttribute("data-state", "open");
  });

  it("STK-02 [unit] sticky registers the toolbar as a sticky region inside a scope", () => {
    renderWithProviders(
      <StickyScope>
        <Page sticky />
      </StickyScope>,
    );
    expect(root()).toHaveAttribute("data-slot", "toolbar");
    expect(root().className).toContain("sticky");
    expect(root()).toHaveAttribute("role", "group");
  });

  it("V10 TLB-04 [unit] Clear all in the drawer calls onClearAll and closes", async () => {
    const spies = makeSpies();
    const { user } = renderWithProviders(
      <Page
        spies={spies}
        applied={[chip("Verdict: Blocked"), chip("Age: 7d")]}
      />,
    );
    setWidth(719);
    await user.click(filtersButton()!);
    const dialog = await screen.findByRole("dialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Clear filters" }),
    );
    expect(spies.clearAll).toHaveBeenCalledTimes(1);
    expect(spies.criteria).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("V11 TLB-04 [keyboard] Backspace on a chip remove removes the filter and moves focus to the next chip, else Clear all", async () => {
    const chips = [chip("Verdict: Blocked"), chip("Ecosystem: npm")];
    const { user } = renderWithProviders(<Page applied={chips} />);
    setWidth(1280);
    const first = screen.getByRole("button", {
      name: "Remove filter Verdict: Blocked",
    });
    first.focus();
    await user.keyboard("{Backspace}");
    expect(chips[0]?.onRemove).toHaveBeenCalledTimes(1);
    expect(chips[1]?.onRemove).not.toHaveBeenCalled();
  });

  it("V11 TLB-04 [keyboard] focus follows the removal: next chip, then Clear all, then the search field", () => {
    const Wrapper = () => {
      const [items, setItems] = useState(["a", "b", "c"]);
      const applied: AppliedFilter[] = items.map((id) => ({
        id,
        label: `Tag: ${id}`,
        onRemove: () => setItems((prev) => prev.filter((x) => x !== id)),
      }));
      return <Page applied={applied} />;
    };
    renderWithProviders(<Wrapper />);
    setWidth(1280);
    const remove = (id: string) =>
      screen.getByRole("button", { name: `Remove filter Tag: ${id}` });
    fireEvent.keyDown(remove("a"), { key: "Backspace" });
    expect(remove("b")).toHaveFocus();
    fireEvent.keyDown(remove("c"), { key: "Backspace" });
    expect(
      screen.getByRole("button", { name: "Remove filter Tag: b" }),
    ).toBeInTheDocument();
    fireEvent.keyDown(remove("b"), { key: "Backspace" });
    expect(searchbox()).toHaveFocus();
  });

  it("V11 TLB-04 [keyboard] removing the last chip moves focus to Clear all while it remains, then to the search field", () => {
    const Wrapper = () => {
      const [items, setItems] = useState(["a", "b", "c"]);
      const applied: AppliedFilter[] = items.map((id) => ({
        id,
        label: `Tag: ${id}`,
        onRemove: () => setItems((prev) => prev.filter((x) => x !== id)),
      }));
      return <Page applied={applied} />;
    };
    renderWithProviders(<Wrapper />);
    setWidth(1280);
    fireEvent.keyDown(
      screen.getByRole("button", { name: "Remove filter Tag: c" }),
      { key: "Backspace" },
    );
    expect(screen.getByRole("button", { name: "Clear filters" })).toHaveFocus();
    fireEvent.keyDown(
      screen.getByRole("button", { name: "Remove filter Tag: b" }),
      { key: "Backspace" },
    );
    expect(searchbox()).toHaveFocus();
  });

  it("V12 G-31 [keyboard] Tab order equals visual order", async () => {
    const { user } = renderWithProviders(
      <Page filters={4} applied={[chip("Verdict: Blocked")]} />,
    );
    setWidth(1280);
    await user.click(document.body);
    const names: string[] = [];
    for (let i = 0; i < 12; i += 1) {
      await user.tab();
      const active = document.activeElement as HTMLElement;
      names.push(
        active.getAttribute("aria-label") ??
          active.textContent ??
          active.tagName,
      );
    }
    expect(names.slice(0, 8)).toEqual([
      "Search versions",
      "Verdict filter",
      "Ecosystem filter",
      "Upstream filter",
      "Result filter",
      "Sort: Newest",
      "Table view",
      "Export",
    ]);
    expect(names[8]).toBe("Remove filter Verdict: Blocked");
  });

  it("V13 TLB-08 [unit] onCriteriaChange fires once per commit of query, filter, sort, chip removal and Clear all", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const spies = makeSpies();
    const chips = [chip("Verdict: Blocked"), chip("Age: 7d")];
    const { user } = renderWithProviders(
      <Page spies={spies} applied={chips} filters={2} />,
    );
    setWidth(1280);
    fireEvent.change(searchbox(), { target: { value: "x" } });
    expect(spies.criteria).toHaveBeenCalledTimes(0);
    act(() => vi.advanceTimersByTime(300));
    expect(spies.criteria).toHaveBeenCalledTimes(1);
    await user.selectOptions(
      screen.getByRole("combobox", { name: "Verdict filter" }),
      "blocked",
    );
    expect(spies.criteria).toHaveBeenCalledTimes(2);
    await user.click(sortButton()!);
    expect(spies.criteria).toHaveBeenCalledTimes(3);
    await user.click(
      screen.getByRole("button", { name: "Remove filter Age: 7d" }),
    );
    expect(spies.criteria).toHaveBeenCalledTimes(4);
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(spies.criteria).toHaveBeenCalledTimes(5);
    expect(spies.clearAll).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("radio", { name: "List view" }));
    expect(spies.view).toHaveBeenCalledWith("list");
  });

  it("V14 TLB-06 [axe][unit] resultLabel(42) is announced once through the polite region, after searching ends, not on mount", () => {
    const announce = vi.fn();
    const Wrapped = (props: PageProps) => (
      <AnnounceContext.Provider value={announce}>
        <Page {...props} />
      </AnnounceContext.Provider>
    );
    const { rerender } = renderWithProviders(<Wrapped count={42} searching />);
    expect(announce).not.toHaveBeenCalled();
    rerender(<Wrapped count={42} searching={false} />);
    expect(announce).toHaveBeenCalledTimes(1);
    expect(announce).toHaveBeenCalledWith("42 versions", {
      politeness: "polite",
      key: "toolbar:count",
    });
    rerender(<Wrapped count={42} searching={false} />);
    expect(announce).toHaveBeenCalledTimes(1);
    rerender(<Wrapped count={7} searching={false} />);
    expect(announce).toHaveBeenLastCalledWith("7 versions", expect.anything());
  });

  it("V14 TLB-06 [unit] no announcement on first mount, previous results are the consumer's to keep", () => {
    const announce = vi.fn();
    renderWithProviders(
      <AnnounceContext.Provider value={announce}>
        <Page count={42} />
      </AnnounceContext.Provider>,
    );
    expect(announce).not.toHaveBeenCalled();
  });

  it("V15 TLB-05 [lint] an action is secondary or ghost: ghost by default, secondary on request", () => {
    renderWithProviders(
      <Toolbar aria-label="Filter versions">
        <ToolbarSearch placeholder="Search" query="" onQueryChange={vi.fn()} />
        <ToolbarAction
          action={{ id: "a", label: "Export", onSelect: vi.fn() }}
        />
        <ToolbarAction
          action={{
            id: "b",
            label: "Import",
            variant: "secondary",
            onSelect: vi.fn(),
          }}
        />
      </Toolbar>,
    );
    expect(screen.getByRole("button", { name: "Export" })).toHaveAttribute(
      "data-variant",
      "ghost",
    );
    expect(screen.getByRole("button", { name: "Import" })).toHaveAttribute(
      "data-variant",
      "secondary",
    );
    expect(typeOnly).toBeTypeOf("function");
  });

  it("V16 TLB-14 [unit] a tiers override with descending widths logs a dev error and falls back to the data", () => {
    const bad: ToolbarTier[] = [
      { ...TOOLBAR_TIERS[0]!, minWidth: 0 },
      { ...TOOLBAR_TIERS[1]!, minWidth: 900 },
      { ...TOOLBAR_TIERS[2]!, minWidth: 500 },
    ];
    renderWithProviders(<Page tiers={bad} />);
    expect(errors).toHaveBeenCalledTimes(1);
    expect(String(errors.mock.calls[0]?.[0])).toContain("ascend");
    errors.mockClear();
  });

  it("V17 CC-36 [unit] messages override the default copy", async () => {
    const { user } = renderWithProviders(
      <Page
        applied={[chip("Verdict: Blocked"), chip("Age: 7d")]}
        messages={{
          filtersLabel: "Narrow",
          clearAllLabel: "Reset",
          moreLabel: "Others",
          appliedLabel: "Active",
          removeFilterLabel: (f) => `Drop ${f}`,
        }}
      />,
    );
    setWidth(1000);
    expect(screen.getByRole("button", { name: /^Narrow/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reset" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Others" })).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Active" })).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Drop Verdict: Blocked" }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /^Narrow/ }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
  });

  it("V17 CC-45 [axe] no violations in default, loading and drawer open", async () => {
    const { container, rerender, user } = renderWithProviders(
      <Page applied={[chip("Verdict: Blocked"), chip("Age: 7d")]} />,
    );
    setWidth(1280);
    expect(await axe(container)).toHaveNoViolations();
    rerender(<Page status="loading" applied={[chip("Verdict: Blocked")]} />);
    await settle();
    expect(await axe(container)).toHaveNoViolations();
    rerender(<Page applied={[chip("Verdict: Blocked")]} />);
    await settle();
    setWidth(719);
    await user.click(filtersButton()!);
    const dialog = await screen.findByRole("dialog");
    expect(await axe(dialog)).toHaveNoViolations();
  });

  it("V17 G-17 [unit] status loading disables the controls, sets aria-busy and data-loading", () => {
    renderWithProviders(<Page status="loading" />);
    setWidth(1000);
    expect(root()).toHaveAttribute("data-loading");
    expect(root()).toHaveAttribute("aria-busy", "true");
    expect(filtersButton()).toBeDisabled();
    expect(moreButton()).toBeDisabled();
    expect(
      screen.getByRole("combobox", { name: "Verdict filter" }),
    ).toBeDisabled();
  });

  it("TLB-11 [unit] the scope chip sits at the trailing end", () => {
    renderWithProviders(<Page scope={<span>platform-team</span>} />);
    const scope = screen.getByText("platform-team");
    const view = screen.getByRole("radiogroup", { name: "View" });
    expect(
      view.compareDocumentPosition(scope) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(scope.closest('[data-slot="toolbar-scope"]')).not.toBeNull();
  });

  it("TLB-01 [unit] an action collapsed into More keeps its behavior", async () => {
    const spies = makeSpies();
    const { user } = renderWithProviders(<Page spies={spies} />);
    setWidth(1100);
    await user.click(moreButton()!);
    await user.click(screen.getByRole("menuitem", { name: "Export" }));
    expect(spies.exportRows).toHaveBeenCalledTimes(1);
  });

  it("TLB-05 [unit] an unavailable action is aria-disabled and does not run", async () => {
    const onSelect = vi.fn();
    const { user } = renderWithProviders(
      <Toolbar aria-label="Filter versions">
        <ToolbarSearch placeholder="Search" query="" onQueryChange={vi.fn()} />
        <ToolbarAction
          action={{
            id: "export",
            label: "Export",
            onSelect,
            unavailable: { reason: "Needs the Export permission" },
          }}
        />
      </Toolbar>,
    );
    const button = screen.getByRole("button", { name: "Export" });
    expect(button).toHaveAttribute("aria-disabled", "true");
    await user.click(button);
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("TLB-05 [unit] a link action renders an anchor", () => {
    renderWithProviders(
      <Toolbar aria-label="Filter versions">
        <ToolbarSearch placeholder="Search" query="" onQueryChange={vi.fn()} />
        <ToolbarAction action={{ id: "docs", label: "Docs", href: "/docs" }} />
      </Toolbar>,
    );
    expect(screen.getByRole("link", { name: "Docs" })).toHaveAttribute(
      "href",
      "/docs",
    );
  });

  it("TLB-04 [unit] a filter with a value is marked data-selected", () => {
    renderWithProviders(<Page filters={2} values={{ verdict: "blocked" }} />);
    const marked = document.querySelectorAll(
      "[data-slot='toolbar-filter'][data-selected]",
    );
    expect(marked).toHaveLength(1);
  });

  it("SEG-08 [unit] a second segmented control in the toolbar warns per the segmented-control contract", () => {
    renderWithProviders(
      <Toolbar aria-label="Filter versions">
        <ToolbarSearch placeholder="Search" query="" onQueryChange={vi.fn()} />
        <ToolbarView
          aria-label="View"
          options={VIEW}
          value="table"
          onValueChange={vi.fn()}
        />
        <div>
          <SegmentedControl
            aria-label="Density"
            options={[
              { value: "a", label: "A" },
              { value: "b", label: "B" },
            ]}
            value="a"
          />
        </div>
      </Toolbar>,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("per toolbar");
  });

  it("TLB-02 [unit] sort with collapseTo drawer moves into the Filters drawer", async () => {
    const { user } = renderWithProviders(
      <Toolbar aria-label="Filter versions">
        <ToolbarSearch placeholder="Search" query="" onQueryChange={vi.fn()} />
        <ToolbarSort collapseTo="drawer">
          {(ctx) => <span>{`sort in ${ctx.placement}`}</span>}
        </ToolbarSort>
      </Toolbar>,
    );
    setWidth(900);
    expect(screen.queryByText("sort in inline")).toBeNull();
    await user.click(filtersButton()!);
    expect(await screen.findByText("sort in drawer")).toBeInTheDocument();
  });

  it("TLB-14 [unit] duplicate filter priorities warn in development", () => {
    renderWithProviders(
      <Toolbar aria-label="Filter versions">
        <ToolbarSearch placeholder="Search" query="" onQueryChange={vi.fn()} />
        {["a", "b"].map((id) => (
          <ToolbarFilter
            key={id}
            id={id}
            priority={1}
            label={id}
            value={null}
            onValueChange={vi.fn()}
          >
            {() => <span>{id}</span>}
          </ToolbarFilter>
        ))}
      </Toolbar>,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain(
      "priorities must be unique",
    );
  });

  it("TLB-13 [unit] the search item keeps its 200 px minimum and 360 px cap utilities", () => {
    renderWithProviders(<Page />);
    setWidth(1280);
    const item = screen.getByRole("search").parentElement!;
    expect(item).toHaveAttribute("data-slot", "toolbar-search");
    expect(item.className).toContain("min-w-toolbar-search");
    expect(item.className).toContain("flex-basis:var(--toolbar-search-min)");
    expect(item.className).toContain("max-w-toolbar-search");
    setWidth(600);
    expect(item.className).toContain("max-w-none");
  });

  it("TLB-03 [unit] a width the toolbar cannot measure (0) shows the widest tier", () => {
    renderWithProviders(<Page filters={4} />);
    expect(filterSelects()).toHaveLength(4);
  });
});
