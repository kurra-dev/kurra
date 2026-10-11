import type { ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import {
  StickyRegion,
  StickyScope,
  planStickyStack,
  type StickyKind,
  type StickyMeasure,
} from "./index";

// The gallery pages (top bar, toolbar, column header, search field, chip) are owned by other
// components; they are re-drawn here with utilities as scaffolding only.
const chip =
  "inline-flex h-5 items-center gap-1 whitespace-nowrap rounded-control border border-border-default bg-bg-surface px-[6px] text-fg-muted [font:400_12px/16px_var(--font-sans)]";
const bar = "flex items-center gap-3 px-3";
// The specimen paints the edge (and for two of the three the shadow) at scroll 0; a real region shows
// them only while stuck (STK-07), so the rest state is drawn through className here.
const rest = "border-b-border-default";
const field =
  "box-border min-h-control w-full rounded-control border border-border-strong bg-bg-surface px-pad text-input text-fg-default placeholder:text-fg-subtle";

const versions = Array.from(
  { length: 22 },
  (_, i) => `lodash-es 4.17.${i + 8}`,
);
const noBudgetWidths = [360, 840, 1280];

function Row({ name }: { name: string }) {
  return (
    <div
      className={`${bar} h-9 border-b border-border-default text-mono text-fg-default`}
    >
      <span>{name}</span>
      <span className="text-fg-muted">no advisories</span>
    </div>
  );
}

function Live() {
  return (
    <StickyScope
      className="relative min-w-0 overflow-auto rounded-panel border border-border-default bg-bg-surface"
      style={{ height: 300 }}
      tabIndex={0}
      aria-label="Scrollable specimen"
    >
      <StickyRegion
        kind="top-bar"
        className={`${bar} ${rest} h-12 shadow-sticky text-body-strong text-fg-default`}
      >
        kurra <span className={chip}>platform-team</span>
      </StickyRegion>
      <StickyRegion kind="toolbar" className={`${bar} ${rest} h-12`}>
        <input
          className={field}
          style={{ maxWidth: 240 }}
          placeholder="Search versions"
          aria-label="Search versions"
        />
      </StickyRegion>
      <StickyRegion
        kind="column-header"
        surface="subtle"
        className={`${bar} ${rest} h-9 shadow-sticky text-fg-muted [font:600_12px/16px_var(--font-sans)]`}
      >
        <span style={{ width: 96 }}>Version</span>
        <span>Reason</span>
      </StickyRegion>
      {versions.map((v) => (
        <Row key={v} name={v} />
      ))}
    </StickyScope>
  );
}

type Piece = { kind: StickyKind; title: string; height: number };

function Meter({ layout, pieces }: { layout: number; pieces: Piece[] }) {
  const regions: StickyMeasure[] = pieces.map((p) => ({
    kind: p.kind,
    height: p.height,
  }));
  const plan = planStickyStack({
    layoutHeight: layout,
    visualHeight: layout,
    regions,
    editableFocused: false,
  });
  const pct = ((plan.used / layout) * 100).toFixed(1);
  return (
    <div className="grid w-full gap-1">
      <p className="m-0 text-small text-fg-muted">
        {`${layout}px tall, cap ${plan.budget}px, sticky ${plan.used}px = ${pct}% within the cap`}
      </p>
      <div className="relative flex h-8 overflow-hidden rounded-control border border-border-default bg-bg-subtle">
        {pieces.map((p, i) => (
          <span
            key={p.title}
            title={p.title}
            className={`grid h-full place-items-center overflow-hidden whitespace-nowrap border-r border-border-strong text-fg-default [font:500_11px/16px_var(--font-mono)] ${i % 2 === 1 ? "bg-bg-inset" : "bg-bg-surface"}`}
            style={{ width: `${((p.height / layout) * 100).toFixed(2)}%` }}
          >
            {p.title}
          </span>
        ))}
        <span
          className="absolute top-0 bottom-0 block w-0 border-0 border-l-2 border-dashed border-brand"
          style={{ left: "40%" }}
        />
      </div>
    </div>
  );
}

const meter = (layout: number, pieces: Piece[]): (() => ReactNode) => {
  return () => <Meter layout={layout} pieces={pieces} />;
};

export const states = defineStates([
  {
    id: "live",
    label:
      "live: scroll the box. Top bar, toolbar and column header stay (132px). Short stages release toolbar and header.",
    render: () => <Live />,
    widths: noBudgetWidths,
  },
  {
    id: "budget-900",
    label: "budget at 900px tall",
    render: meter(900, [
      { kind: "top-bar", title: "top bar", height: 48 },
      { kind: "toolbar", title: "toolbar", height: 48 },
      { kind: "column-header", title: "col header", height: 36 },
      { kind: "condensed-header", title: "condensed hdr", height: 48 },
    ]),
    widths: noBudgetWidths,
  },
  {
    id: "budget-600",
    label: "budget at 600px tall (compact height)",
    render: meter(600, [
      { kind: "top-bar", title: "top bar", height: 48 },
      { kind: "column-header", title: "col header", height: 36 },
      { kind: "bottom-bar", title: "bottom bar", height: 56 },
    ]),
    widths: noBudgetWidths,
  },
  {
    id: "landscape-390",
    label: "phone landscape 390px tall",
    render: meter(390, [
      { kind: "top-bar", title: "top bar", height: 48 },
      { kind: "bottom-bar", title: "bulk bar", height: 56 },
    ]),
    widths: noBudgetWidths,
  },
]);
