import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { EMPTY_VALUE } from "@/hooks";
import { cn } from "@/lib/utils";

import { formatInstant, formatUtcLabel, type TimeFormat } from "./time";

export interface TimestampProps {
  /** A UTC instant (RFC 3339), as the API returns it. */
  iso: string | undefined;
  /** The zone to draw in; the browser's by default. */
  timeZone?: string;
  /**
   * What to draw: a preset (`datetime` by default, `datetime-short`, `date`, `date-long`, `time`, `time-short`) or a
   * pattern such as `yyyy-MM-dd`, `HH:mm:ss` or `hh:mm a`. The hover always shows the full UTC instant.
   */
  format?: TimeFormat;
  className?: string;
}

/**
 * An instant in the person's own time zone, in mono (G-43, G-40), with the exact UTC time on hover and on keyboard
 * focus. The tooltip is also the element's description (`describedBy`), so a screen reader hears the UTC time too.
 * `datetime` carries the instant. Reuse it wherever a page shows a time; no page formats its own.
 */
export function Timestamp({
  iso,
  timeZone,
  format,
  className,
}: TimestampProps) {
  if (!iso || Number.isNaN(new Date(iso).getTime())) {
    return <span className={className}>{EMPTY_VALUE}</span>;
  }
  return (
    <Tooltip kind="explanation" describedBy="always">
      <TooltipTrigger>
        <time
          dateTime={iso}
          tabIndex={0}
          data-slot="timestamp"
          className={cn(
            "focus-ring-inset min-w-0 truncate font-mono tabular-nums",
            className,
          )}
        >
          {formatInstant(iso, { timeZone, format })}
        </time>
      </TooltipTrigger>
      <TooltipContent>{formatUtcLabel(iso)}</TooltipContent>
    </Tooltip>
  );
}
