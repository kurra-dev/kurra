import { afterEach, describe, expect, it } from "vitest";
import { renderHook } from "@testing-library/react";

import { mockMatchMedia } from "@/test/match-media";

import {
  useCoarsePointer,
  useFinePointer,
  useMediaQuery,
  useReducedMotion,
} from "./media";

let media: ReturnType<typeof mockMatchMedia>;
afterEach(() => media?.restore());

describe("media hooks (CC-33)", () => {
  it("useMediaQuery reads the current match and follows changes", () => {
    media = mockMatchMedia({ "(min-width: 10px)": true });
    const { result } = renderHook(() => useMediaQuery("(min-width: 10px)"));
    expect(result.current).toBe(true);
    media.set("(min-width: 10px)", false);
    expect(result.current).toBe(false);
  });

  it("useCoarsePointer follows (pointer: coarse)", () => {
    media = mockMatchMedia();
    const { result } = renderHook(() => useCoarsePointer());
    expect(result.current).toBe(false);
    media.set("(pointer: coarse)", true);
    expect(result.current).toBe(true);
  });

  it("useFinePointer needs a fine pointer that can hover", () => {
    media = mockMatchMedia({ "(pointer: fine) and (hover: hover)": true });
    const { result } = renderHook(() => useFinePointer());
    expect(result.current).toBe(true);
    media.set("(pointer: fine) and (hover: hover)", false);
    expect(result.current).toBe(false);
  });

  it("useReducedMotion follows prefers-reduced-motion", () => {
    media = mockMatchMedia({ "(prefers-reduced-motion: reduce)": true });
    const { result } = renderHook(() => useReducedMotion());
    expect(result.current).toBe(true);
  });
});
