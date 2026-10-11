import { describe, expect, it, vi } from "vitest";
import { renderHook } from "@testing-library/react";

import { AnnounceContext, useAnnounce } from "./use-announce";

describe("useAnnounce (CC-41)", () => {
  it("calls the provided announcer", () => {
    const announce = vi.fn();
    const { result } = renderHook(() => useAnnounce(), {
      wrapper: ({ children }) => (
        <AnnounceContext.Provider value={announce}>
          {children}
        </AnnounceContext.Provider>
      ),
    });
    result.current("Copied", { politeness: "polite" });
    expect(announce).toHaveBeenCalledWith("Copied", { politeness: "polite" });
  });

  it("throws in development outside the provider, naming it", () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() => renderHook(() => useAnnounce())).toThrow(/LiveRegionProvider/);
    error.mockRestore();
  });
});
