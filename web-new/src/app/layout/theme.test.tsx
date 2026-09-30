import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useTheme } from "./theme";

// Node's experimental localStorage global shadows jsdom's, so bring a plain in-memory one.
function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() {
      return data.size;
    },
    clear: () => data.clear(),
    getItem: (k) => data.get(k) ?? null,
    key: (i) => [...data.keys()][i] ?? null,
    removeItem: (k) => void data.delete(k),
    setItem: (k, v) => void data.set(k, String(v)),
  };
}

describe("useTheme", () => {
  beforeEach(() => {
    vi.stubGlobal("localStorage", memoryStorage());
    document.documentElement.removeAttribute("data-theme");
  });
  afterEach(() => vi.unstubAllGlobals());

  it("follows the system until a choice is stored, and system clears the choice", () => {
    const { result } = renderHook(() => useTheme());
    expect(result.current.preference).toBe("system");
    act(() => result.current.setPreference("dark"));
    expect(result.current.preference).toBe("dark");
    expect(result.current.theme).toBe("dark");
    expect(localStorage.getItem("kurra-theme")).toBe("dark");
    expect(document.documentElement.getAttribute("data-theme")).toBe("dark");
    act(() => result.current.setPreference("system"));
    expect(localStorage.getItem("kurra-theme")).toBeNull();
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
  });

  it("toggle flips the shown theme to an explicit choice", () => {
    const { result } = renderHook(() => useTheme());
    const before = result.current.theme;
    act(() => result.current.toggleTheme());
    expect(result.current.theme).toBe(before === "dark" ? "light" : "dark");
    expect(result.current.preference).toBe(result.current.theme);
  });

  it("a change in one instance (the Account page) reaches another (the account menu)", () => {
    const menu = renderHook(() => useTheme());
    const page = renderHook(() => useTheme());
    act(() => page.result.current.setPreference("light"));
    expect(menu.result.current.preference).toBe("light");
    expect(menu.result.current.theme).toBe("light");
  });
});
