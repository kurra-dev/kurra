import { useSyncExternalStore } from "react";

// CC-33: media conditions are read in JavaScript ONLY to switch behavior, never
// styling. Client-only app: no server snapshot beyond `false`.

function subscribeTo(query: string) {
  return (onChange: () => void) => {
    if (
      typeof window === "undefined" ||
      typeof window.matchMedia !== "function"
    )
      return () => {};
    const mql = window.matchMedia(query);
    mql.addEventListener("change", onChange);
    return () => mql.removeEventListener("change", onChange);
  };
}

function snapshotOf(query: string): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function")
    return false;
  return window.matchMedia(query).matches;
}

/** Subscribe to a CSS media query. Behavior switches only (CC-33). */
export function useMediaQuery(query: string): boolean {
  return useSyncExternalStore(
    (onChange) => subscribeTo(query)(onChange),
    () => snapshotOf(query),
    () => false,
  );
}

/** `(pointer: coarse)`: touch. Drives the native select, tooltip touch behavior, sheet presentation. */
export function useCoarsePointer(): boolean {
  return useMediaQuery("(pointer: coarse)");
}

/** `(pointer: fine) and (hover: hover)`: the condition under which a Kbd hint may show (R-34). */
export function useFinePointer(): boolean {
  return useMediaQuery("(pointer: fine) and (hover: hover)");
}

/** `(prefers-reduced-motion: reduce)`: skip programmatic scroll animation. CSS handles the rest via tokens. */
export function useReducedMotion(): boolean {
  return useMediaQuery("(prefers-reduced-motion: reduce)");
}
