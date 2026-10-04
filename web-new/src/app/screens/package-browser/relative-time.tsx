import { EMPTY_VALUE } from "@/hooks";
import { useFormat } from "@/lib/i18n";

import { timeAgo } from "./time-ago";

const DATE_TIME: Intl.DateTimeFormatOptions = {
  dateStyle: "medium",
  timeStyle: "short",
};

/** A coarse relative time; the exact instant in UTC is the tooltip. */
export function RelativeTime({ iso }: { iso: string }) {
  const format = useFormat();
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return <span>{EMPTY_VALUE}</span>;
  return (
    <time
      dateTime={iso}
      title={`${format.dateTime(date, { ...DATE_TIME, timeZone: "UTC" })} UTC`}
    >
      {timeAgo(iso)}
    </time>
  );
}
