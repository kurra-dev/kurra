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

export async function request<T>(
  method: string,
  path: string,
  body?: unknown,
): Promise<T> {
  const headers: Record<string, string> = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (STATE_CHANGING.has(method)) headers[CSRF_HEADER] = "1";

  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: "include",
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  } catch (cause) {
    throw new NetworkError(cause);
  }

  // The session is gone. The auth guards redirect to sign-in with `next`; a 401 from a later call
  // inside a screen is handled by the query client (lib/query-client.ts).
  if (res.status === 401) {
    throw new APIError(401, "unauthorized", "session expired");
  }

  if (res.status === 204) return undefined as T;

  const contentType = res.headers.get("content-type") ?? "";
  const data = contentType.includes("application/json")
    ? await res.json()
    : undefined;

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
  me: () => request<Me>("GET", "/api/v1/me"),
};
