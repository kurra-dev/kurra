import { EMPTY_VALUE } from "@/hooks";

import { timeAgo } from "./time-ago";

const DATE_TIME: Intl.DateTimeFormatOptions = {
  dateStyle: "medium",
  timeStyle: "short",
};

/** A coarse relative time; the exact instant in UTC is the tooltip. */
export function RelativeTime({ iso }: { iso: string }) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return <span>{EMPTY_VALUE}</span>;
  return (
    <time
      dateTime={iso}
      title={`${date.toLocaleString(undefined, { ...DATE_TIME, timeZone: "UTC" })} UTC`}
    >
      {timeAgo(iso)}
    </time>
  );
}
