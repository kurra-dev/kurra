import type { ReactNode } from "react";

import {
  areaPath,
  bandScale,
  labelIndexes,
  linePath,
  linear,
  markerRadius,
  pointScale,
  round1,
  strokeWidth,
  valueAxis,
  type Density,
  type Frame,
} from "./chart-container.geometry";
import { SERIES_LOOKS, VERDICT_LOOKS } from "./chart-container.series";
import type {
  ChartCategory,
  ChartSeries,
  ChartVerdictSeries,
} from "./chart-container.types";

export type PlotInput = {
  variant: "line" | "area" | "bars" | "stacked-bars";
  orientation: "vertical" | "horizontal";
  categories: readonly ChartCategory[];
  series: readonly (ChartSeries | ChartVerdictSeries)[];
  hidden: readonly string[];
  frame: Frame;
  density: Density;
  narrow: boolean;
  formatTick: (v: number) => string;
  yDomain?: readonly [number, number];
  cursor: number | null;
};

const num = (v: number | null | undefined): v is number =>
  typeof v === "number" && Number.isFinite(v);

export type PlotModel = {
  /** Pixel position of category `i` along the category axis (center). */
  at: (i: number) => number;
  /** Nearest category index to a pixel coordinate along the category axis. */
  indexAt: (px: number) => number;
  /** Where a readout for category `i` anchors: x of the cursor line, y of the band. */
  anchor: (i: number) => { x: number; y: number };
  axis: "x" | "y";
  svg: ReactNode;
  domain: readonly [number, number];
  ticks: readonly number[];
};

function Marker({
  kind,
  cx,
  cy,
  r,
  className,
}: {
  kind: "circle" | "square" | "triangle";
  cx: number;
  cy: number;
  r: number;
  className: string;
}) {
  const common = {
    className: `${className} stroke-bg-surface`,
    strokeWidth: 2,
    "data-marker": kind,
  };
  if (kind === "circle") return <circle cx={cx} cy={cy} r={r} {...common} />;
  if (kind === "square") {
    const s = r * 2 - 1;
    return (
      <rect
        x={round1(cx - s / 2)}
        y={round1(cy - s / 2)}
        width={s}
        height={s}
        {...common}
      />
    );
  }
  const h = r + 0.5;
  return (
    <polygon
      points={`${cx},${round1(cy - h)} ${round1(cx + h)},${round1(cy + h - 1)} ${round1(cx - h)},${round1(cy + h - 1)}`}
      {...common}
    />
  );
}

function Tick({
  x,
  y,
  anchor,
  children,
}: {
  x: number;
  y: number;
  anchor: "start" | "middle" | "end";
  children: ReactNode;
}) {
  return (
    <text
      x={x}
      y={y}
      textAnchor={anchor}
      className="fill-fg-muted text-mono-small"
    >
      {children}
    </text>
  );
}

/** The whole cartesian plot for line, area and vertical or horizontal bars. */
export function buildPlot(p: PlotInput): PlotModel {
  const { frame, categories, density, cursor } = p;
  const n = categories.length;
  const visible = p.series
    .map((s, i) => ({ s, i }))
    .filter(({ s }) => !p.hidden.includes(s.id));
  const isLine = p.variant === "line" || p.variant === "area";
  const horizontal = !isLine && p.orientation === "horizontal";
  const maxLines = p.narrow ? 3 : 4;

  const stackedTotals = categories.map((_, ci) =>
    visible.reduce(
      (sum, { s }) => sum + (num(s.values[ci]) ? s.values[ci]! : 0),
      0,
    ),
  );
  const allValues =
    p.variant === "stacked-bars"
      ? stackedTotals
      : visible.flatMap(({ s }) => s.values.filter(num));
  const { domain, ticks } = valueAxis(allValues, {
    zero: !isLine,
    maxLines,
    ...(isLine && p.yDomain ? { domain: p.yDomain } : {}),
  });

  const labels = categories.map((c) => c.label);
  const labelSet = new Set(
    labelIndexes(labels, horizontal ? frame.height : frame.inner, p.narrow),
  );

  // Line and area.
  if (isLine) {
    const xs = pointScale(n, frame);
    const y = linear(domain, [frame.base, frame.top]);
    const xAt = (i: number) => round1(xs(i) ?? frame.left);
    const sw = strokeWidth(density);
    const r = markerRadius(density);
    const paths = visible.map(({ s, i }) => {
      const look = SERIES_LOOKS[i]!;
      const pts = s.values.map((v, ci): [number, number] | null =>
        num(v) ? [xAt(ci), round1(y(v))] : null,
      );
      const partial = categories[n - 1]?.partial === true && n > 1;
      const solid = partial ? pts.slice(0, n - 1) : pts;
      const tail = partial ? pts.slice(n - 2) : [];
      return { s, i, look, pts, solid, tail };
    });
    const lastPts = paths.map((q) => {
      for (let k = q.pts.length - 1; k >= 0; k--)
        if (q.pts[k]) return q.pts[k]!;
      return null;
    });
    // Direct labels at the line ends: the topmost series above its point, the others below.
    const order = paths
      .map((_q, k) => ({ k, y: lastPts[k]?.[1] ?? Infinity }))
      .sort((a, b) => a.y - b.y);
    const svg = (
      <>
        {ticks.slice(1).map((t) => (
          <line
            key={`g${t}`}
            x1={frame.left}
            x2={frame.right}
            y1={round1(y(t))}
            y2={round1(y(t))}
            data-part="gridline"
            className="stroke-border-default"
            strokeWidth={1}
          />
        ))}
        <line
          x1={frame.left}
          x2={frame.right}
          y1={frame.base}
          y2={frame.base}
          data-part="baseline"
          className="stroke-border-strong"
          strokeWidth={1}
        />
        {ticks.map((t) => (
          <Tick
            key={`t${t}`}
            x={frame.left - 8}
            y={round1(y(t)) + 4}
            anchor="end"
          >
            {p.formatTick(t)}
          </Tick>
        ))}
        {categories.map(
          (c, i) =>
            labelSet.has(i) && (
              <Tick key={c.id} x={xAt(i)} y={frame.base + 18} anchor="middle">
                {c.label}
              </Tick>
            ),
        )}
        {p.variant === "area" && paths[0] && (
          <path
            d={areaPath(paths[0].pts, frame.base)}
            data-part="area"
            className="fill-brand stroke-none"
            fillOpacity={0.12}
          />
        )}
        {paths.map((q) => (
          <g key={q.s.id} data-series={q.s.id} data-pattern={q.look.pattern}>
            <path
              d={linePath(q.solid)}
              data-part="line"
              className={`fill-none ${q.look.stroke}`}
              strokeWidth={sw}
              strokeLinejoin="round"
              strokeLinecap={q.look.cap}
              strokeDasharray={q.look.dash}
            />
            {q.tail.length > 1 && (
              <path
                d={linePath(q.tail)}
                data-part="partial"
                className={`fill-none ${q.look.stroke}`}
                strokeWidth={sw}
                strokeDasharray="2 3"
              />
            )}
          </g>
        ))}
        {paths.map((q, k) => {
          const pt = lastPts[k];
          return (
            pt && (
              <Marker
                key={`e${q.s.id}`}
                kind={q.look.marker}
                cx={pt[0]}
                cy={pt[1]}
                r={r}
                className={q.look.fill}
              />
            )
          );
        })}
        {order.map(({ k }, rank) => {
          const pt = lastPts[k];
          const q = paths[k]!;
          return (
            pt && (
              <text
                key={`l${q.s.id}`}
                x={frame.right - 6}
                y={round1(rank === 0 ? pt[1] - 10 : pt[1] + 20)}
                textAnchor="end"
                data-part="end-label"
                className={`${q.look.label} text-small-strong`}
              >
                {q.s.label}
              </text>
            )
          );
        })}
        {cursor !== null && (
          <>
            <line
              x1={xAt(cursor)}
              x2={xAt(cursor)}
              y1={frame.top}
              y2={frame.base}
              data-part="crosshair"
              className="stroke-fg-subtle"
              strokeWidth={1}
              strokeDasharray="2 2"
            />
            {paths.map((q) => {
              const v = q.s.values[cursor];
              return (
                num(v) && (
                  <Marker
                    key={`c${q.s.id}`}
                    kind={q.look.marker}
                    cx={xAt(cursor)}
                    cy={round1(y(v))}
                    r={r}
                    className={q.look.fill}
                  />
                )
              );
            })}
          </>
        )}
      </>
    );
    const at = xAt;
    return {
      at,
      indexAt: (px) => {
        let best = 0;
        for (let i = 1; i < n; i++)
          if (Math.abs(at(i) - px) < Math.abs(at(best) - px)) best = i;
        return best;
      },
      anchor: (i) => ({ x: at(i), y: frame.top }),
      axis: "x",
      svg,
      domain,
      ticks,
    };
  }

  // Bars: vertical or horizontal, grouped; stacked-bars stack the visible series.
  const stacked = p.variant === "stacked-bars";
  const catRange: [number, number] = horizontal
    ? [frame.top, frame.base]
    : [frame.left, frame.right];
  const band = bandScale(n, catRange);
  const valueRange: [number, number] = horizontal
    ? [frame.left, frame.right]
    : [frame.base, frame.top];
  const value = linear(domain, valueRange);
  const inner = bandScale(Math.max(visible.length, 1), [0, band.bandwidth()])
    .paddingInner(0.1)
    .paddingOuter(0);
  const centerOf = (i: number) =>
    (band(i) ?? catRange[0]) + band.bandwidth() / 2;

  const rects: ReactNode[] = [];
  categories.forEach((c, ci) => {
    let acc = 0;
    visible.forEach(({ s, i }, vi) => {
      const v = s.values[ci];
      if (!num(v)) return;
      const look = SERIES_LOOKS[i]!;
      const cls = stacked
        ? VERDICT_LOOKS[(s as ChartVerdictSeries).verdict].bar
        : look.bar;
      const dashed = c.partial === true;
      const start = stacked ? acc : 0;
      const end = stacked ? acc + v : v;
      acc = end;
      const a = value(start);
      const b = value(end);
      const along = band(ci) ?? 0;
      const off = stacked ? 0 : (inner(vi) ?? 0);
      const thick = stacked ? band.bandwidth() : inner.bandwidth();
      const lo = Math.min(a, b);
      const len = Math.max(Math.abs(b - a), v === 0 ? 0 : 1);
      rects.push(
        <rect
          key={`${c.id}:${s.id}`}
          data-part="bar"
          data-series={s.id}
          {...(stacked
            ? { "data-verdict": (s as ChartVerdictSeries).verdict }
            : {})}
          x={round1(horizontal ? lo : along + off)}
          y={round1(horizontal ? along + off : lo)}
          width={round1(horizontal ? len : thick)}
          height={round1(horizontal ? thick : len)}
          className={cls}
          strokeWidth={stacked ? undefined : 1}
          strokeDasharray={dashed ? "3 2" : undefined}
        />,
      );
    });
  });

  const grid = ticks.map((t) => round1(value(t)));
  const svg = (
    <>
      {horizontal
        ? ticks
            .slice(1)
            .map((t, k) => (
              <line
                key={`g${t}`}
                x1={grid[k + 1]}
                x2={grid[k + 1]}
                y1={frame.top}
                y2={frame.base}
                data-part="gridline"
                className="stroke-border-default"
                strokeWidth={1}
              />
            ))
        : ticks
            .slice(1)
            .map((t, k) => (
              <line
                key={`g${t}`}
                x1={frame.left}
                x2={frame.right}
                y1={grid[k + 1]}
                y2={grid[k + 1]}
                data-part="gridline"
                className="stroke-border-default"
                strokeWidth={1}
              />
            ))}
      <line
        x1={frame.left}
        x2={horizontal ? frame.left : frame.right}
        y1={horizontal ? frame.top : frame.base}
        y2={frame.base}
        data-part="baseline"
        className="stroke-border-strong"
        strokeWidth={1}
      />
      {horizontal
        ? ticks.map((t, k) => (
            <Tick
              key={`t${t}`}
              x={grid[k]!}
              y={frame.base + 18}
              anchor="middle"
            >
              {p.formatTick(t)}
            </Tick>
          ))
        : ticks.map((t, k) => (
            <Tick
              key={`t${t}`}
              x={frame.left - 8}
              y={grid[k]! + 4}
              anchor="end"
            >
              {p.formatTick(t)}
            </Tick>
          ))}
      {categories.map(
        (c, i) =>
          labelSet.has(i) &&
          (horizontal ? (
            <Tick
              key={c.id}
              x={frame.left - 8}
              y={round1(centerOf(i)) + 4}
              anchor="end"
            >
              {c.label}
            </Tick>
          ) : (
            <Tick
              key={c.id}
              x={round1(centerOf(i))}
              y={frame.base + 18}
              anchor="middle"
            >
              {c.label}
            </Tick>
          )),
      )}
      {cursor !== null && (
        <rect
          data-part="crosshair"
          x={round1(horizontal ? frame.left : (band(cursor) ?? 0) - 2)}
          y={round1(horizontal ? (band(cursor) ?? 0) - 2 : frame.top)}
          width={round1(horizontal ? frame.inner : band.bandwidth() + 4)}
          height={round1(
            horizontal ? band.bandwidth() + 4 : frame.base - frame.top,
          )}
          className="fill-none stroke-fg-subtle"
          strokeWidth={1}
          strokeDasharray="2 2"
        />
      )}
      {rects}
    </>
  );
  return {
    at: centerOf,
    indexAt: (px) => {
      let best = 0;
      for (let i = 1; i < n; i++)
        if (Math.abs(centerOf(i) - px) < Math.abs(centerOf(best) - px))
          best = i;
      return best;
    },
    anchor: (i) =>
      horizontal
        ? { x: frame.left, y: centerOf(i) }
        : { x: centerOf(i), y: frame.top },
    axis: horizontal ? "y" : "x",
    svg,
    domain,
    ticks,
  };
}
