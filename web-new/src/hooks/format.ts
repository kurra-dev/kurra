/** G-44: the placeholder for an empty value. */
export const EMPTY_VALUE = "–";

const pad = (n: number, width = 2) => String(n).padStart(width, "0");

/**
 * Absolute UTC timestamp for Audit and Activity views, in mono (G-43):
 * `2026-09-29T10:14:07.512Z` -> `2026-09-29 10:14:07Z`. Accepts an ISO string, epoch ms or Date;
 * anything unparseable gives EMPTY_VALUE. Layer 0, no component dependencies.
 */
export function formatUtcTimestamp(input: string | number | Date): string {
  const d = input instanceof Date ? input : new Date(input);
  if (Number.isNaN(d.getTime())) return EMPTY_VALUE;
  return (
    `${pad(d.getUTCFullYear(), 4)}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())} ` +
    `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}:${pad(d.getUTCSeconds())}Z`
  );
}
