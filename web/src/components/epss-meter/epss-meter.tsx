import type { ComponentProps } from "react";

import type { EpssReading, EpssTier } from "@/lib/epss";
import { useEpssMessages } from "@/lib/epss.messages";
import { cn } from "@/lib/utils";

const FILL: Record<EpssTier, string> = {
  very_high: "bg-epss-very-high-bd",
  high: "bg-epss-high-bd",
  moderate: "bg-epss-moderate-bd",
  low: "bg-severity-info-bd",
  very_low: "bg-severity-info-bd",
};

export type EpssMeterProps = Omit<
  ComponentProps<"div">,
  "role" | "children" | "color"
> & {
  reading: EpssReading;
};

const clamp01 = (n: number) => Math.min(1, Math.max(0, n));

/**
 * The probability as a filled bar on a 0 to 100% track, with a tick where the percentile falls. The bar is
 * decoration: its name is the whole narrative sentence and the legend repeats both numbers as text.
 */
export function EpssMeter({ reading, className, ...rest }: EpssMeterProps) {
  const m = useEpssMessages();
  const fill = clamp01(reading.probability) * 100;
  const mark = clamp01(reading.percentile) * 100;
  return (
    <div
      {...rest}
      data-slot="epss-meter"
      data-tier={reading.tier}
      className={cn("flex min-w-0 flex-col gap-1", className)}
    >
      <div
        role="img"
        aria-label={m.narrative(reading)}
        className="relative h-2 w-full rounded-control border border-border-strong bg-bg-subtle"
      >
        {/* A sliver stays visible for a tiny probability so the bar never reads as missing. */}
        <span
          data-slot="epss-meter-fill"
          className={cn(
            "absolute inset-y-0 start-0 rounded-control",
            FILL[reading.tier],
          )}
          style={{ width: `max(${fill}%, 2px)` }}
        />
        <span
          data-slot="epss-meter-mark"
          className="absolute -inset-y-1 w-0.5 bg-fg-default"
          style={{ insetInlineStart: `calc(${mark}% - 1px)` }}
        />
      </div>
      <div
        aria-hidden="true"
        className="flex justify-between gap-3 text-small text-fg-muted"
      >
        <span>{m.legendProbability(reading)}</span>
        <span>{m.legendPercentile(reading)}</span>
      </div>
    </div>
  );
}
