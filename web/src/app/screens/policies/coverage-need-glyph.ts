import type { IconName } from "@/components/icon";

import type { CoverageNeed } from "../../lib/control-coverage";

/**
 * The glyph that stands for a need in the coverage table, and in the legend under it. The enterprise build is a need of
 * hosted checks, which this table does not list, so it has no glyph here: a test fails if the table ever shows a need that
 * has none.
 */
export const NEED_GLYPH: Record<CoverageNeed, IconName | undefined> = {
  keys: "key",
  public_upstream: "globe",
  enterprise: undefined,
};
