import { scaleBand, scaleLinear, scalePoint } from "d3-scale";
import { area as d3area, line as d3line } from "d3-shape";

export type Density = "comfortable" | "compact";

export const PLOT_MAX_WIDTH = 480;
export const LEFT = 52;
export const RIGHT = 12;
export const TOP = 12;
const BOTTOM = 44;
const LABEL_CHAR = 7.2;
const LABEL_GAP = 14;

export const plotHeight = (density: Density) =>
  density === "compact" ? 168 : 208;
export const strokeWidth = (density: Density) =>
  density === "compact" ? 1.5 : 2;
export const markerRadius = (density: Density) =>
  density === "compact" ? 3 : 4;

const round1 = (n: number) => Math.round(n * 10) / 10;

const STEPS = [1, 2, 3, 4, 6, 8];

/** Step and top of a zero-based axis: at most `maxLines` gridlines above the baseline. */
export function niceAxis(max: number, maxLines: number) {
  if (!(max > 0)) return { step: 1, top: 1, ticks: [0, 1] };
  const exp = Math.floor(Math.log10(max / maxLines));
  let step = 0;
  for (let e = exp; step === 0 && e <= exp + 2; e++) {
    for (const m of STEPS) {
      const s = m * 10 ** e;
      if (s * maxLines >= max - 1e-9) {
        step = s;
        break;
      }
    }
  }
  const n = Math.min(maxLines, Math.ceil(max / step - 1e-9));
  const ticks = Array.from({ length: n + 1 }, (_, i) =>
    Number((i * step).toPrecision(12)),
  );
  return { step, top: ticks[ticks.length - 1] ?? step, ticks };
}

/** Domain and ticks for a value axis; a custom `yDomain` is honoured for lines and areas. */
export function valueAxis(
  values: readonly number[],
  opts: { zero: boolean; maxLines: number; domain?: readonly [number, number] },
) {
  if (opts.domain) {
    const [lo, hi] = opts.domain;
    const s = scaleLinear().domain([lo, hi]).nice(opts.maxLines);
    const raw = s.ticks(opts.maxLines);
    const ticks = raw.slice(0, opts.maxLines + 1);
    return { domain: s.domain() as [number, number], ticks };
  }
  const max = Math.max(0, ...values);
  const { top, ticks } = niceAxis(max, opts.maxLines);
  return { domain: [0, top] as [number, number], ticks };
}

/** Category labels to draw: every label when they fit, else a stride, and at most 4 when narrow. */
export function labelIndexes(
  labels: readonly string[],
  width: number,
  narrow: boolean,
) {
  const n = labels.length;
  const longest = Math.max(1, ...labels.map((l) => l.length));
  const fit = Math.max(
    1,
    Math.floor(width / (longest * LABEL_CHAR + LABEL_GAP)),
  );
  const cap = narrow ? Math.min(fit, 4) : fit;
  const stride = Math.max(1, Math.ceil(n / cap));
  return Array.from({ length: n }, (_, i) => i).filter((i) => i % stride === 0);
}

export type Frame = {
  width: number;
  height: number;
  left: number;
  right: number;
  top: number;
  base: number;
  inner: number;
};

export function frameFor(width: number, density: Density, left = LEFT): Frame {
  const height = plotHeight(density);
  return {
    width,
    height,
    left,
    right: width - RIGHT,
    top: TOP,
    base: height - BOTTOM,
    inner: Math.max(1, width - RIGHT - left),
  };
}

/** Left margin for horizontal bars: the longest category label, at most 40 percent of the plot. */
export function labelMargin(labels: readonly string[], width: number) {
  const longest = Math.max(1, ...labels.map((l) => l.length));
  return Math.min(
    Math.round(longest * LABEL_CHAR) + 16,
    Math.round(width * 0.4),
  );
}

export function linePath(points: readonly ([number, number] | null)[]) {
  return (
    d3line()
      .defined((p) => p !== null)
      .digits(1)(points as [number, number][]) ?? ""
  );
}

export function areaPath(
  points: readonly ([number, number] | null)[],
  base: number,
) {
  return (
    d3area<[number, number] | null>()
      .defined((p) => p !== null)
      .x((p) => (p as [number, number])[0])
      .y0(base)
      .y1((p) => (p as [number, number])[1])
      .digits(1)(points as ([number, number] | null)[]) ?? ""
  );
}

export function pointScale(count: number, frame: Frame) {
  return scalePoint<number>()
    .domain(Array.from({ length: count }, (_, i) => i))
    .range([frame.left, frame.right]);
}

export function bandScale(count: number, range: readonly [number, number]) {
  return scaleBand<number>()
    .domain(Array.from({ length: count }, (_, i) => i))
    .range([range[0], range[1]])
    .paddingInner(0.3)
    .paddingOuter(0.15);
}

export const linear = (
  domain: readonly [number, number],
  range: readonly [number, number],
) => scaleLinear().domain([domain[0], domain[1]]).range([range[0], range[1]]);

export { round1 };
