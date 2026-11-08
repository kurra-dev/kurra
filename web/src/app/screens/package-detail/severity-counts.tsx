import { useSeverityMessages } from "@/components/severity-pill";
import { useFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import {
  COUNTED_LEVELS,
  otherCount,
  type CountedLevel,
  type LayerAdvisories,
} from "./advisory-summary";

const LEVEL_CELL: Record<CountedLevel, string> = {
  critical: "text-severity-critical bg-severity-critical-bg",
  high: "text-severity-high bg-severity-high-bg",
  moderate: "text-severity-moderate bg-severity-moderate-bg",
  low: "text-severity-low bg-severity-low-bg",
};

/**
 * A layer's advisories as one count per severity, critical to low, each in its level's colour; a level with none is
 * muted. Each count's level is its tooltip; the caller names the whole for assistive technology.
 */
export function SeverityCounts({
  counts,
  otherLabel,
}: {
  counts: LayerAdvisories;
  otherLabel: string;
}) {
  const labels = useSeverityMessages().labels;
  const format = useFormat();
  const other = otherCount(counts);
  return (
    <span
      data-slot="severity-counts"
      aria-hidden
      className="inline-flex items-center gap-1.5"
    >
      <span className="inline-flex overflow-hidden rounded-control border border-solid border-border-default text-small-strong tabular-nums divide-x divide-border-default forced-colors:border-[CanvasText]">
        {COUNTED_LEVELS.map((level) => {
          const n = counts.byLevel[level] ?? 0;
          return (
            <span
              key={level}
              data-level={level}
              title={labels[level]}
              className={cn(
                "min-w-[3.5ch] px-1.5 text-center",
                n > 0 ? LEVEL_CELL[level] : "text-fg-muted",
              )}
            >
              {format.number(n)}
            </span>
          );
        })}
      </span>
      {other > 0 ? (
        <span title={otherLabel} className="text-small text-fg-muted">
          +{format.number(other)}
        </span>
      ) : null}
    </span>
  );
}
