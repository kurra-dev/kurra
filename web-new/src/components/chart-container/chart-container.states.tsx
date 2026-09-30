import { useLayoutEffect, useRef, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { ChartContainer, Sparkline } from "./index";
import {
  allowed,
  blocked,
  cacheHits,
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
const lineProps = {
  variant: "area" as const,
  level: 4 as const,
  title: "Requests and cache hits, last 7 days",
  caption: "Thousands of requests per day, UTC. 240k is the top gridline.",
  unit: "requests",
  categories: days,
  series: lineSeries,
  formatTick: thousands,
  defaultTableOpen: false,
};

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
    const plot = ref.current?.querySelector<HTMLElement>('[data-slot="chart-plot"]');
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

const WIDTHS = [360, 840, 1280];
const MASK = ["svg.lucide"];

export const states = defineStates([
  {
    id: "default",
    label: "default",
    widths: WIDTHS,
    interaction: "focus-visible",
    mask: MASK,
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
    render: () => (
      <Panel>
        <ChartContainer
          variant="stacked-bars"
          orientation="horizontal"
          level={4}
          title="Verdicts by ecosystem, last 7 days"
          caption="Full width is 1,000 requests. The table columns hold the exact counts."
          unit="versions"
          categories={ecosystems}
          messages={{ categoryHeader: "Ecosystem" }}
          defaultTableOpen={false}
          series={[
            { id: "a", label: "Allowed", verdict: "allowed", values: allowed },
            { id: "q", label: "Quarantined", verdict: "quarantined", values: quarantined },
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
    render: () => <Sparkline values={[1.02, 1.08, 1.05, 1.13, 1.19, 1.12, 1.2]} />,
  },
  {
    id: "loading",
    label: "loading",
    widths: WIDTHS,
    mask: MASK,
    render: () => <ChartContainer {...lineProps} status="loading" />,
  },
  {
    id: "empty",
    label: "empty",
    widths: WIDTHS,
    mask: MASK,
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
