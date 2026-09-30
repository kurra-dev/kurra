import { afterEach, describe, expect, it, vi } from "vitest";

import { api, APIError, isUnauthorized } from "./api";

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
