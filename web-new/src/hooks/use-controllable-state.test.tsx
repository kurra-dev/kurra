import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";

import { resetWarnOnce } from "./dev";
import { useControllableState } from "./use-controllable-state";

beforeEach(() => resetWarnOnce());

describe("useControllableState (CC-22)", () => {
  it("uncontrolled: starts from defaultValue, updates, and reports changes", () => {
    const onChange = vi.fn();
    const { result } = renderHook(() =>
      useControllableState<string | null>({
        defaultValue: "a",
        fallback: null,
        onChange,
      }),
    );
    expect(result.current[0]).toBe("a");
    act(() => result.current[1]("b"));
    expect(result.current[0]).toBe("b");
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith("b");
  });

  it("uses the fallback when neither value nor default is given", () => {
    const { result } = renderHook(() =>
      useControllableState<string | null>({ fallback: null }),
    );
    expect(result.current[0]).toBeNull();
  });

  it("controlled: follows value, does not change on its own, reports the request", () => {
    const onChange = vi.fn();
    const { result, rerender } = renderHook(
      ({ value }) =>
        useControllableState<string | null>({
          value,
          fallback: null,
          onChange,
        }),
      { initialProps: { value: "a" as string | null } },
    );
    act(() => result.current[1]("b"));
    expect(result.current[0]).toBe("a");
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith("b");
    rerender({ value: "b" });
    expect(result.current[0]).toBe("b");
  });

  it("treats null as a controlled value", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const { result } = renderHook(() =>
      useControllableState<string | null>({
        value: null,
        defaultValue: "x",
        fallback: null,
      }),
    );
    expect(result.current[0]).toBeNull();
    warn.mockRestore();
  });

  it("does not report a no-op change and supports updater functions", () => {
    const onChange = vi.fn();
    const { result } = renderHook(() =>
      useControllableState({ defaultValue: 1, fallback: 0, onChange }),
    );
    act(() => result.current[1](1));
    expect(onChange).not.toHaveBeenCalled();
    act(() => result.current[1]((n) => n + 1));
    expect(result.current[0]).toBe(2);
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith(2);
  });

  it("controlled (with an applying parent) and uncontrolled produce the same callback sequence", () => {
    const seqControlled: number[] = [];
    const seqUncontrolled: number[] = [];
    const c = renderHook(() => {
      const [value, setValue] = useState(0);
      const [v, set] = useControllableState({
        value,
        fallback: 0,
        onChange: (n: number) => {
          seqControlled.push(n);
          setValue(n);
        },
      });
      return { v, set };
    });
    const u = renderHook(() =>
      useControllableState({
        defaultValue: 0,
        fallback: 0,
        onChange: (n: number) => seqUncontrolled.push(n),
      }),
    );
    for (const n of [1, 2, 2, 3]) {
      act(() => c.result.current.set(n));
      act(() => u.result.current[1](n));
    }
    expect(seqControlled).toEqual([1, 2, 3]);
    expect(seqUncontrolled).toEqual([1, 2, 3]);
    expect(c.result.current.v).toBe(u.result.current[0]);
  });

  it("a refused controlled change does not swallow the next identical request", () => {
    const seen: boolean[] = [];
    const { result } = renderHook(() =>
      useControllableState({
        value: true,
        fallback: false,
        onChange: (n: boolean) => seen.push(n),
      }),
    );
    act(() => result.current[1](false));
    act(() => result.current[1](false));
    expect(seen).toEqual([false, false]);
    expect(result.current[0]).toBe(true);
  });

  it("warns once in dev when both value and defaultValue are given", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const { rerender } = renderHook(() =>
      useControllableState({
        value: 1,
        defaultValue: 2,
        fallback: 0,
        name: "open",
      }),
    );
    rerender();
    expect(warn).toHaveBeenCalledTimes(1);
    expect(warn.mock.calls[0]?.[0]).toContain("open");
    warn.mockRestore();
  });
});
