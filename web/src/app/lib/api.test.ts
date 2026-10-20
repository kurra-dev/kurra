import { afterEach, describe, expect, it, vi } from "vitest";

import {
  api,
  APIError,
  isAbort,
  isOutage,
  isUnauthorized,
  NetworkError,
  request,
} from "./api";

function mockFetch(res: Response) {
  const fn = vi.fn().mockResolvedValue(res);
  vi.stubGlobal("fetch", fn);
  return fn;
}
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

afterEach(() => vi.unstubAllGlobals());

describe("api wrapper", () => {
  it("sends credentials and returns the parsed body", async () => {
    const fn = mockFetch(json({ user_id: "u1" }));
    await expect(api.me()).resolves.toEqual({ user_id: "u1" });
    expect(fn).toHaveBeenCalledWith(
      "/api/v1/me",
      expect.objectContaining({ method: "GET", credentials: "include" }),
    );
  });

  it("sends extra headers but never lets them override its own", async () => {
    const fn = mockFetch(json({}));
    await request(
      "POST",
      "/x",
      { a: 1 },
      {
        headers: { "X-Kurra-Token": "t", "Content-Type": "text/plain" },
      },
    );
    const headers = (fn.mock.calls[0]![1] as RequestInit).headers as Record<
      string,
      string
    >;
    expect(headers["X-Kurra-Token"]).toBe("t");
    expect(headers["Content-Type"]).toBe("application/json");
  });

  it("maps 401 to an unauthorized APIError", async () => {
    mockFetch(new Response(null, { status: 401 }));
    const err = await api.me().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(APIError);
    expect(isUnauthorized(err)).toBe(true);
  });

  it("maps other errors from the envelope, not as unauthorized", async () => {
    mockFetch(
      json({ error: { code: "forbidden", message: "nope", details: [] } }, 403),
    );
    const err = await api.me().catch((e: unknown) => e);
    expect(err).toMatchObject({
      status: 403,
      code: "forbidden",
      message: "nope",
    });
    expect(isUnauthorized(err)).toBe(false);
  });

  it("falls back to unknown/statusText without an envelope", async () => {
    mockFetch(
      new Response("boom", { status: 500, statusText: "Server Error" }),
    );
    await expect(api.me()).rejects.toMatchObject({
      status: 500,
      code: "unknown",
      message: "Server Error",
    });
  });
});

// A fetch that never answers on its own and rejects with the signal's reason when aborted, as the browser's does.
function hangingFetch() {
  const fn = vi.fn(
    (_url: string, init?: RequestInit) =>
      new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener("abort", () =>
          reject(init.signal?.reason),
        );
      }),
  );
  vi.stubGlobal("fetch", fn);
  return fn;
}

// A fetch that answers every call with a fresh response (a Response body can be read once).
function answeringFetch() {
  const fn = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(
    async () => json({}),
  );
  vi.stubGlobal("fetch", fn);
  return fn;
}

describe("request cancellation and timeout", () => {
  it("passes the caller's signal on, and an abort is not an outage", async () => {
    const fn = hangingFetch();
    const controller = new AbortController();
    const pending = request(
      "POST",
      "/api/v1/x",
      {},
      { signal: controller.signal },
    );
    controller.abort();
    const err = await pending.catch((e: unknown) => e);
    expect(isAbort(err)).toBe(true);
    expect(err).not.toBeInstanceOf(NetworkError);
    expect(isOutage(err)).toBe(false);
    expect(fn.mock.calls[0]?.[1]?.signal).toBeDefined();
  });

  it("gives up on a read that never answers, as a network failure", async () => {
    hangingFetch();
    const err = await request("GET", "/api/v1/x", undefined, {
      timeoutMs: 20,
    }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(NetworkError);
    expect(isOutage(err)).toBe(true);
    expect(isAbort(err)).toBe(false);
  });

  it("limits a read by default and leaves a write unlimited", async () => {
    const fn = answeringFetch();
    await request("GET", "/api/v1/x");
    await request("POST", "/api/v1/x", {});
    expect(fn.mock.calls[0]?.[1]?.signal).toBeDefined();
    expect(fn.mock.calls[1]?.[1]?.signal).toBeUndefined();
  });

  it("lets a call lift the limit or set its own", async () => {
    const fn = answeringFetch();
    await request("GET", "/api/v1/x", undefined, { timeoutMs: false });
    await request("POST", "/api/v1/x", {}, { timeoutMs: 5000 });
    expect(fn.mock.calls[0]?.[1]?.signal).toBeUndefined();
    expect(fn.mock.calls[1]?.[1]?.signal).toBeDefined();
  });

  it("leaves no timer behind once the request has settled", async () => {
    vi.useFakeTimers();
    try {
      answeringFetch();
      await request("GET", "/api/v1/x");
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops reading a body the caller abandoned", async () => {
    const controller = new AbortController();
    const res = json({ ok: true });
    vi.spyOn(res, "json").mockImplementation(() => {
      controller.abort();
      return Promise.reject(controller.signal.reason);
    });
    mockFetch(res);
    const err = await request("GET", "/api/v1/x", undefined, {
      signal: controller.signal,
    }).catch((e: unknown) => e);
    expect(isAbort(err)).toBe(true);
  });
});
