import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("numeric-stepper");

const SLUG = "numeric-stepper";
const ROOT = '[data-slot="numeric-stepper"]';
const DEC = '[data-slot="numeric-stepper-decrease"]';
const INC = '[data-slot="numeric-stepper-increase"]';
const INPUT = "input[role=spinbutton]";
const BOX = '[data-slot="text-input"]';
const UNIT = '[data-slot="numeric-stepper-unit"]';

const box = async (page: Page, sel: string) =>
  (await page.locator(sel).first().boundingBox())!;
// The three parts and their two gaps, without the unit.
const control = (page: Page) => box(page, `${ROOT} > div > div`);

async function openCoarse(page: Page, stateId: string) {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, pointer: "coarse", w: "840" }).toString()}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
}

const tokenColor = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.appendChild(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);

const ratioOf = (page: Page, a: string, b: string) =>
  page.evaluate(
    ([fg, bg]) => {
      const rgb = (token: string) => {
        const probe = document.createElement("i");
        probe.style.color = `var(${token})`;
        document.body.appendChild(probe);
        const c = getComputedStyle(probe).color;
        probe.remove();
        const g = document.createElement("canvas").getContext("2d")!;
        g.fillStyle = "#000";
        g.fillStyle = c;
        g.fillRect(0, 0, 1, 1);
        return [...g.getImageData(0, 0, 1, 1).data].slice(0, 3);
      };
      const lum = ([r, g, b2]: number[]) => {
        const f = (v: number) => {
          const s = v / 255;
          return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
        };
        return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b2!);
      };
      const [hi, lo] = [lum(rgb(fg!)), lum(rgb(bg!))].sort((x, y) => y - x);
      return (hi! + 0.05) / (lo! + 0.05);
    },
    [a, b],
  );

test.describe("numeric-stepper browser behavior", () => {
  test("P1 STP-05 [viewport]: comfortable buttons 32, gaps 8, control 136, input 56", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    const d = await box(page, DEC);
    const i = await box(page, `${INPUT} >> xpath=..`);
    const p = await box(page, INC);
    expect([d.width, d.height, p.width, p.height]).toEqual([32, 32, 32, 32]);
    expect(i.x - (d.x + d.width)).toBe(8);
    expect(p.x - (i.x + i.width)).toBe(8);
    expect(i.width).toBe(56);
    expect((await control(page)).width).toBe(136);
  });

  test("P1 STP-05 [viewport]: compact buttons 28, control 120, input 48", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "default",
      density: "compact",
    });
    const d = await box(page, DEC);
    const i = await box(page, `${INPUT} >> xpath=..`);
    expect([d.width, d.height]).toEqual([28, 28]);
    expect(i.width).toBe(48);
    expect((await control(page)).width).toBe(120);
    expect((await box(page, INC)).height).toBe(28);
  });

  test("P1 STP-05 [viewport]: coarse buttons 44, gaps 8, control 160, input 56", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openCoarse(page, "default");
    const d = await box(page, DEC);
    const i = await box(page, `${INPUT} >> xpath=..`);
    const p = await box(page, INC);
    expect([d.width, d.height, p.width, p.height]).toEqual([44, 44, 44, 44]);
    expect(i.x - (d.x + d.width)).toBe(8);
    expect(p.x - (i.x + i.width)).toBe(8);
    expect(i.width).toBe(56);
    expect((await control(page)).width).toBe(160);
    await ctx.close();
  });

  test("P3 G-83 [visual]: the control is the same size in every state, at a bound and when invalid or disabled", async ({
    page,
  }) => {
    const sizes: number[][] = [];
    for (const stateId of [
      "default",
      "at-minimum",
      "at-maximum",
      "error",
      "disabled",
    ]) {
      await openState(page, { slug: SLUG, stateId });
      const c = await control(page);
      sizes.push([c.width, c.height]);
    }
    for (const s of sizes) expect(s).toEqual([136, 32]);
  });

  test("P3 G-83 [visual]: reaching the bound with the keyboard does not resize the control; the hint flows below", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    const before = await control(page);
    const rootBefore = await box(page, ROOT);
    await page.locator(INPUT).focus();
    await page.keyboard.press("End");
    const after = await control(page);
    expect([after.x, after.y, after.width, after.height]).toEqual([
      before.x,
      before.y,
      before.width,
      before.height,
    ]);
    const hint = await box(page, '[data-slot="numeric-stepper-hint"]');
    expect(hint.y).toBeGreaterThanOrEqual(before.y + before.height);
    expect((await box(page, ROOT)).height).toBeGreaterThan(rootBefore.height);
  });

  for (const [w, wraps] of [
    [391, true],
    [392, false],
  ] as const) {
    test(`P2 spec 11 [viewport]: vp ${w - 32} ${wraps ? "wraps the unit under the control" : "keeps the unit beside the control"}`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "default", width: w });
      const c = await control(page);
      const u = await box(page, UNIT);
      if (wraps) {
        expect(u.y).toBeGreaterThanOrEqual(c.y + c.height);
        expect(u.x).toBe(c.x);
      } else {
        expect(u.x).toBeGreaterThanOrEqual(c.x + c.width);
        expect(
          Math.abs(u.y + u.height / 2 - (c.y + c.height / 2)),
        ).toBeLessThan(2);
      }
    });
  }

  test("P4 G-07 G-08 [visual]: forced colors keep borders on every part and the dashed look at a bound", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ forcedColors: "active" });
    const page = await ctx.newPage();
    await openState(page, { slug: SLUG, stateId: "at-minimum" });
    const edge = (sel: string) =>
      page
        .locator(sel)
        .first()
        .evaluate((e) => {
          const s = getComputedStyle(e);
          return [s.borderTopWidth, s.borderTopStyle];
        });
    expect(await edge(DEC)).toEqual(["1px", "dashed"]);
    expect(await edge(INC)).toEqual(["1px", "solid"]);
    expect(await edge(BOX)).toEqual(["1px", "solid"]);
    await ctx.close();
  });

  test("P4 G-08 [visual]: contrast more makes the focus ring 3px on the button and the input", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    await page.keyboard.press("Tab");
    await expect(page.locator(DEC)).toBeFocused();
    expect(
      await page.locator(DEC).evaluate((e) => getComputedStyle(e).outlineWidth),
    ).toBe("3px");
    await page.keyboard.press("Tab");
    expect(
      await page.locator(BOX).evaluate((e) => getComputedStyle(e).outlineWidth),
    ).toBe("3px");
  });

  test("P5 G-27 [keyboard]: real Tab shows the brand ring on each part; at a bound focus stays on the button", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "at-maximum" });
    const brand = await tokenColor(page, "--brand");
    const ring = (sel: string) =>
      page
        .locator(sel)
        .first()
        .evaluate((e) => {
          const s = getComputedStyle(e);
          return {
            width: s.outlineWidth,
            style: s.outlineStyle,
            color: s.outlineColor,
          };
        });
    await page.keyboard.press("Tab");
    await expect(page.locator(DEC)).toBeFocused();
    expect(await ring(DEC)).toEqual({
      width: "2px",
      style: "solid",
      color: brand,
    });
    await page.keyboard.press("Tab");
    await expect(page.locator(INPUT)).toBeFocused();
    expect(await ring(BOX)).toEqual({
      width: "2px",
      style: "solid",
      color: brand,
    });
    await page.keyboard.press("Tab");
    await expect(page.locator(INC)).toBeFocused();
    expect(await ring(INC)).toEqual({
      width: "2px",
      style: "solid",
      color: brand,
    });
    await expect(page.locator(INC)).toHaveAttribute("aria-disabled", "true");
    await page.keyboard.press("Enter");
    await page.keyboard.press("Space");
    await expect(page.locator(INC)).toBeFocused();
    await expect(page.locator(INPUT)).toHaveValue("90");
  });

  test("P3 STP-04 [visual]: real hover fills a button with --bg-subtle and darkens the input edge; a press uses --bg-inset", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    const subtle = await tokenColor(page, "--bg-subtle");
    const inset = await tokenColor(page, "--bg-inset");
    const muted = await tokenColor(page, "--fg-muted");
    await page.locator(INC).hover();
    await expect(page.locator(INC)).toHaveCSS("background-color", subtle);
    await page.mouse.down();
    await expect(page.locator(INC)).toHaveCSS("background-color", inset);
    await page.mouse.up();
    await page.locator(BOX).hover();
    await expect(page.locator(BOX)).toHaveCSS("border-top-color", muted);
  });

  test("STP-04 [keyboard]: a real press-and-hold repeats after 400 ms at no more than 10 steps a second", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    const input = page.locator(INPUT);
    const value = async () => Number(await input.inputValue());
    const start = await value();
    await page.locator(INC).hover();
    await page.mouse.down();
    await page.waitForTimeout(300);
    expect(await value()).toBe(start + 1);
    await page.waitForTimeout(1200);
    const held = (await value()) - start;
    await page.mouse.up();
    // 1 at once, then one every 100 ms from 500 ms: about 8 to 13 after 1.5 s, never above the 10 a second cap.
    expect(held).toBeGreaterThanOrEqual(8);
    expect(held).toBeLessThanOrEqual(1 + Math.ceil((1500 - 400) / 100) + 1);
    const settled = await value();
    await page.waitForTimeout(400);
    expect(await value()).toBe(settled);
    await expect(page.locator(INC)).toBeFocused();
  });

  test("P6 G-32 [visual]: reduced motion removes the transitions", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: SLUG, stateId: "default" });
    for (const sel of [DEC, INC, BOX]) {
      expect(
        await page
          .locator(sel)
          .evaluate((e) => getComputedStyle(e).transitionDuration),
      ).toBe("0s");
    }
  });

  test("P6 G-32 [visual]: with motion allowed the transition is the fast token", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: SLUG, stateId: "default" });
    expect(
      await page
        .locator(DEC)
        .evaluate((e) => getComputedStyle(e).transitionDuration),
    ).toBe("0.1s");
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P7 STP-02 [contrast] ${theme}: the 5.3 pairs meet the contract`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "default", theme });
      const min =
        theme === "light"
          ? { edge: 3.18, glyph: 17.92, hover: 15.7, unit: 6.97, error: 6.55 }
          : { edge: 3.68, glyph: 15.17, hover: 13.4, unit: 7.1, error: 7.25 };
      const near = (got: number, want: number) =>
        expect(got).toBeGreaterThanOrEqual(want - 0.05);
      near(await ratioOf(page, "--border-control", "--bg-surface"), min.edge);
      near(await ratioOf(page, "--fg-default", "--bg-surface"), min.glyph);
      near(await ratioOf(page, "--fg-default", "--bg-subtle"), min.hover);
      near(await ratioOf(page, "--fg-muted", "--bg-surface"), min.unit);
      near(await ratioOf(page, "--verdict-block", "--bg-surface"), min.error);
      // The rendered parts use those tokens.
      expect(
        await page.locator(UNIT).evaluate((e) => getComputedStyle(e).color),
      ).toBe(await tokenColor(page, "--fg-muted"));
      expect(
        await page
          .locator(DEC)
          .evaluate((e) => getComputedStyle(e).borderTopColor),
      ).toBe(await tokenColor(page, "--border-control"));
    });

    test(`P8 axe [axe] ${theme}: default, at a bound, disabled and unavailable have no violations`, async ({
      page,
    }) => {
      for (const stateId of [
        "default",
        "at-minimum",
        "disabled",
        "unavailable-demo",
      ]) {
        await openState(page, { slug: SLUG, stateId, theme });
        await expectNoAxeViolations(page);
      }
    });
  }

  test("P5 G-27 [keyboard]: a real Tab reaches the unavailable buttons and shows the reason", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "unavailable-demo" });
    await page.keyboard.press("Tab");
    await expect(page.locator(DEC)).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveText(
      "Requires upstreams:write",
    );
    await page.keyboard.press("Enter");
    await expect(page.locator(INPUT)).toHaveValue("30");
  });
});
