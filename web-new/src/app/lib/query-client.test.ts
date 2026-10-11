import { beforeEach, describe, expect, it, vi } from "vitest";

import { APIError, NetworkError } from "./api";
import {
  createQueryClient,
  DEFAULT_STALE_TIME_MS,
  retryPolicy,
  TENANT_COUNTS_KEY,
} from "./query-client";

const goToSignIn = vi.hoisted(() => vi.fn());
vi.mock("./paths", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./paths")>()),
  goToSignIn,
}));

beforeEach(() => goToSignIn.mockClear());

const abort = () => new DOMException("aborted", "AbortError");

describe("retryPolicy", () => {
  it("retries a server error or a missing answer once", () => {
    for (const error of [
      new APIError(500, "internal", "x"),
      new APIError(503, "unavailable", "x"),
      new NetworkError(),
    ]) {
      expect(retryPolicy(0, error)).toBe(true);
      expect(retryPolicy(1, error)).toBe(false);
    }
  });

  it("does not retry what will not change", () => {
    for (const status of [400, 401, 403, 404, 409, 422, 429]) {
      expect(retryPolicy(0, new APIError(status, "x", "x"))).toBe(false);
    }
  });

  it("does not retry an abort", () => {
    expect(retryPolicy(0, abort())).toBe(false);
  });
});

describe("createQueryClient", () => {
  it("gives every query the same freshness and retry rule", () => {
    const options = createQueryClient().getDefaultOptions().queries;
    expect(options?.staleTime).toBe(DEFAULT_STALE_TIME_MS);
    expect(options?.retry).toBe(retryPolicy);
  });

  it("sends a signed-out query to sign-in, except the identity query", async () => {
    const client = createQueryClient();
    const signedOut = () =>
      Promise.reject(new APIError(401, "unauthorized", "x"));
    await client
      .fetchQuery({ queryKey: ["me"], queryFn: signedOut })
      .catch(() => {});
    expect(goToSignIn).not.toHaveBeenCalled();
    await client
      .fetchQuery({ queryKey: ["packages"], queryFn: signedOut })
      .catch(() => {});
    expect(goToSignIn).toHaveBeenCalledOnce();
  });

  it("refreshes the menu's counts after any mutation succeeds, and not after one fails", async () => {
    const client = createQueryClient();
    let counted = 0;
    await client.prefetchQuery({
      queryKey: [TENANT_COUNTS_KEY, "t1"],
      queryFn: async () => ++counted,
    });
    // An unmounted query is only marked stale; a mounted one would refetch at once.
    const mutate = (fn: () => Promise<unknown>) =>
      client
        .getMutationCache()
        .build(client, { mutationFn: fn })
        .execute(undefined)
        .catch(() => {});
    await mutate(() => Promise.reject(new Error("no")));
    expect(client.getQueryState([TENANT_COUNTS_KEY, "t1"])?.isInvalidated).toBe(
      false,
    );
    await mutate(() => Promise.resolve("ok"));
    expect(client.getQueryState([TENANT_COUNTS_KEY, "t1"])?.isInvalidated).toBe(
      true,
    );
  });

  it("sends a signed-out mutation to sign-in", async () => {
    const client = createQueryClient();
    await client
      .getMutationCache()
      .build(client, {
        mutationFn: () =>
          Promise.reject(new APIError(401, "unauthorized", "x")),
      })
      .execute(undefined)
      .catch(() => {});
    expect(goToSignIn).toHaveBeenCalledOnce();
  });
});
