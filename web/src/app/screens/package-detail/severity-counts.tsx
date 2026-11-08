import { useSeverityMessages } from "@/components/severity-pill";
import { useFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import {
  COUNTED_LEVELS,
  otherCount,
  type CountedLevel,
  type LayerAdvisories,
} from "./advisory-summary";

const LEVEL_CELL: Record<CountedLevel | "other", string> = {
  critical: "text-severity-critical bg-severity-critical-bg",
  high: "text-severity-high bg-severity-high-bg",
  moderate: "text-severity-moderate bg-severity-moderate-bg",
  low: "text-severity-low bg-severity-low-bg",
  other: "text-severity-info bg-severity-info-bg",
};

/**
 * A layer's advisories as one count per severity, critical to low, then those informational or of unknown severity,
 * each in its level's colour; a level with none is muted. Each count's level is its tooltip; the caller names the
 * whole for assistive technology.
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
  const cells = [
    ...COUNTED_LEVELS.map((level) => ({
      level,
      label: labels[level],
      n: counts.byLevel[level] ?? 0,
    })),
    { level: "other" as const, label: otherLabel, n: otherCount(counts) },
  ];
  return (
    <span
      data-slot="severity-counts"
      aria-hidden
      className="inline-flex overflow-hidden rounded-control border border-solid border-border-default text-small-strong tabular-nums divide-x divide-border-default forced-colors:border-[CanvasText]"
    >
      {cells.map(({ level, label, n }) => (
        <span
          key={level}
          data-level={level}
          title={label}
          className={cn(
            "min-w-[3.5ch] px-1.5 text-center",
            n > 0 ? LEVEL_CELL[level] : "text-fg-muted",
          )}
        >
          {format.number(n)}
        </span>
      ))}
    </span>
  );
}
