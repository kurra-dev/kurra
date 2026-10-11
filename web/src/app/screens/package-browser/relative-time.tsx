import { EMPTY_VALUE } from "@/hooks";
import { useFormat } from "@/lib/i18n";

import { usePackageBrowserMessages } from "./package-browser.messages";
import { timeAgo } from "./time-ago";

const DATE_TIME: Intl.DateTimeFormatOptions = {
  dateStyle: "medium",
  timeStyle: "short",
};

/** When a package was last accessed, as a coarse relative time. The exact instant in UTC is the tooltip. */
export function RelativeTime({ iso }: { iso: string }) {
  const format = useFormat();
  const m = usePackageBrowserMessages();
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return <span>{EMPTY_VALUE}</span>;
  const ago = timeAgo(iso);
  return (
    <time
      dateTime={iso}
      title={m.accessedExact(
        format.dateTime(date, { ...DATE_TIME, timeZone: "UTC" }),
      )}
    >
      {ago.unit === "now"
        ? m.accessedJustNow
        : m.accessedAgo(format.relativeTime(-ago.value, ago.unit))}
    </time>
  );
}
