import { useEffect, type ReactNode } from "react";

/**
 * Harness scaffolding: the 300 ms delay (LDG-01) hides every indicator right after mount, so the gallery
 * holds `window.__KURRA_READY__` back until the delay has elapsed, then lets the harness signal ready.
 */
export function Settled({
  children,
  ms = 350,
}: {
  children: ReactNode;
  ms?: number;
}) {
  useEffect(() => {
    const w = window as { __KURRA_READY__?: boolean };
    const original = Object.getOwnPropertyDescriptor(w, "__KURRA_READY__");
    let wanted = w.__KURRA_READY__ === true;
    let elapsed = false;
    Object.defineProperty(w, "__KURRA_READY__", {
      configurable: true,
      get: () => (wanted && elapsed ? true : undefined),
      set: (v: boolean) => {
        wanted = v;
      },
    });
    const timer = setTimeout(() => {
      elapsed = true;
    }, ms);
    return () => {
      clearTimeout(timer);
      delete (w as Record<string, unknown>)["__KURRA_READY__"];
      if (original) Object.defineProperty(w, "__KURRA_READY__", original);
    };
  }, [ms]);
  return (
    <>
      {/* Static frame: mask boxes are measured before Playwright cancels animations, and a rotated box overshoots. */}
      <style>{`[data-slot="spinner"] > svg { animation: none !important; }`}</style>
      {children}
    </>
  );
}
