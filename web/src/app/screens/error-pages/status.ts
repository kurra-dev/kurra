import { APIError, isOutage } from "../../lib/api";

export type ErrorStatus = 401 | 403 | 404 | 500 | 503;

/** Which status page an error belongs on. Gateway errors and a missing answer are "unavailable" (503). */
export function statusOf(error: unknown): ErrorStatus {
  if (isOutage(error)) return 503;
  if (error instanceof APIError) {
    if (error.status === 401) return 401;
    if (error.status === 403) return 403;
    if (error.status === 404) return 404;
  }
  return 500;
}

// A URL segment that looks like a secret: long and opaque, and not a UUID.
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const OPAQUE = /^[A-Za-z0-9_.~%-]{32,}$/;

/** The path for an error reference: no query, no hash, and opaque long segments (possible tokens) replaced. */
export function redactPath(pathname: string): string {
  return pathname
    .split("/")
    .map((segment) =>
      OPAQUE.test(segment) && !UUID.test(segment) ? "..." : segment,
    )
    .join("/");
}

/** A short random id so a reported error can be found in the logs of the same minute. */
export function newErrorId(): string {
  const bytes = new Uint8Array(4);
  if (typeof crypto !== "undefined" && crypto.getRandomValues) {
    crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i += 1) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** The text people copy: id, UTC time and path. Nothing from the error itself, so it is safe to share. */
export function buildReference(id: string, at: Date, pathname: string): string {
  const time = at.toISOString().slice(0, 19) + "Z";
  return `${id} ${time} ${redactPath(pathname)}`;
}
