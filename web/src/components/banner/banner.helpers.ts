export type BannerTone = "info" | "warning" | "error";
export type BannerInsertion = "static" | "dynamic";
export type BannerRole = "region" | "status" | "alert";

export type BannerCandidate = {
  readonly id: string;
  readonly tone: BannerTone;
};

const RANK: Record<BannerTone, number> = { error: 2, warning: 1, info: 0 };

/** Pure (BNR-01). Severity error over warning over info; ties keep the earliest. */
export function mergeBanners<T extends BannerCandidate>(
  items: readonly T[],
): { readonly primary: T | null; readonly extraCount: number } {
  let primary: T | null = null;
  for (const item of items) {
    if (primary === null || RANK[item.tone] > RANK[primary.tone])
      primary = item;
  }
  return { primary, extraCount: Math.max(0, items.length - 1) };
}

/** Pure (BNR-07). */
export function bannerRole(
  tone: BannerTone,
  insertion: BannerInsertion,
): BannerRole {
  if (insertion === "static") return "region";
  return tone === "error" ? "alert" : "status";
}
