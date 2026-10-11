// Middle-ellipsis for package names, digests, coordinates and paths (G-41, section 2.15).
// Never use it for error messages, warnings or anything that states a consequence (G-69).

export const ELLIPSIS = "…";

export type TruncateMiddleOptions = {
  /** Characters kept at the end. Default: half of what is left after the ellipsis, rounded down. */
  tail?: number;
  ellipsis?: string;
};

/**
 * Shorten `value` to at most `max` characters (counted in code points) by removing the middle.
 * The result always contains the ellipsis when shortened, so the full value must be exposed
 * elsewhere (tooltip, focus, Copy control, G-41).
 */
export function truncateMiddle(
  value: string,
  max: number,
  options: TruncateMiddleOptions = {},
): string {
  const ellipsis = options.ellipsis ?? ELLIPSIS;
  const chars = Array.from(value);
  if (max < 1) return "";
  if (chars.length <= max) return value;
  const room = Math.max(0, max - Array.from(ellipsis).length);
  const tail = Math.min(options.tail ?? Math.floor(room / 2), room);
  const head = room - tail;
  return (
    chars.slice(0, head).join("") +
    ellipsis +
    chars.slice(chars.length - tail).join("")
  );
}

export type TruncateDigestOptions = { head?: number; tail?: number };

/**
 * `sha256:9f2c41d0...e41a` -> `sha256:9f2c41…e41a`. Keeps the algorithm prefix, `head`
 * (default 6) leading and `tail` (default 4) trailing hex characters. Short digests are unchanged.
 */
export function truncateDigest(
  digest: string,
  { head = 6, tail = 4 }: TruncateDigestOptions = {},
): string {
  const colon = digest.indexOf(":");
  const prefix = colon >= 0 ? digest.slice(0, colon + 1) : "";
  const hex = digest.slice(prefix.length);
  if (hex.length <= head + tail + 1) return digest;
  return `${prefix}${hex.slice(0, head)}${ELLIPSIS}${hex.slice(hex.length - tail)}`;
}
