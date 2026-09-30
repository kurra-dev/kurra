// Owned 24-unit paths for the cache-state glyphs (ICN-12 step 2): lucide has no half-filled
// circle. Geometry is the specimen's 16-unit sprite scaled by 1.5, so silhouettes match it.
// `hit` and `stale` are the only filled non-ecosystem glyphs (ICN-02).
export type CacheState = "hit" | "miss" | "stale";

export type CacheStateShape = {
  meaning: string;
  shapes: readonly CacheStateShapeNode[];
};
export type CacheStateShapeNode =
  | {
      kind: "circle";
      r: number;
      fill: "none" | "currentColor";
      stroke: boolean;
    }
  | { kind: "path"; d: string; fill: "currentColor" };

export const CACHE_STATE_SHAPES: Record<CacheState, CacheStateShape> = {
  hit: {
    meaning: "served from cache",
    shapes: [{ kind: "circle", r: 7.5, fill: "currentColor", stroke: false }],
  },
  miss: {
    meaning: "not in cache",
    shapes: [{ kind: "circle", r: 6.375, fill: "none", stroke: true }],
  },
  stale: {
    meaning: "cached but past its freshness window",
    shapes: [
      { kind: "circle", r: 6.375, fill: "none", stroke: true },
      {
        kind: "path",
        d: "M12 5.625a6.375 6.375 0 0 1 0 12.75z",
        fill: "currentColor",
      },
    ],
  },
};
