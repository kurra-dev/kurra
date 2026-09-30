import { afterEach, describe, expect, it, vi } from "vitest";

import { APIError } from "../../lib/api";
import { downloadFile } from "./download";

afterEach(() => vi.unstubAllGlobals());

describe("downloadFile", () => {
  it("fetches with the session cookie and saves under the server's file name", async () => {
    const fn = vi.fn(
      async () =>
        new Response("a,b\n", {
          headers: { "content-disposition": 'attachment; filename="x.csv"' },
        }),
    );
    vi.stubGlobal("fetch", fn);
    const save = vi.fn();
    const out = await downloadFile("/api/v1/x", "fallback.csv", save);
    expect(fn).toHaveBeenCalledWith("/api/v1/x", { credentials: "include" });
    expect(save.mock.calls[0]?.[1]).toBe("x.csv");
    expect(out).toEqual({ filename: "x.csv", bytes: 4 });
  });

  it("falls back to the given name without a header", async () => {
    vi.stubGlobal("fetch", async () => new Response("x"));
    const save = vi.fn();
    await downloadFile("/u", "fallback.ndjson", save);
    expect(save.mock.calls[0]?.[1]).toBe("fallback.ndjson");
  });

  it("throws the server's message and never saves on a failure", async () => {
    vi.stubGlobal(
      "fetch",
      async () =>
        new Response(
          JSON.stringify({ error: { code: "forbidden", message: "no" } }),
          {
            status: 403,
            headers: { "content-type": "application/json" },
          },
        ),
    );
    const save = vi.fn();
    await expect(downloadFile("/u", "f", save)).rejects.toMatchObject({
      status: 403,
      code: "forbidden",
      message: "no",
    });
    expect(save).not.toHaveBeenCalled();
    await expect(downloadFile("/u", "f", save)).rejects.toBeInstanceOf(
      APIError,
    );
  });

  it("survives a non-JSON error body", async () => {
    vi.stubGlobal(
      "fetch",
      async () =>
        new Response("<html>", { status: 502, statusText: "Bad Gateway" }),
    );
    await expect(downloadFile("/u", "f", vi.fn())).rejects.toMatchObject({
      status: 502,
      message: "Bad Gateway",
    });
  });
});
