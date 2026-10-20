// Typed fetch wrapper for kurra's /api/v1. Hand-written like web/src/lib/api.ts; response shapes mirror
// internal/api's handlers (./types.ts). Add an endpoint: a type in ./types.ts, an entry in `api` below.
//
// Always sends credentials so the session cookie travels, and the CSRF header (X-Kurra-Session) on
// state-changing verbs (internal/api/auth_middleware.go).
import { SIGN_IN_PATH } from "./paths";
import type { Me } from "./types";

export { SIGN_IN_PATH };

const CSRF_HEADER = "X-Kurra-Session";
const STATE_CHANGING = new Set(["POST", "PUT", "PATCH", "DELETE"]);

// APIError mirrors internal/api/errors.go's envelope: every non-2xx from /api/v1 has this shape.
export class APIError extends Error {
  code: string;
  status: number;
  details?: { field: string; message: string }[];

  constructor(
    status: number,
    code: string,
    message: string,
    details?: { field: string; message: string }[],
  ) {
    super(message);
    this.name = "APIError";
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

/** The request never got an answer (server down, connection dropped). Kept apart from render bugs, which are also TypeErrors. */
export class NetworkError extends Error {
  constructor(cause?: unknown) {
    super("network request failed", { cause });
    this.name = "NetworkError";
  }
}

/** The whole backend looks down: a gateway error from the proxy in front of it, or no answer at all. */
export function isOutage(error: unknown): boolean {
  if (error instanceof NetworkError) return true;
  return (
    error instanceof APIError &&
    (error.status === 502 || error.status === 503 || error.status === 504)
  );
}

/** How long a read waits for an answer before it counts as a failed request. */
export const READ_TIMEOUT_MS = 30_000;

export interface RequestOptions {
  /** Aborts the request. A query function passes the `signal` TanStack Query hands it, so a cancelled query stops its request. */
  signal?: AbortSignal;
  /** Milliseconds to wait for the answer. Reads default to READ_TIMEOUT_MS, writes to no limit; `false` lifts the limit. */
  timeoutMs?: number | false;
  /** Extra request headers, for a credential that must not travel in the URL. Never overrides the headers `request` sets itself. */
  headers?: Record<string, string>;
}

/** The caller gave up on the request (a cancelled query, a navigation away). Not a failure of the server. */
export function isAbort(error: unknown): boolean {
  return hasName(error, "AbortError");
}

// By name, not instanceof: the DOMException class differs between a page, its frames and the test environment.
function hasName(error: unknown, name: string): boolean {
  return (
    typeof error === "object" &&
    error !== null &&
    (error as { name?: unknown }).name === name
  );
}

// One signal for fetch that fires on the caller's abort or on the time limit, whichever comes first. A controller and a
// timer rather than AbortSignal.any/timeout, so the timer is cleared when the request settles and fake timers work.
function guard(
  method: string,
  options: RequestOptions,
): { signal: AbortSignal | undefined; release: () => void } {
  const limit =
    options.timeoutMs ?? (STATE_CHANGING.has(method) ? false : READ_TIMEOUT_MS);
  if (limit === false) return { signal: options.signal, release: () => {} };

  const controller = new AbortController();
  const forward = () => controller.abort(options.signal?.reason);
  if (options.signal?.aborted) forward();
  else options.signal?.addEventListener("abort", forward, { once: true });
  const timer = setTimeout(
    () =>
      controller.abort(
        new DOMException("The request timed out", "TimeoutError"),
      ),
    limit,
  );
  return {
    signal: controller.signal,
    release: () => {
      clearTimeout(timer);
      options.signal?.removeEventListener("abort", forward);
    },
  };
}

export async function request<T>(
  method: string,
  path: string,
  body?: unknown,
  options: RequestOptions = {},
): Promise<T> {
  const { signal, release } = guard(method, options);
  try {
    return await send<T>(
      method,
      path,
      body,
      signal,
      options.signal,
      options.headers,
    );
  } finally {
    release();
  }
}

async function send<T>(
  method: string,
  path: string,
  body: unknown,
  signal: AbortSignal | undefined,
  callerSignal: AbortSignal | undefined,
  extraHeaders: Record<string, string> = {},
): Promise<T> {
  const headers: Record<string, string> = { ...extraHeaders };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (STATE_CHANGING.has(method)) headers[CSRF_HEADER] = "1";

  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: "include",
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal,
    });
  } catch (cause) {
    // An abort the caller asked for passes through as itself; a timeout is the server not answering.
    if (callerSignal?.aborted) throw cause;
    throw new NetworkError(cause);
  }

  // The session is gone. The auth guards redirect to sign-in with `next`; a 401 from a later call
  // inside a screen is handled by the query client (lib/query-client.ts).
  if (res.status === 401) {
    throw new APIError(401, "unauthorized", "session expired");
  }

  if (res.status === 204) return undefined as T;

  const contentType = res.headers.get("content-type") ?? "";
  let data;
  try {
    data = contentType.includes("application/json")
      ? await res.json()
      : undefined;
  } catch (cause) {
    // The body is read after the headers, so the caller can still abandon the request here, and a server can still
    // stall past the time limit.
    if (callerSignal?.aborted) throw cause;
    if (hasName(cause, "TimeoutError")) throw new NetworkError(cause);
    throw cause;
  }

  if (!res.ok) {
    const err = data?.error;
    throw new APIError(
      res.status,
      err?.code ?? "unknown",
      err?.message ?? res.statusText,
      // The OAuth onboarding routes name the field list `fields`, /api/v1 names it `details`.
      err?.details ?? err?.fields,
    );
  }

  return data as T;
}

/** True for the "signed out" error the wrapper throws. */
export function isUnauthorized(error: unknown): boolean {
  return error instanceof APIError && error.status === 401;
}

// Every /api/v1 list endpoint wraps its rows as {"data": [...]}.
export function unwrap<T>(resp: { data: T }): T {
  return resp.data;
}

export const api = {
  me: (signal?: AbortSignal) =>
    request<Me>("GET", "/api/v1/me", undefined, { signal }),
};
