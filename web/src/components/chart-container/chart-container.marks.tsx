import type { ReactNode } from "react";

import { round1 } from "./chart-container.geometry";

export function Marker({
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

export function Tick({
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
