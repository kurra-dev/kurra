import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  anyPackagesKey,
  packagesKey,
  useBucket,
  useHasCachedArtifacts,
  usePackages,
} from "./packages";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const pkg = (name: string) => ({
  ecosystem: "npm",
  name,
  version_count: 1,
  last_accessed_at: "2026-09-30T00:00:00Z",
  download_count: 0,
});

function wrapper() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("usePackages", () => {
  it("sends the filter as query params, skipping empty ones", async () => {
    const fn = vi
      .fn()
      .mockResolvedValue(json({ data: [], meta: { has_more: false } }));
    vi.stubGlobal("fetch", fn);
    const { result } = renderHook(
      () =>
        usePackages("t1", {
          name: "lodash",
          ecosystem: "npm,pypi",
          not_name: "",
        }),
      { wrapper: wrapper() },
    );
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    const url = new URL(fn.mock.calls[0]![0] as string, "http://x");
    expect(url.pathname).toBe("/api/v1/tenants/t1/artifacts");
    expect(url.searchParams.get("name")).toBe("lodash");
    expect(url.searchParams.get("ecosystem")).toBe("npm,pypi");
    expect(url.searchParams.has("not_name")).toBe(false);
    expect(url.searchParams.has("cursor")).toBe(false);
  });

  it("pages by cursor until has_more is false", async () => {
    const fn = vi
      .fn()
      .mockResolvedValueOnce(
        json({ data: [pkg("a")], meta: { has_more: true, next_cursor: "c1" } }),
      )
      .mockResolvedValueOnce(
        json({ data: [pkg("b")], meta: { has_more: false } }),
      );
    vi.stubGlobal("fetch", fn);
    const { result } = renderHook(() => usePackages("t1", {}), {
      wrapper: wrapper(),
    });
    await waitFor(() => expect(result.current.hasNextPage).toBe(true));
    await result.current.fetchNextPage();
    await waitFor(() => expect(result.current.data?.pages).toHaveLength(2));
    expect(
      new URL(fn.mock.calls[1]![0] as string, "http://x").searchParams.get(
        "cursor",
      ),
    ).toBe("c1");
    expect(result.current.hasNextPage).toBe(false);
  });

  it("does not fetch while disabled", () => {
    const fn = vi.fn();
    vi.stubGlobal("fetch", fn);
    renderHook(() => usePackages("t1", {}, false), { wrapper: wrapper() });
    expect(fn).not.toHaveBeenCalled();
  });

  it("keys match web/", () => {
    expect(packagesKey("t1", { name: "x" })).toEqual([
      "packages",
      "t1",
      { name: "x" },
    ]);
    expect(anyPackagesKey("t1")).toEqual(["packages-any", "t1"]);
  });
});

describe("useHasCachedArtifacts", () => {
  it("asks for one row and answers with a boolean", async () => {
    const fn = vi
      .fn()
      .mockResolvedValue(
        json({ data: [pkg("a")], meta: { has_more: true, next_cursor: "x" } }),
      );
    vi.stubGlobal("fetch", fn);
    const { result } = renderHook(() => useHasCachedArtifacts("t1"), {
      wrapper: wrapper(),
    });
    await waitFor(() => expect(result.current.data).toBe(true));
    expect(
      new URL(fn.mock.calls[0]![0] as string, "http://x").searchParams.get(
        "limit",
      ),
    ).toBe("1");
  });

  it("is false for an empty tenant", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(json({ data: [], meta: { has_more: false } })),
    );
    const { result } = renderHook(() => useHasCachedArtifacts("t1"), {
      wrapper: wrapper(),
    });
    await waitFor(() => expect(result.current.data).toBe(false));
  });
});

describe("useBucket", () => {
  it("surfaces the 404 as an APIError without retrying", async () => {
    const fn = vi
      .fn()
      .mockResolvedValue(
        json({ error: { code: "not_found", message: "no bucket" } }, 404),
      );
    vi.stubGlobal("fetch", fn);
    const { result } = renderHook(() => useBucket("t1"), {
      wrapper: wrapper(),
    });
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(result.current.error).toMatchObject({ status: 404 });
    expect(fn).toHaveBeenCalledTimes(1);
  });
});
