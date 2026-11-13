import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { expectNoAxeViolations } from "../support/visual";

const SLUG = "diff-view";

// Browser cases.
const open = async (
  page: Page,
  stateId: string,
  { vp = 1200, theme = "light" }: { vp?: number; theme?: string } = {},
) => {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, theme, w: String(vp + 32), density: "comfortable", pointer: "fine", cw: String(vp) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
};
const root = (page: Page) => page.locator('[data-slot="diff-view"]');
const setRootWidth = async (page: Page, px: number) => {
  await root(page).evaluate((el, w) => (el.style.width = `${w}px`), px);
  await page.evaluate(
    () =>
      new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))),
  );
};

test.describe("diff-view browser cases", () => {
  test("P1 DIF-06 [viewport]: split from 720, unified below; diffstat squares hide under 480", async ({
    page,
  }) => {
    await open(page, "toolbar");
    const squares = page.locator(
      '[data-slot="diff-view-stat"] [aria-hidden="true"]',
    );
    for (const [w, layout, cols, sq] of [
      [479, "unified", 4, false],
      [480, "unified", 4, true],
      [719, "unified", 4, true],
      [720, "split", 6, true],
      [959, "split", 6, true],
      [960, "split", 6, true],
    ] as const) {
      await setRootWidth(page, w);
      await expect(root(page), `${w}`).toHaveAttribute("data-layout", layout);
      expect(
        await page
          .locator('[data-slot="diff-view-line"]')
          .first()
          .locator("td")
          .count(),
        `${w} columns`,
      ).toBe(cols);
      expect(await squares.isVisible(), `${w} squares`).toBe(sq);
      // The +N -N text stays at every width.
      await expect(page.getByText("+3 -3")).toBeVisible();
      // Split is disabled, not hidden, below 720.
      await expect(page.getByRole("radio", { name: "Split" })).toBeVisible();
      expect(
        await page.getByRole("radio", { name: "Split" }).isDisabled(),
      ).toBe(w < 720);
    }
  });

  test("P2 DIF-05 [viewport]: long lines scroll inside the region at 320 and 200 percent, never the page", async ({
    browser,
  }) => {
    for (const scale of [1, 2]) {
      const ctx = await browser.newContext({
        viewport: { width: 320, height: 800 },
        deviceScaleFactor: scale,
      });
      const page = await ctx.newPage();
      // A 200 percent zoom of a 640px window is a 320 css px viewport at scale 2; the stage is 318 wide.
      await open(page, "long-lines", { vp: 286 });
      const region = page.locator('[data-slot="diff-view-region"]');
      const m = await region.evaluate((el) => ({
        scroll: el.scrollWidth,
        client: el.clientWidth,
        doc: document.documentElement.scrollWidth,
        win: window.innerWidth,
      }));
      expect(m.scroll, `region scrolls at x${scale}`).toBeGreaterThan(m.client);
      expect(m.doc, `page does not scroll at x${scale}`).toBeLessThanOrEqual(
        m.win,
      );
      await expect(root(page)).toHaveAttribute("data-layout", "unified");
      await ctx.close();
    }
  });

  test("P4 G-08 [visual]: forced colors keep the signs and a 3px left border on changed rows", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "split");
    for (const kind of ["add", "remove"]) {
      const row = page.locator(`[data-kind="${kind}"]`).first();
      const border = await row
        .locator("td")
        .first()
        .evaluate((el) => getComputedStyle(el).borderInlineStartWidth);
      expect(border, kind).toBe("3px");
      await expect(row).toContainText(kind === "add" ? "+" : "-");
    }
    const ctx = await page
      .locator('[data-kind="context"]')
      .first()
      .locator("td")
      .first()
      .evaluate((el) => getComputedStyle(el).borderInlineStartWidth);
    expect(ctx).toBe("0px");
  });

  test("P4 G-08 [visual]: forced colors mark a selected row with a visible outline", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "selected");
    const gutter = page
      .locator("[data-selected]")
      .first()
      .locator('[data-slot="diff-view-gutter"]')
      .first();
    const o = await gutter.evaluate((el) => {
      const c = getComputedStyle(el);
      return [c.outlineStyle, c.outlineWidth, c.outlineColor];
    });
    expect(o[0]).toBe("solid");
    expect(o[1]).toBe("2px");
    expect(o[2]).not.toMatch(/rgba\(0, 0, 0, 0\)|transparent/);
    const plain = await page
      .locator('[data-kind="context"]')
      .first()
      .locator('[data-slot="diff-view-gutter"]')
      .first()
      .evaluate((el) => getComputedStyle(el).outlineStyle);
    expect(plain).toBe("none");
  });

  test("P5 G-32 [motion]: reduced motion changes nothing and nothing animates", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "reduce" });
    const page = await ctx.newPage();
    await open(page, "collapsed");
    const dur = await page
      .getByRole("button", { name: /unchanged/ })
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(dur.split(",").every((d) => parseFloat(d) === 0)).toBe(true);
    // Only the idle spinner slot inside Button runs (invisible): nothing of DiffView animates.
    const moving = await page.evaluate(
      () =>
        document
          .getAnimations()
          .map((a) => (a.effect as KeyframeEffect).target as Element)
          .filter((t) => !t.closest('[data-slot="button-spinner"]')).length,
    );
    expect(moving).toBe(0);
    await ctx.close();
  });

  test("P6 part 12 [keyboard]: the ring shows on the region and on Show buttons, n and p move between hunks", async ({
    page,
  }) => {
    await open(page, "collapsed");
    const region = page.locator('[data-slot="diff-view-region"]');
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press("Tab");
      if (await region.evaluate((el) => el === document.activeElement)) break;
    }
    await expect(region).toBeFocused();
    const ring = async (el: ReturnType<Page["locator"]>) =>
      el.evaluate((n) => {
        const c = getComputedStyle(n);
        return [c.outlineStyle, c.outlineWidth];
      });
    expect(await ring(region)).toEqual(["solid", "2px"]);
    await page.keyboard.press("Tab");
    const show = page.getByRole("button", { name: /unchanged/ });
    await expect(show).toBeFocused();
    expect(await ring(show)).toEqual(["solid", "2px"]);
    await open(page, "hunks");
    await page.locator('[data-slot="diff-view-region"]').focus();
    await page.keyboard.press("n");
    const starts = page.locator("[data-hunk]");
    await expect(starts.nth(0)).toBeFocused();
    await page.keyboard.press("n");
    await expect(starts.nth(1)).toBeFocused();
    await page.keyboard.press("p");
    await expect(starts.nth(0)).toBeFocused();
  });

  test("P7 G-21 [viewport]: the Show button and the toggle are 44px on touch", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await open(page, "collapsed", { vp: 600 });
    const boxes = [
      await page.getByRole("button", { name: /unchanged/ }).boundingBox(),
      await page.locator('[data-slot="segmented-control-group"]').boundingBox(),
    ];
    for (const b of boxes) {
      expect(b!.height).toBeGreaterThanOrEqual(44);
      expect(b!.width).toBeGreaterThanOrEqual(44);
    }
    await ctx.close();
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 DIF-01, DIF-05 [axe]: no violations in any state [${theme}]`, async ({
      page,
    }) => {
      for (const id of [
        "split",
        "unified",
        "structured",
        "versions",
        "inherited",
        "comfortable",
        "collapsed",
        "hunks",
        "long-lines",
        "selected",
        "stat-21",
        "loading",
        "no-changes",
        "error",
      ]) {
        await open(page, id, { theme });
        await expectNoAxeViolations(page);
      }
    });

    test(`P9 DIF-09 [contrast]: every tinted row and word highlight is 4.5:1 or better [${theme}]`, async ({
      page,
    }) => {
      await open(page, "split", { theme });
      const pairs = await page.evaluate(() => {
        const px = (el: Element) => {
          const c = getComputedStyle(el);
          return { fg: c.color, bg: c.backgroundColor };
        };
        const add = document.querySelector('[data-kind="add"]')!;
        const del = document.querySelector('[data-kind="remove"]')!;
        return {
          "text on added row": {
            fg: px(add.querySelector("td:last-child")!).fg,
            bg: px(add.querySelector("td:last-child")!).bg,
          },
          "text on removed row": {
            fg: px(del.querySelector("td:nth-child(3)")!).fg,
            bg: px(del.querySelector("td:nth-child(3)")!).bg,
          },
          "word on added row": {
            fg: px(add.querySelector("ins")!).fg,
            bg: px(add.querySelector("ins")!).bg,
          },
          "word on removed row": {
            fg: px(del.querySelector("del")!).fg,
            bg: px(del.querySelector("del")!).bg,
          },
          "gutter on added row": {
            fg: px(add.querySelector("td")!).fg,
            bg: px(add.querySelector("td")!).bg,
          },
          "gutter on removed row": {
            fg: px(del.querySelector("td")!).fg,
            bg: px(del.querySelector("td")!).bg,
          },
          "hunk header": {
            fg: px(document.querySelector('[data-slot="diff-view-hunk"] td')!)
              .fg,
            bg: px(document.querySelector('[data-slot="diff-view-hunk"] td')!)
              .bg,
          },
        };
      });
      const lum = (rgb: number[]) => {
        const [r, g, b] = rgb.map((v) => {
          const c = v / 255;
          return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        });
        return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
      };
      const parse = (css: string) =>
        (css.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
      for (const [name, { fg, bg }] of Object.entries(pairs)) {
        const [hi, lo] = [lum(parse(fg)), lum(parse(bg))].sort((a, b) => b - a);
        const ratio = (hi! + 0.05) / (lo! + 0.05);
        expect(ratio, `${name}: ${fg} on ${bg}`).toBeGreaterThanOrEqual(4.5);
      }
    });
  }

  test("V10 CC-43 [viewport]: the loading skeleton is a fixed 3 hunks, and swapping states adds no layout shift", async ({
    page,
  }) => {
    await open(page, "loading");
    const region = page.locator('[data-slot="diff-view-region"]');
    const h1 = (await region.boundingBox())!.height;
    expect(h1).toBeGreaterThan(200);
    expect(await page.locator('[data-slot="skeleton"]').count()).toBe(12);
    await page.setViewportSize({ width: 700, height: 500 });
    expect((await region.boundingBox())!.height).toBe(h1);
  });
});
