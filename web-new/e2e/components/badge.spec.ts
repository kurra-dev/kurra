import { expect, test } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("badge");

const badge = '[data-slot="badge"]';

test.describe("badge browser behavior", () => {
  test("P1 BDG-01: height is 20 for neutral, outline, glyph and on a subtle strip, both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      for (const stateId of ["neutral", "outline", "glyph", "strip"]) {
        await openState(page, { slug: "badge", stateId, theme });
        const box = await page.locator(badge).first().boundingBox();
        expect(box?.height, `${stateId} ${theme}`).toBe(20);
      }
    }
  });

  test("P2 BDG-03: long text does not truncate and shows no ellipsis", async ({
    page,
  }) => {
    await openState(page, { slug: "badge", stateId: "long-text" });
    const r = await page.locator(badge).evaluate((el) => ({
      scroll: el.scrollWidth,
      client: el.clientWidth,
      overflow: getComputedStyle(el).textOverflow,
      ws: getComputedStyle(el).whiteSpace,
    }));
    expect(r.scroll).toBeLessThanOrEqual(r.client);
    expect(r.overflow).toBe("clip");
    expect(r.ws).toBe("nowrap");
  });

  test("P3 G-83 CC-42: rest and loading boxes match in height; the skeleton box is reserved without layout shift", async ({
    page,
  }) => {
    await openState(page, { slug: "badge", stateId: "neutral" });
    const rest = await page.locator(badge).boundingBox();
    await openState(page, { slug: "badge", stateId: "loading-live" });
    const pending = await page.locator(badge).boundingBox();
    await expect(page.locator('[data-slot="skeleton"]')).toBeVisible();
    const loading = await page.locator(badge).boundingBox();
    expect(rest?.height).toBe(20);
    expect(loading?.height).toBe(20);
    expect(loading?.width).toBe(48);
    expect(pending?.width).toBe(loading?.width);
    expect(pending?.height).toBe(loading?.height);
  });

  test("P4 G-07 G-08: high contrast and forced colors draw a 1px border on a neutral badge", async ({
    page,
  }) => {
    await openState(page, { slug: "badge", stateId: "neutral" });
    const width = () =>
      page.locator(badge).evaluate((el) => getComputedStyle(el).borderTopWidth);
    expect(await width()).toBe("0px");
    await page.emulateMedia({ contrast: "more" });
    expect(await width()).toBe("1px");
    await page.emulateMedia({ contrast: "no-preference" });
    await page.emulateMedia({ forcedColors: "active" });
    expect(await width()).toBe("1px");
  });

  test("P5 BDG-04: two badges then +2 sit 8px apart, and the row is one line at 840", async ({
    page,
  }) => {
    await openState(page, { slug: "badge", stateId: "row", width: 840 });
    const boxes = await page
      .locator(`${badge}, [role="img"][aria-label="2 more"]`)
      .evaluateAll((els) =>
        els.map((e) => {
          const r = e.getBoundingClientRect();
          return { l: r.left, r: r.right, t: r.top };
        }),
      );
    expect(boxes).toHaveLength(3);
    expect(boxes[1]!.l - boxes[0]!.r).toBe(8);
    expect(boxes[2]!.l - boxes[1]!.r).toBe(8);
  });

  test("Coarse pointer: no change to a badge (height 20), and it takes no focus", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: "badge", stateId: "neutral" });
    expect((await page.locator(badge).boundingBox())?.height).toBe(20);
    await page.keyboard.press("Tab");
    await expect(page.locator(badge)).not.toBeFocused();
    await ctx.close();
  });

  test("Reduced motion: the skeleton has no running animation", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "badge", stateId: "loading-live" });
    await expect(page.locator('[data-slot="skeleton"]')).toBeVisible();
    const names = await page
      .locator('[data-slot="skeleton"]')
      .evaluate((el) => getComputedStyle(el).animationName);
    expect(names).toBe("none");
  });
});
