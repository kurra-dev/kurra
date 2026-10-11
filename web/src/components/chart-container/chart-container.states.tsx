import { useLayoutEffect, useRef, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { StatStrip, StatTile } from "@/components/stat-tile";

import { ChartContainer, Sparkline } from "./index";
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

// The specimen draws each chart inside a panel (`.x-data2-panel`); the panel is scaffolding and not part of the component.
function Panel({ children }: { children: ReactNode }) {
  return (
    <div className="w-full min-w-0 rounded-panel border border-solid border-border-default bg-bg-surface p-4">
      {children}
    </div>
  );
}

const thousands = (v: number) => String(v / 1000);
const lineSeries = [
  { id: "req", label: "Requests", values: requests },
  { id: "hit", label: "Cache hits", values: cacheHits },
];
const plainProps = {
  variant: "area" as const,
  level: 4 as const,
  title: "Requests and cache hits, last 7 days",
  caption: "Thousands of requests per day, UTC. 240k is the top gridline.",
  unit: "requests",
  categories: days,
  series: lineSeries,
  formatTick: thousands,
};
const lineProps = { ...plainProps, defaultTableOpen: false };

// Scaffolding: the specimen forces a focus ring on the second legend item; here it is real keyboard focus.
function FocusLegend({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    ref.current
      ?.querySelectorAll('[data-slot="chart-legend-item"]')[1]
      ?.setAttribute("data-visual-target", "");
  });
  return (
    <div ref={ref} className="w-full">
      {children}
    </div>
  );
}

// Scaffolding: the specimen forces the hover with a class; a real pointermove lands on the Sep 27 point.
function HoverPoint({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const plot = ref.current?.querySelector<HTMLElement>(
      '[data-slot="chart-plot"]',
    );
    if (!plot) return;
    const rect = plot.getBoundingClientRect();
    plot.dispatchEvent(
      new PointerEvent("pointermove", {
        bubbles: true,
        clientX: rect.left + 52 + ((rect.width - 64) * 4) / 6,
        clientY: rect.top + 60,
        pointerType: "mouse",
      }),
    );
  }, []);
  return (
    <div ref={ref} className="w-full">
      {children}
    </div>
  );
}

const TOGGLE_DEFECT = {
  reason:
    "The specimen draws 'View as table' as a hand-made summary.k-btn without the toggle-button glyph slot (16px plus 8px gap) that the real toggle-button reserves (contract 1 composes toggle-button).",
  specSelector: ".x-chart-container-tbl summary.k-btn",
};
const SCALED_DEFECT =
  "The specimen scales the whole svg with its viewBox below 480px, so axis text shrinks to about 7px; the real plot keeps 12px text, 3 y ticks and 4 x labels (CHT-04, CHT-11, part 11).";

const WIDTHS = [360, 840, 1280];
const MASK = ["svg.lucide"];

const specimenStates = defineStates([
  {
    id: "default",
    label: "default",
    widths: WIDTHS,
    interaction: "focus-visible",
    mask: MASK,
    knownSpecDefect: {
      pixels: 60987,
      pixelsByCase: {
        light: { 360: 60987, 840: 877, 1280: 877 },
        dark: { 360: 60527, 840: 875, 1280: 859 },
      },
      reason: `${TOGGLE_DEFECT.reason} ${SCALED_DEFECT}`,
      specSelector: TOGGLE_DEFECT.specSelector,
      allowSizeMismatch: true,
    },
    render: () => (
      <Panel>
        <FocusLegend>
          <ChartContainer {...lineProps} />
        </FocusLegend>
      </Panel>
    ),
  },
  {
    id: "hover-a-point",
    label: "hover a point (crosshair, tooltip, all series marked)",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 128796,
      pixelsByCase: {
        light: { 360: 98114, 840: 92398, 1280: 128796 },
        dark: { 360: 103298, 840: 91719, 1280: 127738 },
      },
      reason: `The specimen cell shows only the title, the plot and the tooltip: no legend, caption or 'View as table' (CHT-01, CHT-07). ${TOGGLE_DEFECT.reason} ${SCALED_DEFECT}`,
      specSelector: ".x-chart-container-head, .x-chart-container-tbl",
      allowSizeMismatch: true,
    },
    render: () => (
      <Panel>
        <HoverPoint>
          <ChartContainer {...lineProps} />
        </HoverPoint>
      </Panel>
    ),
  },
  {
    id: "verdict-stacked-bars",
    label: "verdict stacked bars, direct value labels, shared scale",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 19300,
      pixelsByCase: {
        light: { 360: 19300, 840: 3570, 1280: 3570 },
        dark: { 360: 19000, 840: 3480, 1280: 3480 },
      },
      reason:
        "The specimen key and bars carry no glyph; verdict encoding never relies on colour alone (G-12, D-10), so the real key shows the verdict glyph beside each swatch and the bar rows a Blocked glyph after the bar.",
      specSelector: ".x-chart-container-stk-k, .x-chart-container-stack",
      allowSizeMismatch: true,
    },
    render: () => (
      <Panel>
        <ChartContainer
          variant="stacked-bars"
          orientation="horizontal"
          level={4}
          title="Decisions by ecosystem, last 7 days"
          caption="Full width is 1,000 requests. The table columns hold the exact counts."
          unit="versions"
          categories={ecosystems}
          messages={{ categoryHeader: "Ecosystem" }}
          defaultTableOpen={false}
          series={[
            { id: "a", label: "Allowed", verdict: "allowed", values: allowed },
            {
              id: "q",
              label: "Quarantined",
              verdict: "quarantined",
              values: quarantined,
            },
            { id: "b", label: "Blocked", verdict: "blocked", values: blocked },
          ]}
        />
      </Panel>
    ),
  },
  {
    id: "sparkline-24px",
    label: "sparkline 24px",
    widths: WIDTHS,
    render: () => (
      <Sparkline values={[1.02, 1.08, 1.05, 1.13, 1.19, 1.12, 1.2]} />
    ),
  },
  {
    id: "loading",
    label: "loading",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 91774,
      pixelsByCase: {
        light: { 360: 91620, 840: 72088, 1280: 76318 },
        dark: { 360: 91774, 840: 72242, 1280: 76582 },
      },
      reason:
        "The specimen draws only a 160px skeleton; the real loading chart keeps the title, legend, caption and toggle around a plot-height skeleton (208px, G-63, contract part 6).",
      specSelector: ".x-chart-container-skel",
      allowSizeMismatch: true,
    },
    render: () => <ChartContainer {...lineProps} status="loading" />,
  },
  {
    id: "empty",
    label: "empty",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 106352,
      pixelsByCase: {
        light: { 360: 106322, 840: 79145, 1280: 81778 },
        dark: { 360: 106352, 840: 78989, 1280: 81594 },
      },
      reason:
        "The specimen draws only an inline empty state; the real empty chart keeps the title, legend, caption and toggle and the plot box (G-63, contract part 6), and composes empty-state size sm.",
      specSelector: ".x-empty-state.is-inline",
      allowSizeMismatch: true,
    },
    render: () => (
      <ChartContainer
        {...lineProps}
        series={[{ id: "req", label: "Requests", values: [] }]}
        categories={[]}
        messages={{
          emptyLabel: "No usage in this period",
          emptyDescription: "Choose a longer range to see traffic.",
        }}
      />
    ),
  },
]);

// Browser-case states: no specimen cell, so nothing to diff (visual: false).
const verdictSeries = [
  { id: "a", label: "Allowed", verdict: "allowed" as const, values: allowed },
  {
    id: "q",
    label: "Quarantined",
    verdict: "quarantined" as const,
    values: quarantined,
  },
  { id: "b", label: "Blocked", verdict: "blocked" as const, values: blocked },
];
const threeSeries = [
  ...lineSeries,
  { id: "miss", label: "Cache misses", values: cacheMisses },
];
const NO_VISUAL = { visual: false } as const;

const extraStates = defineStates([
  {
    id: "responsive",
    label: "responsive host",
    ...NO_VISUAL,
    render: () => (
      <div data-test-host style={{ width: 720 }}>
        <ChartContainer {...plainProps} level={3} />
      </div>
    ),
  },
  {
    id: "three-series",
    label: "three series",
    ...NO_VISUAL,
    render: () => (
      <ChartContainer {...plainProps} series={threeSeries} variant="line" />
    ),
  },
  {
    id: "bars-vertical",
    label: "bars vertical",
    ...NO_VISUAL,
    render: () => (
      <ChartContainer
        {...plainProps}
        variant="bars"
        series={[
          lineSeries[0]!,
          { id: "miss", label: "Cache misses", values: cacheMisses },
        ]}
      />
    ),
  },
  {
    id: "bars-horizontal",
    label: "bars horizontal",
    ...NO_VISUAL,
    render: () => (
      <ChartContainer
        {...plainProps}
        variant="bars"
        orientation="horizontal"
        title="Versions by ecosystem"
        unit="versions"
        categories={ecosystems}
        series={[{ id: "v", label: "Versions", values: [1000, 667, 520] }]}
        formatTick={undefined}
      />
    ),
  },
  {
    id: "stacked-vertical",
    label: "stacked bars vertical",
    ...NO_VISUAL,
    render: () => (
      <ChartContainer
        variant="stacked-bars"
        title="Decisions by ecosystem"
        caption="Last 30 days, UTC"
        unit="versions"
        categories={ecosystems}
        series={verdictSeries}
      />
    ),
  },
  {
    id: "series-hidden",
    label: "series hidden",
    ...NO_VISUAL,
    render: () => (
      <ChartContainer {...plainProps} defaultHiddenSeries={["hit"]} />
    ),
  },
  {
    id: "partial",
    label: "partial latest day",
    ...NO_VISUAL,
    render: () => (
      <ChartContainer
        {...plainProps}
        categories={days.map((d, i) =>
          i === days.length - 1 ? { ...d, partial: true } : d,
        )}
      />
    ),
  },
  {
    id: "error",
    label: "error",
    ...NO_VISUAL,
    render: () => (
      <ChartContainer
        {...plainProps}
        status="error"
        error={{ message: "Could not load usage.", onRetry: () => {} }}
      />
    ),
  },
  {
    id: "table-open",
    label: "table open",
    ...NO_VISUAL,
    render: () => <ChartContainer {...plainProps} defaultTableOpen />,
  },
  {
    id: "stat-tiles",
    label: "stat tiles with real sparklines",
    ...NO_VISUAL,
    render: () => (
      <StatStrip aria-label="Usage">
        <StatTile
          label="Requests"
          value={1204311}
          variant="sparkline"
          sparkline={
            <Sparkline values={[1.02, 1.08, 1.05, 1.13, 1.19, 1.12, 1.2]} />
          }
        />
        <StatTile
          label="Cache hit rate"
          value={94.1}
          format="percent"
          variant="sparkline"
          sparkline={
            <Sparkline values={[93.1, 93.8, 93.5, 94.4, 94.9, 94.2, 94.1]} />
          }
        />
      </StatStrip>
    ),
  },
]);

export const states = defineStates([...specimenStates, ...extraStates]);
