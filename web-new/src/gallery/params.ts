import type { Density, Pointer, Theme } from "./types";

/** URL contract of the harness. `/?c=<slug>&s=<stateId>&theme=&w=&density=&pointer=` renders exactly one state. */
export type HarnessParams = {
  c: string | null;
  s: string | null;
  theme: Theme;
  w: number;
  density: Density;
  pointer: Pointer;
  /** Cell width in px, from the reference capture: reproduces the specimen grid cell. Optional. */
  cw: number | null;
  /** Stage height; under 500 sets data-short on the stage like the specimen's viewport simulator. */
  h: number | null;
  /** Locale to render in (`en-XA` for the pseudo-locale); null is the source locale. */
  locale: string | null;
  /** Show the specimen `.lbl` text (hidden by default so screenshots match the reference). */
  lbl: boolean;
};

const num = (v: string | null): number | null => {
  if (v === null || v === "") return null;
  const n = Number(v);
  return Number.isFinite(n) ? n : null;
};

export function readParams(
  search: string = window.location.search,
): HarnessParams {
  const q = new URLSearchParams(search);
  const theme = q.get("theme") === "dark" ? "dark" : "light";
  const density = q.get("density") === "compact" ? "compact" : "comfortable";
  const pointer = q.get("pointer") === "coarse" ? "coarse" : "fine";
  return {
    c: q.get("c"),
    s: q.get("s"),
    theme,
    w: num(q.get("w")) ?? 840,
    density,
    pointer,
    cw: num(q.get("cw")),
    h: num(q.get("h")),
    locale: q.get("locale") || null,
    lbl: q.get("lbl") === "1",
  };
}

export function harnessUrl(
  p: Partial<HarnessParams> & { c: string; s?: string },
): string {
  const q = new URLSearchParams();
  q.set("c", p.c);
  if (p.s) q.set("s", p.s);
  if (p.theme) q.set("theme", p.theme);
  if (p.w) q.set("w", String(p.w));
  if (p.density) q.set("density", p.density);
  if (p.pointer) q.set("pointer", p.pointer);
  if (p.cw) q.set("cw", String(p.cw));
  if (p.h) q.set("h", String(p.h));
  if (p.locale) q.set("locale", p.locale);
  if (p.lbl) q.set("lbl", "1");
  return `/?${q.toString()}`;
}
