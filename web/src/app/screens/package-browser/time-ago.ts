export type TimeAgo =
  { unit: "now" } | { unit: "minute" | "hour" | "day"; value: number };

/** How long ago `iso` was, in the coarsest whole unit. The words come from the caller. */
export function timeAgo(iso: string, now = Date.now()): TimeAgo {
  const seconds = Math.max(0, (now - new Date(iso).getTime()) / 1000);
  if (seconds < 60) return { unit: "now" };
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return { unit: "minute", value: minutes };
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return { unit: "hour", value: hours };
  return { unit: "day", value: Math.floor(hours / 24) };
}
