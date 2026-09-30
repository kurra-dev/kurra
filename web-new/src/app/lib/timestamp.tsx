import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { EMPTY_VALUE } from "@/hooks";
import { cn } from "@/lib/utils";

import { formatLocalTimestamp, formatUtcLabel } from "./time";

export interface TimestampProps {
  /** A UTC instant (RFC 3339), as the API returns it. */
  iso: string | undefined;
  /** The zone to draw in; the browser's by default. */
  timeZone?: string;
  className?: string;
}

/**
 * An instant in the person's own time zone, in mono (G-43, G-40), with the exact UTC time on hover and on keyboard
 * focus. The tooltip is also the element's description (`describedBy`), so a screen reader hears the UTC time too.
 * `datetime` carries the instant. Reuse it wherever a page shows a time; no page formats its own.
 */
export function Timestamp({ iso, timeZone, className }: TimestampProps) {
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
          {formatLocalTimestamp(iso, timeZone)}
        </time>
      </TooltipTrigger>
      <TooltipContent>{formatUtcLabel(iso)}</TooltipContent>
    </Tooltip>
  );
}
