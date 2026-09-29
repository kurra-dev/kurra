import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("card");

const GROUP = '[data-slot="card-group"]';
const CARD = '[data-slot="card"]';

// The harness cell shrinks to its content unless given a width; pin it so the group's own width is known.
const pinWidth = (page: Page, px: number) =>
  page.evaluate((w) => {
    document.querySelector<HTMLElement>(".harness .state")!.style.width =
      `${w}px`;
  }, px);

const layout = (page: Page) =>
  page.locator(CARD).evaluateAll((els) => {
    const rects = els.map((e) => e.getBoundingClientRect());
    const xs = [...new Set(rects.map((r) => Math.round(r.x)))];
    const rows = [...new Set(rects.map((r) => Math.round(r.y)))];
    const lastRow = rects.filter((r) => Math.round(r.y) === rows.at(-1));
    return {
      cols: xs.length,
      widths: rects.map((r) => r.width),
      lastRowXs: lastRow.map((r) => Math.round(r.x)),
      firstRowXs: xs.sort((a, b) => a - b),
    };
  });

test.describe("card browser behavior", () => {
  const CASES: [number, number][] = [
    [479, 1],
    [480, 2],
    [799, 2],
    [800, 3],
    [1119, 3],
    [1120, 4],
  ];
  for (const [content, cols] of CASES) {
    test(`P1 CRD-05 [viewport]: ${content}px content width gives ${cols} column(s), 234 to 360 wide, last row left aligned`, async ({
      page,
    }) => {
      await openState(page, {
        slug: "card",
        stateId: "picker-13",
        width: 1280,
      });
      await pinWidth(page, content);
      const group = await page.locator(GROUP).boundingBox();
      expect(group!.width).toBe(content);
      const l = await layout(page);
      expect(l.cols).toBe(cols);
      for (const w of l.widths) {
        // 2 columns at 480 leave (480 - 12) / 2 = 234: the specimen wins over the contract's 240 (the handoff notes).
        expect(w).toBeGreaterThanOrEqual(234);
        expect(w).toBeLessThanOrEqual(content < 480 ? content : 360);
      }
      // Left aligned: the last row starts at the first column and is never centered or stretched.
      expect(l.lastRowXs[0]).toBe(l.firstRowXs[0]);
      expect(
        await page
          .locator(GROUP)
          .evaluate((g) =>
            getComputedStyle(g.firstElementChild!)
              .getPropertyValue("--x-card-grid-cols")
              .trim(),
          ),
      ).toBe(String(cols));
    });
  }

  test("P1 CRD-05 [viewport]: a wide grid never stretches a card past 360", async ({
    page,
  }) => {
    await openState(page, { slug: "card", stateId: "picker-13", width: 1280 });
    await pinWidth(page, 1600);
    const l = await layout(page);
    expect(l.cols).toBe(4);
    expect(Math.max(...l.widths)).toBe(360);
  });

  for (const width of [360, 840, 1280]) {
    test(`P2 CRD-01 [visual]: the 13-card ecosystem grid at ${width}px holds 13 cards in the expected columns`, async ({
      page,
    }) => {
      await openState(page, { slug: "card", stateId: "picker-13", width });
      await expect(page.locator(CARD)).toHaveCount(13);
      const l = await layout(page);
      const content = (await page.locator(GROUP).boundingBox())!.width;
      const expected =
        content >= 1120 ? 4 : content >= 800 ? 3 : content >= 480 ? 2 : 1;
      expect(l.cols).toBe(expected);
    });
  }

  test("P3 CRD-03 G-83 [visual]: selecting a card moves nothing; no shadow, stripe, gradient or image", async ({
    page,
  }) => {
    await openState(page, { slug: "card", stateId: "picker", width: 840 });
    const boxes = () =>
      page.locator(CARD).evaluateAll((els) =>
        els.map((e) => {
          const r = e.getBoundingClientRect();
          return [r.x, r.y, r.width, r.height];
        }),
      );
    const before = await boxes();
    await page.locator(CARD).nth(2).click();
    await expect(page.locator(CARD).nth(2)).toHaveAttribute(
      "aria-checked",
      "true",
    );
    expect(await boxes()).toEqual(before);
    const styles = await page.locator(CARD).evaluateAll((els) =>
      els.map((e) => {
        const cs = getComputedStyle(e);
        return {
          shadow: cs.boxShadow,
          image: cs.backgroundImage,
          top: cs.borderTopWidth,
          right: cs.borderRightWidth,
          bottom: cs.borderBottomWidth,
          left: cs.borderLeftWidth,
          selected: e.getAttribute("aria-checked") === "true",
        };
      }),
    );
    for (const s of styles) {
      expect(s.shadow).toBe("none");
      expect(s.image).toBe("none");
      // One uniform border on all four sides: no accent stripe.
      const w = s.selected ? "2px" : "1px";
      expect([s.top, s.right, s.bottom, s.left]).toEqual([w, w, w, w]);
    }
  });

  test("P3 [visual]: compact density is 64px tall, comfortable 72px", async ({
    page,
  }) => {
    await openState(page, {
      slug: "card",
      stateId: "rest",
      density: "compact",
    });
    expect((await page.locator(CARD).boundingBox())!.height).toBe(64);
    await openState(page, { slug: "card", stateId: "rest" });
    expect((await page.locator(CARD).boundingBox())!.height).toBe(72);
  });

  test("P3 [visual]: selected padding shrinks by 1px in step with the border in compact density", async ({
    page,
  }) => {
    await openState(page, {
      slug: "card",
      stateId: "selected",
      density: "compact",
    });
    const box = page.locator(CARD);
    expect((await box.boundingBox())!.height).toBe(64);
    expect(await box.evaluate((e) => getComputedStyle(e).paddingTop)).toBe(
      "11px",
    );
  });

  test("P4 G-27 G-30 [keyboard]: real Tab shows a 2px brand ring at offset 2, not clipped by the grid", async ({
    page,
  }) => {
    await openState(page, { slug: "card", stateId: "links" });
    await page.keyboard.press("Tab");
    const first = page.getByRole("link", { name: "Add an upstream" });
    await expect(first).toBeFocused();
    const ring = await first.evaluate((el) => {
      const cs = getComputedStyle(el);
      const g = el.closest('[data-slot="card-group-inner"]')!;
      const root = el.closest('[data-slot="card-group"]')!;
      return {
        style: cs.outlineStyle,
        width: cs.outlineWidth,
        offset: cs.outlineOffset,
        overflow: [
          getComputedStyle(g).overflow,
          getComputedStyle(root).overflow,
        ],
      };
    });
    expect(ring).toEqual({
      style: "solid",
      width: "2px",
      offset: "2px",
      overflow: ["visible", "visible"],
    });
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("link", { name: "Create a token" }),
    ).toBeFocused();
  });

  test("P4 G-27 [keyboard]: real arrows move and select in the picker, one Tab stop", async ({
    page,
  }) => {
    await openState(page, { slug: "card", stateId: "picker" });
    await page.keyboard.press("Tab");
    const radios = page.getByRole("radio");
    await expect(radios.nth(0)).toBeFocused();
    await page.keyboard.press("ArrowRight");
    await expect(radios.nth(1)).toBeFocused();
    await expect(radios.nth(1)).toHaveAttribute("aria-checked", "true");
    await page.keyboard.press("End");
    await expect(radios.nth(5)).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(radios.nth(5)).not.toBeFocused();
    const stops = await radios.evaluateAll((els) =>
      els.map((e) => (e as HTMLElement).tabIndex),
    );
    expect(stops.filter((t) => t === 0)).toHaveLength(1);
  });

  test("P5 G-21 [viewport]: on a coarse pointer a card is at least 64px tall in both densities", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    for (const density of ["comfortable", "compact"]) {
      await openState(page, { slug: "card", stateId: "rest", density });
      expect(
        (await page.locator(CARD).boundingBox())!.height,
      ).toBeGreaterThanOrEqual(64);
    }
    await ctx.close();
  });

  test("P6 G-08 CRD-06 [visual]: forced colors keep a border, the check glyph and the sr-only Selected text", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: "card", stateId: "picker" });
    const on = page.getByRole("radio", { name: "npm" });
    await expect(on).toHaveAttribute("aria-checked", "true");
    expect(await on.evaluate((e) => getComputedStyle(e).borderTopWidth)).toBe(
      "2px",
    );
    expect(await on.locator("svg").count()).toBeGreaterThan(1);
    await expect(on.getByText("Selected")).toHaveCount(1);
    const off = page.getByRole("radio", { name: "PyPI" });
    expect(await off.evaluate((e) => getComputedStyle(e).borderTopWidth)).toBe(
      "1px",
    );
  });

  test("P6 G-07 [visual]: high contrast keeps the selected text and border", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: "card", stateId: "picker" });
    const on = page.getByRole("radio", { name: "npm" });
    await expect(on.getByText("Selected")).toHaveCount(1);
    expect(await on.evaluate((e) => getComputedStyle(e).borderTopWidth)).toBe(
      "2px",
    );
  });

  test("P6 G-32 [visual]: reduced motion removes the card transition and the skeleton animation", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "card", stateId: "rest" });
    expect(
      await page
        .locator(CARD)
        .evaluate((e) => getComputedStyle(e).transitionDuration),
    ).toBe("0s");
    await openState(page, { slug: "card", stateId: "loading-live" });
    await expect(page.locator('[data-slot="skeleton"]').first()).toBeVisible();
    expect(
      await page
        .locator('[data-slot="skeleton"]')
        .first()
        .evaluate((e) => getComputedStyle(e).animationName),
    ).toBe("none");
  });

  test("P7 [axe]: the picker, link group and loading card have no axe violations", async ({
    page,
  }) => {
    for (const stateId of ["picker", "links", "loading-live"]) {
      await openState(page, { slug: "card", stateId });
      await expectNoAxeViolations(page);
    }
  });
});
