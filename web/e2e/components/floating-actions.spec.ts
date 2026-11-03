import { execFileSync } from "node:child_process";

import { expect, test, type Page } from "@playwright/test";

import { expectStickyBudget } from "../../src/components/floating-actions/expect-sticky-budget";
import {
  FIXED_BOTTOM_BAR_LIMIT,
  STICKY_BUDGET_PERCENT,
} from "../../src/components/floating-actions";
import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("floating-actions");

const SLUG = "floating-actions";
const rows = '[data-fixture="row"] input[type="checkbox"]';
const bar = '[data-slot="bulk-bar"]';

async function live(
  page: Page,
  size: { width: number; height: number },
  theme: "light" | "dark" = "light",
) {
  await page.setViewportSize(size);
  await openState(page, {
    slug: SLUG,
    stateId: "live",
    theme,
    width: size.width,
  });
}

const pick = async (page: Page, n: number) => {
  for (let i = 0; i < n; i++) await page.locator(rows).nth(i).check();
};

const fixedOutsideRoot = (page: Page) =>
  page.evaluate(() =>
    [...document.querySelectorAll("*")]
      .filter(
        (el) =>
          getComputedStyle(el).position === "fixed" &&
          !el.closest("[data-overlay-root]"),
      )
      .map((el) => el.tagName.toLowerCase()),
  );

test.describe("floating-actions browser behavior", () => {
  for (const width of [320, 390, 1280]) {
    test(`P1 FAB-01 FAB-02 [visual] ${width}: no fixed element outside the overlay root and nothing pinned at a viewport corner`, async ({
      page,
    }) => {
      await live(page, { width, height: 800 });
      await pick(page, 3);
      expect(await fixedOutsideRoot(page)).toEqual([]);
      const corners = await page.evaluate(() => {
        const w = window.innerWidth;
        const h = window.innerHeight;
        return [
          [w - 24, h - 24],
          [24, h - 24],
          [w - 24, 24],
        ].map(([x, y]) => {
          const el = document.elementFromPoint(x!, y!);
          const cs = el ? getComputedStyle(el) : null;
          const btn = el?.closest("button, a, [role=button]");
          return {
            pinned:
              btn !== null &&
              !!btn &&
              ["fixed", "sticky"].includes(getComputedStyle(btn).position) &&
              parseFloat(getComputedStyle(btn).borderTopLeftRadius) >=
                btn.getBoundingClientRect().height / 2 &&
              btn.getBoundingClientRect().width < 72,
            tag: cs ? el!.tagName : "",
          };
        });
      });
      expect(corners.filter((c) => c.pinned)).toEqual([]);
    });
  }

  for (const size of [
    { width: 1366, height: 600 },
    { width: 844, height: 390 },
    { width: 1280, height: 800 },
  ]) {
    test(`P2 FAB-04 [viewport] ${size.width}x${size.height}: 3 selected keeps stuck height within ${STICKY_BUDGET_PERCENT}% and at most ${FIXED_BOTTOM_BAR_LIMIT} bottom bar`, async ({
      page,
    }) => {
      await live(page, size);
      await pick(page, 3);
      await expect(page.locator(bar)).toHaveCount(1);
      await expectStickyBudget(page);
      const share = await page.evaluate(() => {
        const b = document.querySelector('[data-slot="bulk-bar"]')!;
        return b.getBoundingClientRect().height / window.innerHeight;
      });
      expect(share).toBeLessThanOrEqual(STICKY_BUDGET_PERCENT / 100);
      const bars = await page
        .locator('[data-slot="bulk-bar"], [data-slot="form-layout-footer"]')
        .count();
      expect(bars).toBeLessThanOrEqual(FIXED_BOTTOM_BAR_LIMIT);
    });
  }

  test("P3 FAB-04 FAB-06 [viewport][visual]: the bar is absent at 0 selected; with the bar shown the last row scrolls fully clear above it", async ({
    page,
  }) => {
    await live(page, { width: 1280, height: 800 });
    await expect(page.locator(bar)).toHaveCount(0);
    await pick(page, 3);
    await expect(page.locator(bar)).toHaveCount(1);
    const geometry = await page.evaluate(() => {
      const scope = document.querySelector<HTMLElement>(
        '[data-fixture="scope"]',
      )!;
      scope.scrollTop = scope.scrollHeight;
      const all = document.querySelectorAll('[data-fixture="row"]');
      const last = all[all.length - 1]!.getBoundingClientRect();
      const b = document
        .querySelector('[data-slot="bulk-bar"]')!
        .getBoundingClientRect();
      return { lastBottom: last.bottom, barTop: b.top };
    });
    expect(geometry.lastBottom).toBeLessThanOrEqual(geometry.barTop + 0.5);
  });

  test("P4 FAB-05 FAB-07 [viewport]: at 844x390 the bar overlays and does not push, adds the safe-area inset, and no rule sizes an element with vh", async ({
    page,
  }) => {
    await live(page, { width: 844, height: 390 });
    const top = () =>
      page.evaluate(() => {
        const s = document.querySelector('[data-fixture="scope"]')!;
        const first = document.querySelector('[data-fixture="row"]')!;
        return (
          first.getBoundingClientRect().top - s.getBoundingClientRect().top
        );
      });
    const before = await top();
    await pick(page, 1);
    await expect(page.locator(bar)).toHaveCount(1);
    expect(await top()).toBe(before);
    expect(
      await page.locator(bar).evaluate((el) => getComputedStyle(el).position),
    ).toBe("sticky");

    const padding = (inset: string) =>
      page.evaluate((v) => {
        document.documentElement.style.setProperty("--safe-b", v);
        const el = document.querySelector('[data-slot="bulk-bar"]')!;
        return parseFloat(getComputedStyle(el).paddingBottom);
      }, inset);
    const none = await padding("0px");
    const withInset = await padding("34px");
    expect(withInset - none).toBeCloseTo(34, 0);

    const vhRules = await page.evaluate(() => {
      const hits: string[] = [];
      const props = ["height", "minHeight", "maxHeight"] as const;
      for (const sheet of document.styleSheets) {
        let list: CSSRuleList;
        try {
          list = sheet.cssRules;
        } catch {
          continue;
        }
        const walk = (rules: CSSRuleList) => {
          for (const rule of rules) {
            if (rule instanceof CSSStyleRule) {
              for (const p of props) {
                if (/\d(?:\.\d+)?l?vh\b/.test(rule.style[p])) {
                  let used: boolean;
                  try {
                    used = document.querySelector(rule.selectorText) !== null;
                  } catch {
                    used = false;
                  }
                  if (used) hits.push(`${rule.selectorText} ${p}`);
                }
              }
            } else if ("cssRules" in rule) {
              walk((rule as CSSGroupingRule).cssRules);
            }
          }
        };
        walk(list);
      }
      return hits;
    });
    expect(vhRules).toEqual([]);
  });

  test("P4 FAB-07 [viewport]: at 844x390 the page header is not sticky", async ({
    page,
  }) => {
    await live(page, { width: 844, height: 390 });
    const positions = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          '[data-fixture="header"], [data-fixture="header"] *',
        ),
      ]
        .map((el) => getComputedStyle(el).position)
        .filter((p) => p === "sticky" || p === "fixed"),
    );
    expect(positions).toEqual([]);
  });

  test("P5 G-32 [visual]: reduced motion, the bar appears with no translation at any sampled time", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await live(page, { width: 844, height: 800 });
    await page.locator(rows).nth(0).check();
    const samples = await page.evaluate(async () => {
      const out: string[] = [];
      for (let i = 0; i < 6; i++) {
        const el = document.querySelector('[data-slot="bulk-bar"]');
        if (el) out.push(getComputedStyle(el).transform);
        await new Promise((r) => requestAnimationFrame(r));
      }
      return out;
    });
    expect(samples.length).toBeGreaterThan(0);
    for (const t of samples)
      expect(t).toMatch(/^(none|matrix\(1, 0, 0, 1, 0, 0\))$/);
  });

  test("P6 G-31 [keyboard]: Tab goes through the table rows first, then the bulk bar, and the bar is not a trap", async ({
    page,
  }) => {
    await live(page, { width: 1280, height: 800 });
    await pick(page, 1);
    const order = await page.evaluate(() => {
      const r = [...document.querySelectorAll('[data-fixture="row"] input')];
      const b = document.querySelector('[data-slot="bulk-bar"]')!;
      return (
        r[r.length - 1]!.compareDocumentPosition(b) &
        Node.DOCUMENT_POSITION_FOLLOWING
      );
    });
    expect(order).toBeTruthy();
    await page.locator(rows).last().focus();
    await page.keyboard.press("Tab");
    expect(
      await page.evaluate(
        () =>
          document.activeElement?.closest('[data-slot="bulk-bar"]') !== null,
      ),
    ).toBe(true);
    for (let i = 0; i < 6; i++) await page.keyboard.press("Tab");
    expect(
      await page.evaluate(
        () =>
          document.activeElement?.closest('[data-slot="bulk-bar"]') === null,
      ),
    ).toBe(true);
  });

  test("P7 FAB-08 [visual]: with a bar present, an open dialog is above it (elementFromPoint at the bar is not the bar)", async ({
    page,
  }) => {
    await live(page, { width: 1280, height: 800 });
    await pick(page, 2);
    await page.getByRole("button", { name: "Open dialog" }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    const hit = await page.evaluate(() => {
      const b = document.querySelector('[data-slot="bulk-bar"]')!;
      const r = b.getBoundingClientRect();
      const el = document.elementFromPoint(
        r.left + r.width / 2,
        r.top + r.height / 2,
      );
      return {
        inBar: el !== null && b.contains(el),
        inLayer: el !== null && el.closest("[data-overlay-root]") !== null,
      };
    });
    expect(hit.inBar).toBe(false);
    expect(hit.inLayer).toBe(true);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 FAB-01 [axe] ${theme}: no violations in the live scene with the bar shown`, async ({
      page,
    }) => {
      await live(page, { width: 1280, height: 800 }, theme);
      await pick(page, 2);
      await expectNoAxeViolations(page);
    });
  }

  for (const width of [360, 1280]) {
    test(`P9 FAB-03 [visual] ${width}: the header primary is visible; at 360 it sits beneath the title`, async ({
      page,
    }) => {
      await live(page, { width, height: 800 });
      const primary = page.getByRole("button", { name: "Add upstream" });
      await expect(primary).toBeVisible();
      const geometry = await page.evaluate(() => {
        const h = document.querySelector('[data-fixture="header"]')!;
        const title = h.querySelector("h1, h2, [data-slot*='title']")!;
        const btn = [...h.querySelectorAll("button")].find((b) =>
          b.textContent?.includes("Add upstream"),
        )!;
        const t = title.getBoundingClientRect();
        const b = btn.getBoundingClientRect();
        return {
          titleBottom: t.bottom,
          btnTop: b.top,
          btnLeft: b.left,
          titleLeft: t.left,
        };
      });
      if (width === 360) {
        expect(geometry.btnTop).toBeGreaterThanOrEqual(
          geometry.titleBottom - 0.5,
        );
      } else {
        expect(geometry.btnLeft).toBeGreaterThan(geometry.titleLeft);
      }
      expect(await fixedOutsideRoot(page)).toEqual([]);
    });
  }

  test("P10 FAB-02 [lint]: repository lint reports no fixed or viewport-height violation", async () => {
    test.setTimeout(240_000);
    const run = () =>
      execFileSync("npx", ["eslint", "src"], {
        encoding: "utf8",
        cwd: process.cwd(),
        stdio: "pipe",
      });
    expect(() => run()).not.toThrow();
  });
});
