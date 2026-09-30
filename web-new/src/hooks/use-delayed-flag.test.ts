import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";

import {
  LOADING_DELAY_MS,
  LOADING_MIN_MS,
  useDelayedFlag,
} from "./use-delayed-flag";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

const advance = (ms: number) => act(() => vi.advanceTimersByTime(ms));

describe("useDelayedFlag (G-62, CC-42)", () => {
  it("uses 300 ms and 500 ms by default", () => {
    expect(LOADING_DELAY_MS).toBe(300);
    expect(LOADING_MIN_MS).toBe(500);
  });

  it("is hidden at 299 ms and shown at 300 ms", () => {
    const { result } = renderHook(() => useDelayedFlag(true));
    advance(299);
    expect(result.current).toBe(false);
    advance(1);
    expect(result.current).toBe(true);
  });

  it("never shows when active falls before the delay", () => {
    const { result, rerender } = renderHook(
      ({ active }) => useDelayedFlag(active),
      {
        initialProps: { active: true },
      },
    );
    advance(200);
    rerender({ active: false });
    advance(1000);
    expect(result.current).toBe(false);
  });

  it("stays shown for the minimum after active falls", () => {
    const { result, rerender } = renderHook(
      ({ active }) => useDelayedFlag(active),
      {
        initialProps: { active: true },
      },
    );
    advance(300);
    expect(result.current).toBe(true);
    advance(100);
    rerender({ active: false });
    advance(399);
    expect(result.current).toBe(true);
    advance(1);
    expect(result.current).toBe(false);
  });

  it("hides immediately when the minimum has already elapsed", () => {
    const { result, rerender } = renderHook(
      ({ active }) => useDelayedFlag(active),
      {
        initialProps: { active: true },
      },
    );
    advance(300 + 600);
    expect(result.current).toBe(true);
    rerender({ active: false });
    advance(0);
    expect(result.current).toBe(false);
  });

  it("stays shown when active returns during the minimum window", () => {
    const { result, rerender } = renderHook(
      ({ active }) => useDelayedFlag(active),
      {
        initialProps: { active: true },
      },
    );
    advance(300);
    rerender({ active: false });
    advance(100);
    rerender({ active: true });
    advance(2000);
    expect(result.current).toBe(true);
  });

  it("honors custom delay and min", () => {
    const { result } = renderHook(() =>
      useDelayedFlag(true, { delay: 50, min: 10 }),
    );
    advance(49);
    expect(result.current).toBe(false);
    advance(1);
    expect(result.current).toBe(true);
  });
});
