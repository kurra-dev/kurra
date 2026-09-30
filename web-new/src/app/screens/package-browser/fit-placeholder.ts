import { useEffect, useState, type RefObject } from "react";

/** Whether `text` fits `available` px in `font` (canvas measurement); true when it cannot be measured (jsdom). */
export function textFits(text: string, font: string, available: number) {
  try {
    const ctx = document.createElement("canvas").getContext("2d");
    if (!ctx) return true;
    ctx.font = font;
    const width = ctx.measureText(text).width;
    return width === 0 || width <= available;
  } catch {
    return true;
  }
}

/** The first candidate that fits the input's content box; the last one is the floor. Re-checks on resize. */
export function pickPlaceholder(
  input: HTMLInputElement,
  candidates: readonly string[],
): string {
  const style = getComputedStyle(input);
  const pad =
    parseFloat(style.paddingLeft || "0") +
    parseFloat(style.paddingRight || "0");
  const available = input.clientWidth - pad;
  const font = `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
  if (available <= 0) return candidates[0] ?? "";
  return (
    candidates.find((c) => textFits(c, font, available)) ??
    candidates[candidates.length - 1] ??
    ""
  );
}

/**
 * Picks the longest placeholder that is not clipped by the input (the search-field `messages` override keeps
 * the component itself unchanged). `host` contains the input; candidates run from longest to shortest.
 */
export function useFittingPlaceholder(
  host: RefObject<HTMLElement | null>,
  candidates: readonly string[],
): string {
  const [value, setValue] = useState(candidates[0] ?? "");
  const key = candidates.join("\u0000");
  useEffect(() => {
    const el = host.current;
    const input = el?.querySelector<HTMLInputElement>("input");
    if (!el || !input) return;
    const list = key.split("\u0000");
    const update = () => setValue(pickPlaceholder(input, list));
    update();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(update);
    ro.observe(input);
    void document.fonts?.ready.then(update);
    return () => ro.disconnect();
  }, [host, key]);
  return value;
}
