// Series look by position (CHT-02): color and stroke pattern come from the slot, never from the consumer.
export type SeriesLook = {
  pattern: "solid" | "dashed" | "dotted";
  marker: "circle" | "square" | "triangle";
  stroke: string;
  fill: string;
  key: string;
  label: string;
  dash: string | undefined;
  cap: "round" | "butt";
  bar: string;
};

export const SERIES_LOOKS: readonly SeriesLook[] = [
  {
    pattern: "solid",
    marker: "circle",
    stroke: "stroke-brand",
    fill: "fill-brand",
    key: "border-brand border-solid",
    label: "fill-brand",
    dash: undefined,
    cap: "round",
    bar: "fill-brand",
  },
  {
    pattern: "dashed",
    marker: "square",
    stroke: "stroke-fg-muted",
    fill: "fill-fg-muted",
    key: "border-fg-muted border-dashed",
    label: "fill-fg-muted",
    dash: "6 4",
    cap: "butt",
    bar: "fill-bg-inset stroke-border-strong-subtle",
  },
  {
    pattern: "dotted",
    marker: "triangle",
    stroke: "stroke-chart-3",
    fill: "fill-chart-3",
    key: "border-chart-3 border-dotted",
    label: "fill-chart-3",
    dash: "1 4",
    cap: "round",
    bar: "fill-chart-3",
  },
];

export const MAX_SERIES = SERIES_LOOKS.length;

export type VerdictKind = "allowed" | "quarantined" | "blocked";

// Verdict encoding (CHT-03, open question 7): allowed solid, quarantined outlined tint, blocked solid.
export const VERDICT_LOOKS: Record<VerdictKind, { bar: string }> = {
  allowed: { bar: "fill-verdict-allow" },
  quarantined: {
    bar: "fill-verdict-quarantine-bg stroke-verdict-quarantine stroke-[1.5px]",
  },
  blocked: { bar: "fill-verdict-block" },
};

export const VERDICT_ORDER: readonly VerdictKind[] = [
  "allowed",
  "quarantined",
  "blocked",
];
