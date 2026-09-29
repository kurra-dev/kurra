/* eslint-disable kurra/sticky-allowlist -- the strings name the mechanisms, they are not classes */
import { expect, type Page } from "@playwright/test";

import {
  FIXED_BOTTOM_BAR_LIMIT,
  STICKY_BUDGET_PERCENT,
} from "./floating-actions";

export type StickyBudgetReport = {
  viewportHeight: number;
  stuckHeight: number;
  bottomBars: number;
  fixedOutsideRoot: string[];
};

/** Reads the page for FAB-04, FAB-05 and FAB-07; the toast region is fixed only in the overlay stack root. */
export async function readStickyBudget(
  page: Page,
): Promise<StickyBudgetReport> {
  return page.evaluate(() => {
    const vh = window.innerHeight;
    const stuck: Element[] = [];
    const fixedOutside: string[] = [];
    const rootOf = (el: Element) => el.closest("[data-overlay-root]");
    for (const el of document.querySelectorAll("*")) {
      const cs = getComputedStyle(el);
      if (cs.display === "none") continue;
      if (cs.position === "sticky") {
        const r = el.getBoundingClientRect();
        // Only a region that is pinned to a viewport edge right now counts against the budget.
        if (r.height > 0 && (r.top <= 0 || r.bottom >= vh)) stuck.push(el);
      }
      if (cs.position === "fixed") {
        if (rootOf(el)) continue;
        fixedOutside.push(
          el.getAttribute("data-slot") ?? el.tagName.toLowerCase(),
        );
      }
    }
    const height = stuck.reduce(
      (sum, el) => sum + el.getBoundingClientRect().height,
      0,
    );
    const bars = document.querySelectorAll(
      '[data-slot="bulk-bar"][data-variant="bottom"], [data-slot="form-layout-footer"]',
    ).length;
    return {
      viewportHeight: vh,
      stuckHeight: height,
      bottomBars: bars,
      fixedOutsideRoot: fixedOutside,
    };
  });
}

export async function expectStickyBudget(page: Page): Promise<void> {
  const report = await readStickyBudget(page);
  expect(report.stuckHeight).toBeLessThanOrEqual(
    (report.viewportHeight * STICKY_BUDGET_PERCENT) / 100,
  );
  expect(report.bottomBars).toBeLessThanOrEqual(FIXED_BOTTOM_BAR_LIMIT);
  expect(report.fixedOutsideRoot).toEqual([]);
}
