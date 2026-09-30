import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  artifactKey,
  overridesKey,
  useSetGovernanceOverride,
} from "./package-detail";

afterEach(() => vi.unstubAllGlobals());

describe("governance mutations", () => {
  it("invalidate every open artifact and the overrides list", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(JSON.stringify({}), {
          status: 201,
          headers: { "content-type": "application/json" },
        }),
      ),
    );
    const client = new QueryClient();
    const spy = vi.spyOn(client, "invalidateQueries");
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useSetGovernanceOverride("t1"), { wrapper });
    result.current.mutate({ ecosystem: "npm", name: "x", decision: "block" });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    const keys = spy.mock.calls.map((c) => c[0]?.queryKey);
    // The prefix web/ uses, so the artifact query key matches it.
    expect(keys).toContainEqual(["artifact", "t1"]);
    expect(keys).toContainEqual(overridesKey("t1"));
    expect(artifactKey("t1", { ecosystem: "npm", name: "x" }).slice(0, 2)).toEqual(["artifact", "t1"]);
  });

  it("sends the CSRF header and the body", async () => {
    const fetchMock = vi.fn(async () =>
      new Response("{}", { status: 201, headers: { "content-type": "application/json" } }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const client = new QueryClient();
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useSetGovernanceOverride("t1"), { wrapper });
    result.current.mutate({ ecosystem: "npm", name: "x", version: "1", decision: "quarantine", reason: "r" });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v1/tenants/t1/artifacts/governance");
    expect((init.headers as Record<string, string>)["X-Kurra-Session"]).toBe("1");
    expect(JSON.parse(init.body as string)).toEqual({ ecosystem: "npm", name: "x", version: "1", decision: "quarantine", reason: "r" });
  });
});
