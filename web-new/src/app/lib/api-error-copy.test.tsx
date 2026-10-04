import type { ReactNode } from "react";
import { renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { AppProviders } from "@/lib/app-providers";

import { APIError } from "./api";
import { useApiErrorCopy } from "./api-error-copy";

function copyFor(error: unknown, locale?: string) {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <AppProviders locale={locale}>{children}</AppProviders>
  );
  const view = renderHook(() => useApiErrorCopy(), { wrapper });
  return waitFor(() => expect(view.result.current).toBeTypeOf("function")).then(
    () => {
      const copy = view.result.current(error);
      view.unmount();
      return copy;
    },
  );
}

describe("useApiErrorCopy", () => {
  it("writes the reason from the code and keeps the server message as detail", async () => {
    const copy = await copyFor(
      new APIError(409, "conflict", "slug already taken"),
    );
    expect(copy.reason).toMatch(/conflicts with something that already exists/);
    expect(copy.detail).toBe("slug already taken");
  });

  it("drops the fixed generic server messages", async () => {
    expect(
      (await copyFor(new APIError(500, "internal_error", "internal error")))
        .detail,
    ).toBeUndefined();
    expect(
      (await copyFor(new APIError(401, "unauthorized", "session expired")))
        .detail,
    ).toBeUndefined();
  });

  it("passes field problems through", async () => {
    const fields = [{ field: "slug", message: "required" }];
    expect(
      (await copyFor(new APIError(422, "validation_error", "invalid", fields)))
        .fields,
    ).toEqual(fields);
  });

  it("never shows a raw message as the reason, even for an unknown code", async () => {
    const copy = await copyFor(new APIError(418, "teapot", "short and stout"));
    expect(copy.reason).not.toContain("short and stout");
    expect(copy.detail).toBe("short and stout");
  });

  it("has copy for a failure that never reached the server", async () => {
    expect((await copyFor(new TypeError("Failed to fetch"))).reason).toMatch(
      /Check your connection/,
    );
  });

  it("reads from the catalog in the pseudo-locale", async () => {
    const copy = await copyFor(new APIError(404, "not_found", "x"), "en-XA");
    expect(copy.reason).not.toMatch(/^It doesn’t exist/);
  });
});
