export type QueryValue =
  string | number | boolean | null | undefined | readonly (string | number)[];

/**
 * The `?a=1&b=2` suffix for a request, or "" when nothing is set. A value that is undefined, null or "" is left out; an
 * array repeats its key (`role=a&role=b`), skipping empty members.
 */
export function queryString(params: object): string {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params) as [string, QueryValue][]) {
    if (Array.isArray(value)) {
      for (const v of value) if (v !== "") q.append(key, String(v));
    } else if (value !== undefined && value !== null && value !== "") {
      q.set(key, String(value));
    }
  }
  const qs = q.toString();
  return qs ? `?${qs}` : "";
}
