import { useEffect, useRef } from "react";

import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { areaPath, linePath, round1 } from "./chart-container.geometry";
import { useChartMessages } from "./chart-container.messages";
import { defaultFormatValue } from "./chart-container.format";
import type { SparklineProps } from "./chart-container.types";

const W = 96;
const H = 24;
const PAD_X = 2;
const TOP = 3;
const BOTTOM = 21;

/** A 24px trend line for a stat tile or a comfortable table row: no axes, no tooltip (CHT-09). */
export function Sparkline({
  values,
  formatValue = defaultFormatValue,
  messages,
  className,
  ref,
  ...rest
}: SparklineProps) {
  const own = useRef<SVGSVGElement>(null);
  const merged = useMergedRef<SVGSVGElement>(own, ref);
  useEffect(() => {
    const el = own.current;
    if (
      el?.closest('[data-density="compact"]') &&
      el.closest('td, th, [role="cell"], [role="gridcell"]')
    ) {
      warnOnce(
        "chart-container:sparkline-compact",
        "A sparkline does not go in a compact table row; use comfortable density (CHT-12, E-02).",
      );
    }
  }, []);

  const defaults = useChartMessages();
  const label = (messages?.sparklineLabel ?? defaults.sparklineLabel)({
    min: formatValue(Math.min(...values)),
    max: formatValue(Math.max(...values)),
    latest: formatValue(values[values.length - 1] ?? 0),
  });
  const min = Math.min(...values);
  const span = Math.max(...values) - min;
  const step = values.length > 1 ? (W - 2 * PAD_X) / (values.length - 1) : 0;
  const points = values.map((v, i): [number, number] => [
    round1(PAD_X + i * step),
    round1(
      span === 0
        ? (TOP + BOTTOM) / 2
        : BOTTOM - ((v - min) / span) * (BOTTOM - TOP),
    ),
  ]);
  const last = points[points.length - 1];

  return (
    <svg
      aria-label={label}
      viewBox={`0 0 ${W} ${H}`}
      width={W}
      height={H}
      {...rest}
      data-slot="sparkline"
      ref={merged}
      role="img"
      className={cn("block overflow-visible", className)}
    >
      <path d={areaPath(points, H)} className="fill-brand" fillOpacity={0.12} />
      <path
        d={linePath(points)}
        className="fill-none stroke-brand"
        strokeWidth={1.5}
        strokeLinejoin="round"
        strokeLinecap="round"
      />
      {last && (
        <circle cx={last[0]} cy={last[1]} r={1.5} className="fill-brand" />
      )}
    </svg>
  );
}
