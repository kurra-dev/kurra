import { describe, expect, it, vi } from "vitest";
import { renderHook } from "@testing-library/react";

import { useUnavailable } from "./use-unavailable";

describe("useUnavailable (CC-27)", () => {
  it("is inert without a reason", () => {
    const { result } = renderHook(() => useUnavailable(undefined));
    const event = { preventDefault: vi.fn() };
    expect(result.current.blocked).toBe(false);
    expect(result.current.attrs).toEqual({});
    expect(result.current.block(event)).toBe(false);
    expect(event.preventDefault).not.toHaveBeenCalled();
  });

  it("marks aria-disabled, data-disabled and data-unavailable and blocks activation", () => {
    const { result } = renderHook(() =>
      useUnavailable({ reason: "Requires registries:admin" }),
    );
    const event = { preventDefault: vi.fn() };
    expect(result.current.blocked).toBe(true);
    expect(result.current.reason).toBe("Requires registries:admin");
    expect(result.current.attrs).toEqual({
      "aria-disabled": true,
      "data-disabled": "",
      "data-unavailable": "",
    });
    expect(result.current.block(event)).toBe(true);
    expect(event.preventDefault).toHaveBeenCalledOnce();
  });

  it("disabled alone sets data-disabled only, and a non-string reason has no text", () => {
    const off = renderHook(() => useUnavailable(undefined, true));
    expect(off.result.current.attrs).toEqual({ "data-disabled": "" });
    const node = renderHook(() =>
      useUnavailable({ reason: <b>Requires scope</b> }),
    );
    expect(node.result.current.reason).toBeUndefined();
  });
});
