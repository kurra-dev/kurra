// LocalDateTime/LocalDate render a timestamp in the viewer's own
// timezone (the browser default — Intl.DateTimeFormat's behavior when no
// timeZone option is given) with a title tooltip showing the same instant
// in UTC, so a support conversation or a log line pasted elsewhere still
// lines up. Every absolute date/time shown in the console should go
// through one of these rather than a bare toLocaleString()/
// toLocaleDateString() call, so the UTC tooltip stays consistent.

const DATE_TIME_OPTIONS: Intl.DateTimeFormatOptions = {
  dateStyle: "medium",
  timeStyle: "short",
};

const DATE_OPTIONS: Intl.DateTimeFormatOptions = {
  year: "numeric",
  month: "short",
  day: "numeric",
};

export function utcTitle(iso: string, options: Intl.DateTimeFormatOptions): string {
  return `${new Date(iso).toLocaleString(undefined, { ...options, timeZone: "UTC" })} UTC`;
}

function LocalTimestamp({
  iso,
  options,
  className,
}: {
  iso: string;
  options: Intl.DateTimeFormatOptions;
  className?: string;
}) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return <span className={className}>–</span>;
  }
  return (
    <time dateTime={iso} title={utcTitle(iso, options)} className={className}>
      {date.toLocaleString(undefined, options)}
    </time>
  );
}

export function LocalDateTime({ iso, className }: { iso: string; className?: string }) {
  return <LocalTimestamp iso={iso} options={DATE_TIME_OPTIONS} className={className} />;
}

export function LocalDate({ iso, className }: { iso: string; className?: string }) {
  return <LocalTimestamp iso={iso} options={DATE_OPTIONS} className={className} />;
}

// timeAgo renders a coarse relative timestamp ("2 minutes ago") rather
// than a locale-formatted absolute time — for a column where recency
// itself is the point (a package's last-fetched time, a user's last
// activity), not the exact instant. The exact instant (UTC) is still
// available on hover, same as every other timestamp in the console — see
// RelativeTime below.
function timeAgo(iso: string): string {
  const seconds = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (seconds < 60) return "just now";
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} minute${minutes === 1 ? "" : "s"} ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} hour${hours === 1 ? "" : "s"} ago`;
  const days = Math.floor(hours / 24);
  return `${days} day${days === 1 ? "" : "s"} ago`;
}

export function RelativeTime({ iso, className }: { iso: string; className?: string }) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return <span className={className}>–</span>;
  }
  return (
    <time
      dateTime={iso}
      title={utcTitle(iso, DATE_TIME_OPTIONS)}
      className={className}
    >
      {timeAgo(iso)}
    </time>
  );
}
