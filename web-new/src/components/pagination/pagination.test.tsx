import { createRef, useState, type ReactNode } from "react";
import { act, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AnnounceContext } from "@/hooks";
import { AppProviders } from "@/lib/app-providers";
import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  PAGINATION_PARAMS,
  Pagination,
  parsePageSize,
  resolvePageSize,
  usePageSize,
  usePaginationMessages,
  type PaginationProps,
} from "./index";

import source from "./pagination.tsx?raw";
import sourceModel from "./pagination.model.ts?raw";
import sourceVariants from "./pagination.variants.ts?raw";

let errors: ReturnType<typeof vi.spyOn>;
// Node's experimental localStorage shadows jsdom's; give the device memory a real store.
const store = new Map<string, string>();
const memory = {
  getItem: (k: string) => store.get(k) ?? null,
  setItem: (k: string, v: string) => void store.set(k, String(v)),
  removeItem: (k: string) => void store.delete(k),
  clear: () => store.clear(),
};
beforeEach(() => {
  Object.defineProperty(window, "localStorage", {
    configurable: true,
    value: memory,
  });
  store.clear();
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const base: PaginationProps = {
  cursor: "c50",
  onCursorChange: () => {},
  previous: { cursor: null },
  next: { cursor: "c100" },
  pageSize: 50,
  onPageSizeChange: () => {},
  range: { from: 51, to: 100 },
  total: 1204,
  resultsTarget: "results",
};
const setup = (props: Partial<PaginationProps> = {}, extra?: ReactNode) =>
  renderWithProviders(
    <>
      <h2 id="results" tabIndex={-1}>
        Results
      </h2>
      <Pagination {...base} {...props} />
      {extra}
    </>,
  );
const prev = () => screen.getByRole("button", { name: "Previous page" });
const next = () => screen.getByRole("button", { name: "Next page" });
const nav = () => screen.getByRole("navigation", { name: "Pagination" });

// Owns the status like a consumer with query state.
function Harness(props: Partial<PaginationProps> & { steps?: string[] }) {
  const [status, setStatus] = useState<"ready" | "loading" | "error">("ready");
  const [cursor, setCursor] = useState<string | null>("c50");
  return (
    <>
      <h2 id="results" tabIndex={-1}>
        Results
      </h2>
      <button onClick={() => setCursor("outside")}>outside</button>
      <button onClick={() => setStatus("loading")}>load</button>
      <button onClick={() => setStatus("ready")}>ready</button>
      <button onClick={() => setStatus("error")}>fail</button>
      <Pagination
        {...base}
        cursor={cursor}
        status={status}
        onCursorChange={(c) => {
          props.onCursorChange?.(c);
          setStatus("loading");
        }}
        {...props}
      />
    </>
  );
}

describe("Pagination", () => {
  it("V1 CC-12 CC-13 CC-14 [unit]: ref reaches the root div, className last, style and data attributes merge", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = setup({
      ref,
      className: "mt-4",
      style: { marginTop: 3 },
      "data-x": "y",
    } as Partial<PaginationProps>);
    const root = container.querySelector('[data-slot="pagination"]')!;
    expect(ref.current).toBeInstanceOf(HTMLDivElement);
    expect(ref.current).toBe(root);
    expect(root.className.split(" ").pop()).toBe("mt-4");
    expect(root).toHaveStyle({ marginTop: "3px" });
    expect(root).toHaveAttribute("data-x", "y");
    expect(nav()).toHaveAttribute("data-slot", "pagination-nav");
    expect(
      container.querySelector('[data-slot="pagination-previous"]'),
    ).not.toBeNull();
    expect(
      container.querySelector('[data-slot="pagination-next"]'),
    ).not.toBeNull();
    expect(
      container.querySelector('[data-slot="pagination-range"]'),
    ).toHaveTextContent("51 to 100 of 1,204");
  });

  it("V2 PGN-01 [unit]: no page number, page X of Y or jump input, also with total 5,000", () => {
    setup({ total: 5000, range: { from: 1, to: 50 } });
    expect(screen.queryByRole("spinbutton")).toBeNull();
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.queryByText(/page \d+/i)).toBeNull();
    expect(screen.queryByText(/of \d+ pages/i)).toBeNull();
    expect(screen.getAllByRole("button")).toHaveLength(2);
  });

  it("V3 PGN-02 [unit]: the select offers 25, 50, 100, is named Rows per page and shows 50 per page", async () => {
    const { user } = setup();
    const trigger = screen.getByRole("combobox", { name: "Rows per page" });
    expect(trigger).toHaveTextContent("50 per page");
    await user.click(trigger);
    const options = screen.getAllByRole("option").map((o) => o.textContent);
    expect(options).toEqual(["25 per page", "50 per page", "100 per page"]);
  });

  it("V3 PGN-02 [unit]: parsePageSize accepts 25, 50, 100 and defaults to 50 (25 on coarse)", () => {
    expect(parsePageSize("25", false)).toBe(25);
    expect(parsePageSize("100", false)).toBe(100);
    expect(parsePageSize("50", true)).toBe(50);
    for (const raw of [null, undefined, "", "abc", "30", "1000", "50.5"]) {
      expect(parsePageSize(raw, false)).toBe(50);
      expect(parsePageSize(raw, true)).toBe(25);
    }
  });

  it("V3 PGN-02 [unit]: usePageSize order is URL, then per person per table memory, then default; a throwing store falls back", () => {
    const opts = { tableId: "activity", personId: "p1" };
    const a = renderHook(() => usePageSize({ ...opts, urlValue: null }));
    expect(a.result.current.pageSize).toBe(50);
    act(() => a.result.current.onPageSizeChange(100));
    expect(a.result.current.pageSize).toBe(100);

    const b = renderHook(() => usePageSize({ ...opts, urlValue: null }));
    expect(b.result.current.pageSize).toBe(100);
    const other = renderHook(() =>
      usePageSize({ tableId: "tokens", personId: "p1", urlValue: null }),
    );
    expect(other.result.current.pageSize).toBe(50);
    const person = renderHook(() =>
      usePageSize({ tableId: "activity", personId: "p2", urlValue: null }),
    );
    expect(person.result.current.pageSize).toBe(50);
    const url = renderHook(() => usePageSize({ ...opts, urlValue: "25" }));
    expect(url.result.current.pageSize).toBe(25);
    const bad = renderHook(() => usePageSize({ ...opts, urlValue: "31" }));
    expect(bad.result.current.pageSize).toBe(100);

    vi.spyOn(memory, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    vi.spyOn(memory, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    const c = renderHook(() => usePageSize({ ...opts, urlValue: null }));
    expect(c.result.current.pageSize).toBe(50);
    expect(() =>
      act(() => c.result.current.onPageSizeChange(25)),
    ).not.toThrow();
  });

  it("V3 PGN-02 [unit]: resolvePageSize, for code with no component, agrees with usePageSize at every step", () => {
    const opts = { tableId: "jobs", personId: "p1" };
    const both = (urlValue: string | null) => ({
      fn: resolvePageSize({ ...opts, urlValue }),
      hook: renderHook(() => usePageSize({ ...opts, urlValue })).result.current
        .pageSize,
    });
    expect(both(null)).toEqual({ fn: 50, hook: 50 });
    expect(both("25")).toEqual({ fn: 25, hook: 25 });
    expect(both("31")).toEqual({ fn: 50, hook: 50 });
    const saved = renderHook(() => usePageSize({ ...opts, urlValue: null }));
    act(() => saved.result.current.onPageSizeChange(100));
    expect(both(null)).toEqual({ fn: 100, hook: 100 });
    expect(both("25")).toEqual({ fn: 25, hook: 25 });
    expect(both("31")).toEqual({ fn: 100, hook: 100 });
    const media = mockMatchMedia({ "(pointer: coarse)": true });
    expect(resolvePageSize({ tableId: "fresh", urlValue: null })).toBe(25);
    media.restore();
  });

  it("V3 PGN-02 [unit]: coarse pointers default to 25", () => {
    const media = mockMatchMedia({ "(pointer: coarse)": true });
    const { result } = renderHook(() =>
      usePageSize({ tableId: "t", urlValue: undefined }),
    );
    expect(result.current.pageSize).toBe(25);
    media.restore();
  });

  it("V4 PGN-04 [axe][keyboard]: at the first page Previous is aria-disabled, focusable and blocks click and Enter; names contain the visible words", async () => {
    const onCursorChange = vi.fn();
    const { user, container } = setup({ previous: null, onCursorChange });
    const p = prev();
    expect(p).toHaveAttribute("aria-disabled", "true");
    expect(p).not.toBeDisabled();
    expect(p).toHaveTextContent("Previous");
    expect(next()).toHaveTextContent("Next");
    p.focus();
    expect(p).toHaveFocus();
    await user.click(p);
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(onCursorChange).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 PGN-04 [unit]: at the last page Next is aria-disabled, the range reads End of results and Next keeps its word", async () => {
    const onCursorChange = vi.fn();
    const { user, container } = setup({
      next: null,
      total: undefined,
      onCursorChange,
    });
    expect(next()).toHaveAttribute("aria-disabled", "true");
    expect(next()).toHaveTextContent("Next");
    expect(
      container.querySelector('[data-slot="pagination-range"]'),
    ).toHaveTextContent("End of results");
    await user.click(next());
    expect(onCursorChange).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V4 PGN-04 [unit]: enabled buttons pass the cursor to load: next.cursor, or previous.cursor including null", async () => {
    const onCursorChange = vi.fn();
    const { user } = setup({ onCursorChange });
    await user.click(next());
    expect(onCursorChange).toHaveBeenLastCalledWith("c100");
    await user.click(prev());
    expect(onCursorChange).toHaveBeenLastCalledWith(null);
    await user.keyboard("{Enter}");
    expect(onCursorChange).toHaveBeenCalledTimes(3);
  });

  it("V5 PGN-04 [keyboard]: Tab order is the size select, Previous, Next, also at the first page", async () => {
    const { user } = setup({ previous: null });
    await user.tab();
    expect(
      screen.getByRole("combobox", { name: "Rows per page" }),
    ).toHaveFocus();
    await user.tab();
    expect(prev()).toHaveFocus();
    await user.tab();
    expect(next()).toHaveFocus();
  });

  it("V6 PGN-02 [unit]: changing the size calls onPageSizeChange once and never onCursorChange", async () => {
    const onPageSizeChange = vi.fn();
    const onCursorChange = vi.fn();
    const { user } = setup({ onPageSizeChange, onCursorChange });
    await user.click(screen.getByRole("combobox", { name: "Rows per page" }));
    await user.click(screen.getByRole("option", { name: "25 per page" }));
    expect(onPageSizeChange).toHaveBeenCalledTimes(1);
    expect(onPageSizeChange).toHaveBeenCalledWith(25);
    expect(onCursorChange).not.toHaveBeenCalled();
  });

  it("V7 PGN-06 [unit]: loading sets aria-busy, both buttons aria-disabled, the spinner shows on the clicked button after 300 ms and holds 500 ms; the range text does not change", () => {
    vi.useFakeTimers();
    const view = renderWithProviders(<Harness />);
    const rangeText = () =>
      view.container.querySelector('[data-slot="pagination-range"]')!
        .textContent;
    const spinner = (el: HTMLElement) =>
      el.querySelector<HTMLElement>('[data-slot="spinner"]')!;
    const shown = (el: HTMLElement) =>
      !spinner(el).className.split(" ").includes("invisible");
    const before = rangeText();
    act(() => next().click());
    expect(nav()).toHaveAttribute("aria-busy", "true");
    expect(
      view.container.querySelector('[data-slot="pagination"]'),
    ).toHaveAttribute("data-loading");
    expect(prev()).toHaveAttribute("aria-disabled", "true");
    expect(next()).toHaveAttribute("aria-disabled", "true");
    expect(next()).toHaveAttribute("data-loading");
    expect(prev()).not.toHaveAttribute("data-loading");
    expect(shown(next())).toBe(false);
    act(() => void vi.advanceTimersByTime(299));
    expect(shown(next())).toBe(false);
    act(() => void vi.advanceTimersByTime(1));
    expect(shown(next())).toBe(true);
    expect(shown(prev())).toBe(false);
    expect(rangeText()).toBe(before);
    act(() => screen.getByText("ready").click());
    act(() => void vi.advanceTimersByTime(499));
    expect(shown(next())).toBe(true);
    act(() => void vi.advanceTimersByTime(1));
    expect(shown(next())).toBe(false);
    expect(nav()).not.toHaveAttribute("aria-busy");
  });

  it("V7 PGN-06 [unit]: a click while loading does nothing", async () => {
    const onCursorChange = vi.fn();
    const { user } = setup({ status: "loading", onCursorChange });
    await user.click(next());
    await user.click(prev());
    expect(onCursorChange).not.toHaveBeenCalled();
  });

  it("V8 CC-43 R-08 [unit]: status error renders the error slot above the footer, buttons stay enabled, no aria-live of its own", async () => {
    const onCursorChange = vi.fn();
    const { container, user } = setup({
      status: "error",
      onCursorChange,
      error: (
        <div role="alert">Couldn&apos;t load the next page. Try again.</div>
      ),
    });
    const alert = screen.getByText(/Couldn.t load/);
    expect(
      alert.compareDocumentPosition(nav()) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(prev()).not.toHaveAttribute("aria-disabled");
    await user.click(next());
    expect(onCursorChange).toHaveBeenCalledWith("c100");
    const root = container.querySelector('[data-slot="pagination"]')!;
    expect(root.querySelector("[aria-live]")).toBeNull();
    expect(
      root.querySelectorAll('[role="status"], [role="alert"]'),
    ).toHaveLength(1);
  });

  it("V8 CC-43 [unit]: the error slot renders only while status is error", () => {
    setup({ status: "ready", error: <div role="alert">x</div> });
    expect(screen.queryByText("x")).toBeNull();
  });

  it("V9 fragment Empty [unit]: empty renders nothing", () => {
    const { container } = renderWithProviders(<Pagination {...base} empty />);
    expect(container.querySelector("[data-slot=pagination]")).toBeNull();
    expect(screen.queryByRole("navigation")).toBeNull();
  });

  it("V10 PGN-05 [keyboard][axe]: Next then loading to ready moves focus to resultsTarget and announces Showing 51 to 100 once; an outside cursor change does not move focus", async () => {
    const { user, container } = renderWithProviders(<Harness />);
    const heading = screen.getByRole("heading", { name: "Results" });
    await user.click(next());
    expect(heading).not.toHaveFocus();
    await user.click(screen.getByText("ready"));
    expect(heading).toHaveFocus();
    await waitFor(() =>
      expect(screen.getByRole("status")).toHaveTextContent("Showing 51 to 100"),
    );
    expect(screen.getByRole("status").textContent).toBe("Showing 51 to 100");

    (document.activeElement as HTMLElement).blur();
    await user.click(screen.getByText("outside"));
    await user.click(screen.getByText("load"));
    await user.click(screen.getByText("ready"));
    expect(heading).not.toHaveFocus();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V10 PGN-05 [unit]: resultsTarget accepts a ref; a failed request does not move focus", async () => {
    const target = createRef<HTMLHeadingElement>();
    const say = vi.fn();
    function Ref() {
      const [status, setStatus] = useState<"ready" | "loading" | "error">(
        "ready",
      );
      return (
        <AnnounceContext.Provider value={say}>
          <h2 ref={target} tabIndex={-1}>
            Results
          </h2>
          <button onClick={() => setStatus("ready")}>ready</button>
          <button onClick={() => setStatus("error")}>fail</button>
          <Pagination
            {...base}
            status={status}
            resultsTarget={target}
            onCursorChange={() => setStatus("loading")}
          />
        </AnnounceContext.Provider>
      );
    }
    const { user } = renderWithProviders(<Ref />);
    await user.click(next());
    await user.click(screen.getByText("fail"));
    expect(target.current).not.toHaveFocus();
    expect(say).not.toHaveBeenCalled();
    await user.click(next());
    await user.click(screen.getByText("ready"));
    expect(target.current).toHaveFocus();
    expect(say).toHaveBeenCalledTimes(1);
    expect(say).toHaveBeenCalledWith("Showing 51 to 100", expect.anything());
  });

  it("V10 PGN-05 [unit]: a promise from onCursorChange shows loading on the clicked button and hands off focus when it settles", async () => {
    let resolve!: () => void;
    const done = new Promise<void>((r) => (resolve = r));
    const say = vi.fn();
    const { user } = renderWithProviders(
      <AnnounceContext.Provider value={say}>
        <h2 id="results" tabIndex={-1}>
          Results
        </h2>
        <Pagination {...base} onCursorChange={() => done} />
      </AnnounceContext.Provider>,
    );
    await user.click(next());
    expect(next()).toHaveAttribute("aria-busy", "true");
    expect(screen.getByRole("heading")).not.toHaveFocus();
    await act(async () => resolve());
    await waitFor(() => expect(screen.getByRole("heading")).toHaveFocus());
    expect(say).toHaveBeenCalledTimes(1);
  });

  it("V11 PGN-07 [unit]: selectionCount 3 at a page change appends Selection cleared; 0 does not", async () => {
    for (const [count, expected] of [
      [3, "Showing 51 to 100. Selection cleared"],
      [0, "Showing 51 to 100"],
    ] as const) {
      const say = vi.fn();
      const { user, unmount } = renderWithProviders(
        <AnnounceContext.Provider value={say}>
          <Harness selectionCount={count} />
        </AnnounceContext.Provider>,
      );
      await user.click(next());
      await user.click(screen.getByText("ready"));
      expect(say).toHaveBeenCalledTimes(1);
      expect(say.mock.calls[0]![0]).toBe(expected);
      unmount();
    }
  });

  it("V12 PGN-08 [unit]: with total 1204 the range reads 1 to 50 of 1,204; without it Showing 1 to 50; never N/A", () => {
    const first = { range: { from: 1, to: 50 }, previous: null } as const;
    const a = setup({ ...first, total: 1204 });
    expect(a.container).toHaveTextContent("1 to 50 of 1,204");
    a.unmount();
    const b = setup({ ...first, total: undefined });
    expect(b.container).toHaveTextContent("Showing 1 to 50");
    expect(b.container).not.toHaveTextContent(/N\/A|of/);
  });

  it("V13 PGN-03 [unit]: PAGINATION_PARAMS names the URL parameters", () => {
    expect(PAGINATION_PARAMS).toEqual({ cursor: "after", pageSize: "limit" });
  });

  it("V14 CC-36 [unit]: messages override names, options and the range", async () => {
    const { user, container } = setup({
      messages: {
        previousName: "Page precedente",
        nextName: "Page suivante",
        navLabel: "Pages",
        pageSizeLabel: "Lignes",
        pageSizeOption: (s) => `${s} lignes`,
        rangeWithTotal: (f, t, n) => `${f}-${t}/${n}`,
      },
    });
    expect(
      screen.getByRole("navigation", { name: "Pages" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Page precedente" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Page suivante" }),
    ).toBeInTheDocument();
    expect(container).toHaveTextContent("51-100/1204");
    await user.click(screen.getByRole("combobox", { name: "Lignes" }));
    expect(
      screen.getByRole("option", { name: "25 lignes" }),
    ).toBeInTheDocument();
  });

  it("V14 CC-36 [unit]: the default copy follows the active locale", () => {
    const wrapper = ({ children }: { children: ReactNode }) => (
      <AppProviders>{children}</AppProviders>
    );
    const { result } = renderHook(() => usePaginationMessages(), { wrapper });
    expect(result.current.pageSizeOption(100)).toBe("100 per page");
    expect(result.current.rangeWithTotal(1, 25, 1204)).toBe("1 to 25 of 1,204");
  });

  it("V14 CC-36 [unit]: every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <h2 id="results" tabIndex={-1}>
          Results
        </h2>
        <Pagination {...base} />
      </>,
      { locale: "en-XA" },
    );
    await screen.findByRole("navigation");
    expect(untranslatedText(container, { allow: ["Results"] })).toEqual([]);
  });

  it("V14 CC-36 [unit]: aria-label overrides the nav name", () => {
    setup({ "aria-label": "Activity pages" });
    expect(
      screen.getByRole("navigation", { name: "Activity pages" }),
    ).toBeInTheDocument();
  });

  it("V15 CC-45 [axe]: no console.error and no violations in default, first page, loading and error", async () => {
    const cases: Partial<PaginationProps>[] = [
      {},
      { previous: null, range: { from: 1, to: 50 } },
      { status: "loading" },
      { status: "error", error: <div role="alert">Try again</div> },
    ];
    for (const props of cases) {
      const { container, unmount } = setup(props);
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
    expect(errors).not.toHaveBeenCalled();
  });

  it("R-08 [unit]: the component renders no live region of its own and its source never names inline-alert or aria-live", () => {
    const { container } = renderWithProviders(
      <Pagination {...base} status="loading" />,
    );
    const root = container.querySelector('[data-slot="pagination"]')!;
    expect(
      root.querySelector("[aria-live], [role=status], [role=alert]"),
    ).toBeNull();
    for (const file of [source, sourceModel, sourceVariants]) {
      expect(file).not.toMatch(/inline-alert|aria-live/);
    }
  });

  it("PGN-08 [unit]: omitted range hides the label but keeps its slot; a set of one page warns in development", () => {
    const view = setup({ range: undefined, total: undefined });
    const range = view.container.querySelector(
      '[data-slot="pagination-range"]',
    )!;
    expect(range).toBeEmptyDOMElement();
    view.unmount();
    const warn = vi.spyOn(console, "warn");
    setup({ previous: null, next: null });
    expect(warn).toHaveBeenCalled();
  });

  it("CC-33 [unit]: coarse pointers get the native select from the select component", () => {
    const media = mockMatchMedia({ "(pointer: coarse)": true });
    const { container } = setup({ pageSize: 25 });
    const native = container.querySelector("select")!;
    expect(native).toHaveAccessibleName("Rows per page");
    expect(native).toHaveValue("25");
    media.restore();
  });

  it("PGN-09 [unit]: sticky adds the bottom-sticky footer class only when asked", () => {
    const a = setup({ sticky: true });
    expect(
      a.container.querySelector('[data-slot="pagination"]')!.className,
    ).toContain("sticky");
    a.unmount();
    const b = setup({});
    expect(
      b.container.querySelector('[data-slot="pagination"]')!.className,
    ).not.toContain("sticky");
  });
});
