import { QueryClient } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";

import { packageExceptionsOptions } from "./governance-exceptions";

afterEach(() => vi.unstubAllGlobals());

describe("packageExceptionsOptions", () => {
  const stub = () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(JSON.stringify({ data: [] }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
    );
    vi.stubGlobal("fetch", fetchMock);
    return () =>
      new URL(
        (fetchMock.mock.calls.at(-1) as unknown as [string])[0],
        "https://kurra.test",
      ).searchParams;
  };

  it("asks for the hosted package's exceptions or the mirrors' ones, never both", async () => {
    const params = stub();
    const client = new QueryClient();
    await client.fetchQuery(packageExceptionsOptions("t1", "npm", "x", true));
    expect(params().get("ecosystem")).toBe("npm");
    expect(params().get("hosted")).toBe("true");
    await client.fetchQuery(packageExceptionsOptions("t1", "npm", "x", false));
    expect(params().get("hosted")).toBe("false");
  });

  it("keys the two apart", () => {
    expect(
      packageExceptionsOptions("t1", "npm", "x", true).queryKey,
    ).not.toEqual(packageExceptionsOptions("t1", "npm", "x", false).queryKey);
  });
});
