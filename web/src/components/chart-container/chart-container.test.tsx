import { createRef, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, within } from "@testing-library/react";

import { AnnounceContext, type Announce } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { I18nProvider } from "@/lib/i18n";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { ChartContainer, Sparkline } from "./index";
import { niceAxis } from "./chart-container.geometry";
import {
  allowed,
  blocked,
  cacheHits,
  cacheMisses,
  days,
  ecosystems,
  quarantined,
  requests,
} from "./chart-container.data";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V2 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
});

const series = [
  { id: "req", label: "Requests", values: requests },
  { id: "hit", label: "Cache hits", values: cacheHits },
];
const base = {
  title: "Requests and cache hits, last 7 days",
  caption: "Sep 23 to Sep 29, UTC",
  unit: "requests",
  categories: days,
  series,
};
const verdicts = [
  { id: "a", label: "Allowed", verdict: "allowed" as const, values: allowed },
  {
    id: "q",
    label: "Quarantined",
    verdict: "quarantined" as const,
    values: quarantined,
  },
  { id: "b", label: "Blocked", verdict: "blocked" as const, values: blocked },
];
const root = (c: HTMLElement) =>
  c.querySelector<HTMLElement>('[data-slot="chart-container"]')!;
const plot = (c: HTMLElement) =>
  c.querySelector<HTMLElement>('[data-slot="chart-plot"]')!;
const readout = (c: HTMLElement) =>
  c.querySelector<HTMLElement>('[data-slot="chart-readout"]');
const parts = (c: HTMLElement, part: string) =>
  c.querySelectorAll(`[data-part="${part}"]`);

describe("V1 CC-12 to CC-14, CC-20 root escape hatches", () => {
  it("V1 CC-12 [ref] ref points at the root element", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <ChartContainer ref={ref} {...base} />,
    );
    expect(ref.current).toBe(root(container));
  });
  it("V1 CC-13 [className] className is merged last, style and data-* pass through, variant and orientation mirror", () => {
    const { container, rerender } = renderWithProviders(
      <ChartContainer
        {...base}
        className="custom"
        style={{ marginTop: 3 }}
        data-x="1"
      />,
    );
    expect(root(container)).toHaveClass("custom", "w-full");
    expect(root(container)).toHaveStyle({ marginTop: "3px" });
    expect(root(container)).toHaveAttribute("data-x", "1");
    expect(root(container)).toHaveAttribute("data-variant", "line");
    expect(root(container)).not.toHaveAttribute("data-orientation");
    rerender(
      <ChartContainer {...base} variant="bars" orientation="horizontal" />,
    );
    expect(root(container)).toHaveAttribute("data-variant", "bars");
    expect(root(container)).toHaveAttribute("data-orientation", "horizontal");
  });
  it("V1 CC-16 [role] the root is a group named by the heading, level is a prop", () => {
    renderWithProviders(<ChartContainer {...base} level={4} />);
    const group = screen.getByRole("group", { name: base.title });
    expect(within(group).getByRole("heading", { level: 4 })).toHaveTextContent(
      base.title,
    );
  });
});

describe("V2 CC-22, CC-36, CC-45 state parity and messages", () => {
  it("V2 CC-22 [state] hiddenSeries controlled and uncontrolled behave the same", async () => {
    const onChange = vi.fn();
    const { user, rerender } = renderWithProviders(
      <ChartContainer
        {...base}
        hiddenSeries={[]}
        onHiddenSeriesChange={onChange}
      />,
    );
    const item = () => screen.getByRole("button", { name: "Show Cache hits" });
    await user.click(item());
    expect(onChange).toHaveBeenLastCalledWith(["hit"]);
    expect(item()).toHaveAttribute("aria-pressed", "true");
    rerender(
      <ChartContainer
        {...base}
        hiddenSeries={["hit"]}
        onHiddenSeriesChange={onChange}
      />,
    );
    expect(item()).toHaveAttribute("aria-pressed", "false");
  });
  it("V2 CC-22 [state] defaultHiddenSeries starts hidden and toggles itself", async () => {
    const onChange = vi.fn();
    const { user, container } = renderWithProviders(
      <ChartContainer
        {...base}
        defaultHiddenSeries={["hit"]}
        onHiddenSeriesChange={onChange}
      />,
    );
    const item = screen.getByRole("button", { name: "Show Cache hits" });
    expect(item).toHaveAttribute("aria-pressed", "false");
    expect(
      container.querySelector('[data-series="hit"][data-pattern]'),
    ).toBeNull();
    await user.click(item);
    expect(item).toHaveAttribute("aria-pressed", "true");
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(container.querySelector('g[data-series="hit"]')).not.toBeNull();
  });
  it("V2 CC-22 [state] tableOpen controlled and uncontrolled", async () => {
    const onOpen = vi.fn();
    const { user, container, rerender } = renderWithProviders(
      <ChartContainer {...base} tableOpen={false} onTableOpenChange={onOpen} />,
    );
    const toggle = screen.getByRole("button", { name: "View as table" });
    await user.click(toggle);
    expect(onOpen).toHaveBeenLastCalledWith(true);
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    rerender(<ChartContainer {...base} tableOpen onTableOpenChange={onOpen} />);
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(container.querySelector("details")).toHaveProperty("open", true);
  });
  it("V2 CC-22 [state] the table starts open when the viewport is 640px or narrower", async () => {
    const { mockMatchMedia } = await import("@/test/match-media");
    const mm = mockMatchMedia({ "(max-width: 640px)": true });
    const { container } = renderWithProviders(<ChartContainer {...base} />);
    expect(container.querySelector("details")).toHaveProperty("open", true);
    mm.restore();
  });
  it("V2 CC-36 [messages] copy comes from messages", () => {
    renderWithProviders(
      <ChartContainer
        {...base}
        messages={{
          viewAsTable: "Datentabelle",
          seriesToggleLabel: (l) => `Zeige ${l}`,
        }}
      />,
    );
    expect(
      screen.getByRole("button", { name: "Datentabelle" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Zeige Requests" }),
    ).toBeInTheDocument();
  });
});

describe("V3 CHT-01 alternative table", () => {
  it("V3 CHT-01 [axe] the table carries the same values and units as the chart", async () => {
    const { container } = renderWithProviders(
      <ChartContainer {...base} defaultTableOpen />,
    );
    const table = screen.getByRole("table", {
      name: `${base.title}, ${base.unit}`,
    });
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Category", "Requests", "Cache hits"]);
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(days.length);
    expect(
      within(rows[4]!)
        .getAllByRole("cell")
        .map((c) => c.textContent),
    ).toEqual(["188,000", "178,000"]);
    expect(within(rows[4]!).getByRole("rowheader")).toHaveTextContent(
      "Sep 27, 2026 (UTC)",
    );
    expect(await axe(container)).toHaveNoViolations();
  });
  it("V3 CHT-01 [keyboard] the toggle is reachable and drives details", async () => {
    const { user, container } = renderWithProviders(
      <ChartContainer {...base} />,
    );
    const toggle = screen.getByRole("button", { name: "View as table" });
    expect(toggle).toHaveAttribute(
      "aria-controls",
      container.querySelector("details")!.id,
    );
    toggle.focus();
    await user.keyboard("{Enter}");
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(container.querySelector("details")).toHaveProperty("open", true);
  });
  it("V3 CHT-01 [unit] a null value reads as no value in the table", () => {
    renderWithProviders(
      <ChartContainer
        {...base}
        defaultTableOpen
        series={[
          { id: "r", label: "Requests", values: [1, null, 3, 4, 5, 6, 7] },
        ]}
      />,
    );
    expect(screen.getByText("No value")).toBeInTheDocument();
  });
});

describe("V4 CHT-02 series by position", () => {
  it("V4 CHT-02 [lint] series 1 to 3 get brand, muted, chart-3 with solid, dashed, dotted and matching markers", () => {
    const { container } = renderWithProviders(
      <ChartContainer
        {...base}
        series={[
          ...series,
          { id: "miss", label: "Cache misses", values: cacheMisses },
        ]}
      />,
    );
    const looks = ["req", "hit", "miss"].map((id) => {
      const g = container.querySelector(`g[data-series="${id}"]`)!;
      return [
        g.getAttribute("data-pattern"),
        g.querySelector("path")!.getAttribute("class"),
      ];
    });
    expect(looks).toEqual([
      ["solid", "fill-none stroke-brand"],
      ["dashed", "fill-none stroke-fg-muted"],
      ["dotted", "fill-none stroke-chart-3"],
    ]);
    expect(
      container.querySelector("g[data-series=req] path"),
    ).not.toHaveAttribute("stroke-dasharray");
    expect(container.querySelector("g[data-series=hit] path")).toHaveAttribute(
      "stroke-dasharray",
      "6 4",
    );
    expect(container.querySelector("g[data-series=miss] path")).toHaveAttribute(
      "stroke-dasharray",
      "1 4",
    );
    expect(
      [...container.querySelectorAll("[data-marker]")]
        .slice(0, 3)
        .map((m) => m.getAttribute("data-marker")),
    ).toEqual(["circle", "square", "triangle"]);
  });
  it("V4 CHT-02 [lint] a fourth series throws in dev", () => {
    expect(() =>
      renderWithProviders(
        <ChartContainer
          {...base}
          series={[
            ...series,
            { id: "c", label: "C", values: cacheMisses },
            { id: "d", label: "D", values: cacheMisses },
          ]}
        />,
      ),
    ).toThrow(/at most 3 series/);
    errors.mockClear();
  });
  it("V4 CHT-02 [unit] bar series 2 fills bg-inset with a 1px border-strong-subtle outline", () => {
    const { container } = renderWithProviders(
      <ChartContainer {...base} variant="bars" />,
    );
    const bar = container.querySelector('rect[data-series="hit"]')!;
    expect(bar.getAttribute("class")).toContain("fill-bg-inset");
    expect(bar.getAttribute("class")).toContain("stroke-border-strong-subtle");
    expect(bar).toHaveAttribute("stroke-width", "1");
  });
});

describe("V5 CHT-03 verdict colors", () => {
  it("V5 CHT-03 [unit] verdict fills appear only on stacked-bars verdict series", () => {
    const scan = (html: string) => /verdict-/.test(html);
    const line = renderWithProviders(<ChartContainer {...base} />);
    expect(scan(line.container.innerHTML)).toBe(false);
    line.unmount();
    const bars = renderWithProviders(
      <ChartContainer {...base} variant="bars" />,
    );
    expect(scan(bars.container.innerHTML)).toBe(false);
    bars.unmount();
    const stacked = renderWithProviders(
      <ChartContainer
        {...base}
        variant="stacked-bars"
        orientation="horizontal"
        categories={ecosystems}
        series={verdicts}
      />,
    );
    const html = stacked.container.innerHTML;
    expect(html).toContain("fill-verdict-allow");
    expect(html).toContain(
      "fill-verdict-quarantine-bg stroke-verdict-quarantine",
    );
    expect(html).toContain("fill-verdict-block");
    expect(html).not.toContain("fill-brand");
  });
  it("V5 CHT-03 [unit] the verdict key spells the fill style beside each swatch", () => {
    renderWithProviders(
      <ChartContainer
        {...base}
        variant="stacked-bars"
        orientation="horizontal"
        categories={ecosystems}
        series={verdicts}
      />,
    );
    expect(screen.getByText("Allowed, solid")).toBeInTheDocument();
    expect(screen.getByText("Quarantined, outlined tint")).toBeInTheDocument();
    expect(screen.getByText("Blocked, solid at the end")).toBeInTheDocument();
  });
  it("V5 CHT-03 [unit] stacked bars share one scale and keep 1px and 2px gaps between segments", () => {
    const { container } = renderWithProviders(
      <ChartContainer
        {...base}
        variant="stacked-bars"
        orientation="horizontal"
        categories={ecosystems}
        series={verdicts}
      />,
    );
    const npm = container
      .querySelectorAll("tbody tr")[0]!
      .querySelectorAll("rect");
    expect(
      [...npm].map((r) => [r.getAttribute("x"), r.getAttribute("width")]),
    ).toEqual([
      ["0", "273.6"],
      ["274.6", "17.3"],
      ["293.9", "8.1"],
    ]);
  });
});

describe("V5b CHT-03 verdict glyph plus text (G-12, D-10)", () => {
  const stackedProps = {
    ...base,
    variant: "stacked-bars" as const,
    categories: ecosystems,
    series: verdicts,
  };
  it("V5b G-12 [unit] horizontal: every key item has a glyph and text; each bar row carries the Blocked glyph and a label naming all three verdicts", () => {
    const { container } = renderWithProviders(
      <ChartContainer {...stackedProps} orientation="horizontal" />,
    );
    const items = [
      ...container.querySelectorAll('[data-slot="chart-key"] > span'),
    ];
    expect(items).toHaveLength(3);
    for (const [i, word] of ["Allowed", "Quarantined", "Blocked"].entries()) {
      expect(items[i]!.querySelector('svg[data-slot="icon"]')).not.toBeNull();
      expect(items[i]).toHaveTextContent(word);
    }
    const rows = container.querySelectorAll("tbody tr");
    for (const row of rows) {
      expect(
        row.querySelector('[data-part="verdict-glyph"] svg[data-slot="icon"]'),
      ).not.toBeNull();
      const label = row
        .querySelector("svg[role=img]")!
        .getAttribute("aria-label")!;
      for (const w of ["Allowed", "Quarantined", "Blocked"])
        expect(label).toContain(w);
    }
  });
  it("V5b G-12 [unit] vertical: the Blocked segment of each category has a glyph and the key carries all three", () => {
    const { container } = renderWithProviders(
      <ChartContainer {...stackedProps} />,
    );
    expect(
      container.querySelectorAll('[data-part="verdict-glyph"]'),
    ).toHaveLength(3);
    expect(
      container.querySelectorAll(
        '[data-slot="chart-key"] svg[data-slot="icon"]',
      ),
    ).toHaveLength(3);
  });
  it("V5b G-12 [unit] no glyph for a category with no blocked versions", () => {
    const { container } = renderWithProviders(
      <ChartContainer
        {...stackedProps}
        orientation="horizontal"
        series={verdicts.map((s) =>
          s.verdict === "blocked" ? { ...s, values: [0, 0, 0] } : s,
        )}
      />,
    );
    expect(container.querySelector('[data-part="verdict-glyph"]')).toBeNull();
  });
});

describe("V6 CHT-04 gridlines", () => {
  it.each([
    [7, 4],
    [240, 4],
    [1e6, 4],
  ])(
    "V6 CHT-04 [unit] range 0 to %s draws at most 4 gridlines plus the baseline",
    (max) => {
      const axis = niceAxis(max, 4);
      expect(axis.ticks.length - 1).toBeLessThanOrEqual(4);
      expect(axis.ticks[0]).toBe(0);
      expect(axis.top).toBeGreaterThanOrEqual(max);
      const { container } = renderWithProviders(
        <ChartContainer
          {...base}
          series={[{ id: "r", label: "R", values: [0, max, 1, 2, 3, 4, 5] }]}
        />,
      );
      expect(parts(container, "gridline").length).toBeLessThanOrEqual(4);
      expect(parts(container, "baseline")).toHaveLength(1);
    },
  );
  it("V6 CHT-04 [unit] the 240 range is 60, 120, 180, 240", () => {
    expect(niceAxis(188, 4).ticks).toEqual([0, 60, 120, 180, 240]);
  });
  it("V6 CHT-04 [unit] gridlines are 1px border-default and the baseline border-strong, labels are tabular muted", () => {
    const { container } = renderWithProviders(<ChartContainer {...base} />);
    const grid = parts(container, "gridline")[0]!;
    expect(grid).toHaveClass("stroke-border-default");
    expect(grid).toHaveAttribute("stroke-width", "1");
    expect(parts(container, "baseline")[0]).toHaveClass("stroke-border-strong");
    const tick = container.querySelector("svg text")!;
    expect(tick).toHaveClass("fill-fg-muted", "text-mono-small");
  });
});

describe("V7 CHT-05 bars start at zero", () => {
  it("V7 CHT-05 [unit] the bar domain starts at 0 and yDomain is ignored", () => {
    const props = { ...base, variant: "bars" as const };
    const { container } = renderWithProviders(
      <ChartContainer
        {...props}
        {...({ yDomain: [140000, 200000] } as object)}
      />,
    );
    const ticks = [...container.querySelectorAll("svg text")].map(
      (t) => t.textContent,
    );
    expect(ticks).toContain("0");
    for (const bar of container.querySelectorAll('rect[data-part="bar"]')) {
      expect(Number(bar.getAttribute("height"))).toBeGreaterThan(0);
    }
    const tallest = Math.max(
      ...[...container.querySelectorAll('rect[data-series="req"]')].map((r) =>
        Number(r.getAttribute("height")),
      ),
    );
    // The 188k bar fills most of the plot when the axis starts at 0 (a 140k baseline would make it fill all).
    expect(tallest).toBeLessThan(160);
    expect(tallest).toBeGreaterThan(100);
  });
  it("V7 CHT-05 [unit] a line honours yDomain", () => {
    const { container } = renderWithProviders(
      <ChartContainer {...base} yDomain={[100000, 200000]} />,
    );
    const ticks = [...container.querySelectorAll("svg text")].map(
      (t) => t.textContent,
    );
    expect(ticks).toContain("100K");
    expect(ticks).not.toContain("0");
  });
});

describe("V8 CHT-06, CHT-07 keyboard and legend", () => {
  it("V8 CHT-06 [keyboard] Tab reaches the plot, arrows move the cursor, Home, End, Escape work", async () => {
    const { user, container } = renderWithProviders(
      <ChartContainer {...base} />,
    );
    const p = plot(container);
    // Tab past the legend to the plot: keyboard focus shows the readout at the latest point.
    for (let i = 0; i < 8 && document.activeElement !== p; i++) {
      await user.tab();
    }
    expect(p).toHaveFocus();
    await user.keyboard("{ArrowLeft}");
    expect(readout(container)).toHaveTextContent("Sep 28, 2026 (UTC)");
    expect(readout(container)).toHaveTextContent("153,000");
    await user.keyboard("{Home}");
    expect(readout(container)).toHaveTextContent("Sep 23, 2026 (UTC)");
    await user.keyboard("{ArrowRight}{ArrowRight}");
    expect(readout(container)).toHaveTextContent("Sep 25, 2026 (UTC)");
    expect(readout(container)).toHaveTextContent("149,000");
    await user.keyboard("{End}");
    expect(readout(container)).toHaveTextContent("Sep 29, 2026 (UTC)");
    await user.keyboard("{ArrowRight}");
    expect(readout(container)).toHaveTextContent("Sep 29, 2026 (UTC)");
    await user.keyboard("{Escape}");
    expect(readout(container)).toBeNull();
    expect(p).toHaveFocus();
  });
  it("V8 CHT-06 [keyboard] each key press announces the readout politely", async () => {
    const announce = vi.fn<Announce>();
    const { user, container } = renderWithProviders(
      <I18nProvider>
        <AnnounceContext.Provider value={announce}>
          <ChartContainer {...base} />
        </AnnounceContext.Provider>
      </I18nProvider>,
      { providers: false },
    );
    act(() => plot(container).focus());
    await user.keyboard("{Home}{ArrowRight}");
    expect(announce).toHaveBeenCalledTimes(2);
    expect(announce).toHaveBeenLastCalledWith(
      "Sep 24, 2026 (UTC): Requests 156,000, Cache hits 147,000",
      expect.objectContaining({ politeness: "polite" }),
    );
  });
  it("V8 CHT-06 [unit] hovering moves the cursor to the nearest point and leaving clears it", () => {
    const { container } = renderWithProviders(<ChartContainer {...base} />);
    const p = plot(container);
    // jsdom has no layout: the plot's client rect is at 0, so clientX is the plot x. Points sit at 52 + i * 69.33.
    act(() => {
      p.dispatchEvent(
        new MouseEvent("pointermove", {
          bubbles: true,
          clientX: 330,
          clientY: 60,
        }),
      );
    });
    expect(readout(container)).toHaveTextContent("Sep 27, 2026 (UTC)");
    expect(container.querySelector('[data-part="crosshair"]')).not.toBeNull();
    fireEvent.pointerLeave(p);
    expect(readout(container)).toBeNull();
  });
  it("V8 CHT-06 [unit] the readout is aria-hidden: the table and the announcement are the routes", () => {
    const { container } = renderWithProviders(<ChartContainer {...base} />);
    act(() => plot(container).focus());
    fireEvent.keyDown(plot(container), { key: "Home" });
    expect(readout(container)).toHaveAttribute("aria-hidden", "true");
  });
  it("V8 CHT-07 [keyboard] legend toggles are buttons with aria-pressed and hiding removes the series", async () => {
    const { user, container } = renderWithProviders(
      <ChartContainer {...base} />,
    );
    const items = screen.getAllByRole("button", { name: /^Show / });
    expect(items).toHaveLength(2);
    for (const item of items)
      expect(item).toHaveAttribute("aria-pressed", "true");
    items[0]!.focus();
    await user.keyboard(" ");
    expect(items[0]).toHaveAttribute("aria-pressed", "false");
    expect(items[0]).toHaveClass("line-through");
    expect(container.querySelector('g[data-series="req"]')).toBeNull();
    expect(container.querySelector('g[data-series="hit"]')).not.toBeNull();
    await user.keyboard("{Enter}");
    expect(container.querySelector('g[data-series="req"]')).not.toBeNull();
  });
  it("V8 CHT-07 [unit] the legend shows the stroke pattern glyph for each series", () => {
    const { container } = renderWithProviders(<ChartContainer {...base} />);
    expect(
      [...container.querySelectorAll('[data-slot="chart-legend-item"] i')].map(
        (i) => i.getAttribute("data-pattern"),
      ),
    ).toEqual(["solid", "dashed"]);
  });
  it("V8 CHT-07 [unit] the end of each line is labelled directly", () => {
    const { container } = renderWithProviders(<ChartContainer {...base} />);
    const labels = [
      ...container.querySelectorAll('[data-part="end-label"]'),
    ].map((t) => t.textContent);
    expect(labels).toEqual(["Requests", "Cache hits"]);
  });
});

describe("V9 CHT-08 plot label", () => {
  it("V9 CHT-08 [axe] the plot is a focusable img with a generated label describing range, min, max and latest", async () => {
    const { container } = renderWithProviders(<ChartContainer {...base} />);
    const p = screen.getByRole("img", {
      name: /Requests: minimum 142,000, maximum 188,000, latest 179,000/,
    });
    expect(p).toBe(plot(container));
    expect(p).toHaveAttribute("tabindex", "0");
    expect(p).toHaveAttribute(
      "aria-label",
      expect.stringContaining(
        "Cache hits: minimum 133,000, maximum 178,000, latest 169,000",
      ),
    );
    expect(p).toHaveAttribute(
      "aria-label",
      expect.stringContaining(base.caption),
    );
    const caption = container.querySelector('[data-slot="chart-caption"]')!;
    expect(p).toHaveAttribute("aria-describedby", caption.id);
    expect(caption).toHaveTextContent(base.caption);
    expect(container.querySelector("svg")).toHaveAttribute(
      "aria-hidden",
      "true",
    );
    expect(await axe(container)).toHaveNoViolations();
  });
  it("V9 CHT-08 [unit] aria-label overrides the generated summary", () => {
    renderWithProviders(
      <ChartContainer {...base} aria-label="Custom summary" />,
    );
    expect(
      screen.getByRole("img", { name: "Custom summary" }),
    ).toBeInTheDocument();
  });
  it("V9 CHT-08 [axe] every variant passes axe", async () => {
    for (const variant of ["area", "bars", "stacked-bars"] as const) {
      const props =
        variant === "stacked-bars"
          ? { variant, categories: ecosystems, series: verdicts }
          : { variant };
      const { container, unmount } = renderWithProviders(
        <ChartContainer {...base} {...(props as object)} defaultTableOpen />,
      );
      expect(await axe(container)).toHaveNoViolations();
      unmount();
    }
  });
});

describe("V10 CC-43 status rows keep the plot box", () => {
  const height = (c: HTMLElement) =>
    c.querySelector<HTMLElement>('[data-slot="chart-plot-box"]')!.style
      .minHeight;
  it("V10 CC-43 [unit] ready, loading, empty and error boxes are 208px min", () => {
    const ready = renderWithProviders(<ChartContainer {...base} />);
    expect(height(ready.container)).toBe("208px");
    ready.unmount();
    const loading = renderWithProviders(
      <ChartContainer {...base} status="loading" />,
    );
    expect(height(loading.container)).toBe("208px");
    expect(root(loading.container)).toHaveAttribute("aria-busy", "true");
    expect(root(loading.container)).toHaveAttribute("data-loading");
    expect(
      loading.container.querySelector('[data-slot="chart-skeleton"]'),
    ).toHaveStyle({ "--x-skeleton-h": "208px" });
    expect(plot(loading.container)).toBeNull();
    loading.unmount();
    const empty = renderWithProviders(
      <ChartContainer
        {...base}
        categories={[]}
        series={[{ id: "r", label: "R", values: [] }]}
      />,
    );
    expect(height(empty.container)).toBe("208px");
    expect(screen.getByText("No data in this period")).toBeInTheDocument();
    empty.unmount();
    const err = renderWithProviders(
      <ChartContainer
        {...base}
        status="error"
        error={{ message: "Could not load usage.", onRetry: () => {} }}
      />,
    );
    expect(height(err.container)).toBe("208px");
    expect(plot(err.container)).toBeNull();
  });
  it("V10 CC-43 [unit] the empty slot replaces the empty state", () => {
    renderWithProviders(
      <ChartContainer
        {...base}
        categories={[]}
        series={[]}
        empty={<p>Pick a range</p>}
      />,
    );
    expect(screen.getByText("Pick a range")).toBeInTheDocument();
    expect(screen.queryByText("No data in this period")).toBeNull();
  });
  it("V10 CC-43 [unit] the error row has Retry and calls onRetry", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <ChartContainer
        {...base}
        status="error"
        error={{ message: "Could not load usage.", onRetry }}
      />,
    );
    expect(screen.getByText("Could not load usage.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
  it("V10 CC-36 [unit] every word and accessible name comes from the catalog", async () => {
    const fixtures = [
      base.title,
      base.caption,
      "Requests",
      "Cache hits",
      "Allowed",
      "Quarantined",
      "Blocked",
      "Could not load usage.",
      ...days.map((d) => d.label),
      ...ecosystems.map((e) => e.label),
      // Series summaries and the point readout carry fixture labels and Intl numbers.
      /^Requests: minimum |, latest \d/,
      /^Requests and cache hits, last 7 days/,
      /, 2026 \(UTC\)$/,
      // Drawn by the inline alert component.
      "Error:",
    ];
    const first = renderWithProviders(
      <ChartContainer {...base} defaultTableOpen />,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(untranslatedText(first.container, { allow: fixtures })).toEqual([]);
    first.unmount();
    const stacked = renderWithProviders(
      <ChartContainer
        {...base}
        variant="stacked-bars"
        categories={ecosystems}
        series={verdicts}
        defaultTableOpen
      />,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(untranslatedText(stacked.container, { allow: fixtures })).toEqual(
      [],
    );
    stacked.unmount();
    const empty = renderWithProviders(
      <ChartContainer
        {...base}
        series={[{ id: "r", label: "Requests", values: [] }]}
      />,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(untranslatedText(empty.container, { allow: fixtures })).toEqual([]);
    empty.unmount();
    const failed = renderWithProviders(
      <ChartContainer
        {...base}
        status="error"
        error={{ message: "Could not load usage.", onRetry: () => {} }}
      />,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("button");
    expect(untranslatedText(failed.container, { allow: fixtures })).toEqual([]);
  });
  it("V10 CC-43 [unit] compact density draws a 168px plot", () => {
    const { container } = renderWithProviders(<ChartContainer {...base} />, {
      density: "compact",
    });
    expect(container.querySelector('[data-slot="chart-plot-box"]')).toHaveStyle(
      { minHeight: "168px" },
    );
  });
});

describe("V11 CHT-09 Sparkline", () => {
  it("V11 CHT-09 [unit] a 24px img with a label of min, max and latest, no axes and no tooltip", () => {
    const { container } = renderWithProviders(
      <Sparkline values={[8100, 12000, 9000, 24000, 21400]} />,
    );
    const svg = screen.getByRole("img", {
      name: "Trend, minimum 8,100, maximum 24,000, latest 21,400",
    });
    expect(svg).toHaveAttribute("height", "24");
    expect(svg).toHaveAttribute("data-slot", "sparkline");
    expect(container.querySelector("text, line")).toBeNull();
    expect(svg).not.toHaveAttribute("tabindex");
    expect(svg.querySelector("title")).toBeNull();
    const dot = svg.querySelector("circle")!;
    expect(dot).toHaveAttribute("r", "1.5");
    const line = svg.querySelectorAll("path")[1]!;
    expect(line).toHaveAttribute("stroke-width", "1.5");
    expect(svg.querySelector("path")).toHaveAttribute("fill-opacity", "0.12");
  });
  it("V11 CHT-09 [unit] the sparkline geometry is the specimen's: 2px insets, min at 21 and max at 3", () => {
    const { container } = renderWithProviders(
      <Sparkline values={[1.02, 1.08, 1.05, 1.13, 1.19, 1.12, 1.2]} />,
    );
    const d = container.querySelectorAll("path")[1]!.getAttribute("d");
    expect(d).toBe("M2,21L17.3,15L32.7,18L48,10L63.3,4L78.7,11L94,3");
  });
  it("V11 CHT-09 [unit] aria-label, formatValue, messages and ref pass through", () => {
    const ref = createRef<SVGSVGElement>();
    renderWithProviders(
      <Sparkline
        ref={ref}
        values={[1, 2, 3]}
        formatValue={(n) => `${n}!`}
        messages={{
          sparklineLabel: ({ min, max, latest }) => `${min}/${max}/${latest}`,
        }}
        className="x"
      />,
    );
    expect(ref.current).toHaveAttribute("aria-label", "1!/3!/3!");
    expect(ref.current).toHaveClass("x", "block");
  });
  it("V11 CHT-09 [axe] passes axe", async () => {
    const { container } = renderWithProviders(<Sparkline values={[1, 2, 3]} />);
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("V12 CHT-10, CHT-12 no animation and compact sparkline", () => {
  it("V12 CHT-10 [unit] no draw-in animation class on series or plot", () => {
    const { container } = renderWithProviders(<ChartContainer {...base} />);
    expect(container.querySelector('[class*="animate"]')).toBeNull();
    expect(
      container.querySelector("svg path")?.getAttribute("style"),
    ).toBeNull();
  });
  it("V12 CHT-12 [unit] a sparkline in a compact table cell warns in dev", () => {
    renderWithProviders(
      <div data-density="compact">
        <table>
          <tbody>
            <tr>
              <td>
                <Sparkline values={[1, 2, 3]} />
              </td>
            </tr>
          </tbody>
        </table>
      </div>,
    );
    expect(warns).toHaveBeenCalledWith(expect.stringContaining("CHT-12"));
  });
  it("V12 CHT-12 [unit] a sparkline in a comfortable cell or a compact tile does not warn", () => {
    renderWithProviders(
      <>
        <table>
          <tbody>
            <tr>
              <td>
                <Sparkline values={[1, 2, 3]} />
              </td>
            </tr>
          </tbody>
        </table>
        <div data-density="compact">
          <Sparkline values={[1, 2, 3]} />
        </div>
      </>,
    );
    expect(warns).not.toHaveBeenCalled();
  });
});

describe("Bars and partial", () => {
  it("draws grouped vertical bars, and horizontal bars with category labels on the left", () => {
    const v = renderWithProviders(<ChartContainer {...base} variant="bars" />);
    expect(v.container.querySelectorAll('rect[data-part="bar"]')).toHaveLength(
      14,
    );
    v.unmount();
    const h = renderWithProviders(
      <ChartContainer
        {...base}
        variant="bars"
        orientation="horizontal"
        categories={ecosystems}
        series={[{ id: "r", label: "Versions", values: [1000, 667, 520] }]}
      />,
    );
    const label = [...h.container.querySelectorAll("svg text")].find(
      (t) => t.textContent === "Docker",
    )!;
    expect(label).toHaveAttribute("text-anchor", "end");
    expect(h.container.querySelectorAll('rect[data-part="bar"]')).toHaveLength(
      3,
    );
  });
  it("a vertical stacked chart stacks the visible series", () => {
    const { container } = renderWithProviders(
      <ChartContainer
        {...base}
        variant="stacked-bars"
        categories={ecosystems}
        series={verdicts}
      />,
    );
    expect(
      container.querySelectorAll('rect[data-verdict="allowed"]'),
    ).toHaveLength(3);
    expect(screen.getByText("Blocked, solid at the end")).toBeInTheDocument();
  });
  it("a partial last day dashes the final segment and adds a note", () => {
    const cats = days.map((d, i) =>
      i === days.length - 1 ? { ...d, partial: true } : d,
    );
    const { container } = renderWithProviders(
      <ChartContainer {...base} categories={cats} />,
    );
    expect(container.querySelector('[data-part="partial"]')).not.toBeNull();
    expect(
      container.querySelector('[data-slot="chart-caption"]'),
    ).toHaveTextContent("The latest day is incomplete.");
  });
  it("uncontrolled parity: a stateful wrapper drives the controlled form", async () => {
    function Wrapper() {
      const [hidden, setHidden] = useState<readonly string[]>([]);
      return (
        <ChartContainer
          {...base}
          hiddenSeries={hidden}
          onHiddenSeriesChange={setHidden}
        />
      );
    }
    const { user, container } = renderWithProviders(<Wrapper />);
    await user.click(screen.getByRole("button", { name: "Show Requests" }));
    expect(container.querySelector('g[data-series="req"]')).toBeNull();
  });
});

describe("V13 CHT-02 no raw color", () => {
  it("V13 CHT-02 [lint] the component sources use tokens only: no hex, rgb, hsl or palette class", async () => {
    const { readdirSync, readFileSync } = await import("node:fs");
    const { join } = await import("node:path");
    const dir = __dirname;
    const files = readdirSync(dir).filter(
      (f) => /\.(tsx?|css)$/.test(f) && !/\.(test|states|data)\./.test(f),
    );
    expect(files.length).toBeGreaterThan(5);
    for (const f of files) {
      const text = readFileSync(join(dir, f), "utf8");
      expect(text, f).not.toMatch(
        /#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(|oklch\(/,
      );
      expect(text, f).not.toMatch(
        /\b(?:fill|stroke|bg|text)-(?:red|green|blue|gray|slate|teal|purple)-\d/,
      );
    }
  });
});
