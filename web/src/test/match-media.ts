import { act } from "@testing-library/react";
import { vi } from "vitest";

type Listener = () => void;

/**
 * Controllable window.matchMedia. `set(query, matches)` flips one query and notifies
 * subscribers; unknown queries do not match. Returns a restore function.
 */
export function mockMatchMedia(initial: Record<string, boolean> = {}) {
  const state = new Map(Object.entries(initial));
  const listeners = new Map<string, Set<Listener>>();
  const original = window.matchMedia;

  window.matchMedia = vi.fn((query: string) => ({
    get matches() {
      return state.get(query) ?? false;
    },
    media: query,
    onchange: null,
    addEventListener: (_: string, fn: Listener) => {
      if (!listeners.has(query)) listeners.set(query, new Set());
      listeners.get(query)?.add(fn);
    },
    removeEventListener: (_: string, fn: Listener) =>
      listeners.get(query)?.delete(fn),
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;

  return {
    set(query: string, matches: boolean) {
      state.set(query, matches);
      act(() => listeners.get(query)?.forEach((fn) => fn()));
    },
    restore() {
      window.matchMedia = original;
    },
  };
}
