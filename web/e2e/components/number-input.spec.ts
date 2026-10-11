import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("number-input");

const SLUG = "number-input";
const ROOT = '[data-slot="number-input"]';
const INPUT = 'input[type="text"]';
const BOX = '[data-slot="text-input"]';
const UNIT = '[data-slot="number-input-unit"]';
const DEC = '[data-slot="number-input-decrease"]';
const INC = '[data-slot="number-input-increase"]';

const box = async (page: Page, sel: string) =>
  (await page.locator(sel).first().boundingBox())!;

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

const clipped = (page: Page, sel: string) =>
  page
    .locator(sel)
    .first()
    .evaluate((e) => e.scrollWidth > e.clientWidth);

test.describe("number-input browser behavior", () => {
  test("P1 NUM-09 [viewport]: 365 and 10,000 with unit and steppers are not clipped; value area at least 72 and adornments add to it", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "stepper-at-max" });
    expect(await clipped(page, INPUT)).toBe(false);
    const i = await box(page, INPUT);
    expect(i.width).toBeGreaterThanOrEqual(72);
    expect(i.width).toBe(72);
    const b = await box(page, BOX);
    const u = await box(page, UNIT);
    // box = value area + unit segment + the 1px edge on each side.
    expect(Math.round(b.width - 2 - i.width)).toBe(
      Math.round((await box(page, `${UNIT} >> xpath=..`)).width),
    );
    expect(u.width).toBeGreaterThan(0);
    const d = await box(page, DEC);
    const p = await box(page, INC);
    const r = await box(page, ROOT);
    expect(Math.round(r.width)).toBe(
      Math.round(d.width + 8 + b.width + 8 + p.width),
    );

    await openState(page, { slug: SLUG, stateId: "formatted-on-blur" });
    expect(await clipped(page, INPUT)).toBe(false);
    expect((await box(page, INPUT)).width).toBe(88);
    await expect(page.locator(INPUT)).toHaveValue("10,000");

    await openState(page, { slug: SLUG, stateId: "rate-limit-demo" });
    expect(await clipped(page, INPUT)).toBe(false);
    expect(await clipped(page, UNIT)).toBe(false);
    expect((await box(page, INPUT)).width).toBe(88);
    await expect(page.locator(INPUT)).toHaveValue("100,000");
  });

  test("P1 NUM-09 [viewport]: the unit and steppers never narrow the value area", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    const withStepper = (await box(page, INPUT)).width;
    await openState(page, { slug: SLUG, stateId: "scroll-demo" });
    const plain = (await box(page, INPUT)).width;
    expect(withStepper).toBe(plain);
  });

  for (const w of [391, 392]) {
    test(`P2 spec 11 G-69 [viewport]: vp ${w - 32} with steppers keeps the unit whole and inside the control`, async ({
      page,
    }) => {
      await openState(page, {
        slug: SLUG,
        stateId: "interactive-demo",
        width: w,
      });
      expect(await clipped(page, UNIT)).toBe(false);
      const u = await box(page, UNIT);
      const b = await box(page, BOX);
      expect(u.x + u.width).toBeLessThanOrEqual(b.x + b.width);
      const r = await box(page, ROOT);
      const p = await box(page, INC);
      expect(p.x + p.width).toBeLessThanOrEqual(r.x + r.width + 0.5);
    });
  }

  test("P3 NUM-07 G-83 [visual]: box heights are equal across states, densities, at a bound and when invalid or disabled", async ({
    page,
  }) => {
    for (const [density, h] of [
      ["comfortable", 32],
      ["compact", 28],
    ] as const) {
      for (const stateId of [
        "plain-default",
        "stepper-focus",
        "stepper-at-max",
        "formatted-on-blur",
        "error-value-kept",
        "disabled",
      ]) {
        await openState(page, { slug: SLUG, stateId, density });
        expect((await box(page, BOX)).height).toBe(h);
        if (stateId.startsWith("stepper")) {
          expect((await box(page, DEC)).height).toBe(h);
          expect((await box(page, INC)).height).toBe(h);
        }
      }
    }
  });

  test("P3 G-83 [visual]: reaching a bound with the keyboard keeps the size and the position", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    const before = await box(page, ROOT);
    await page.locator(INPUT).focus();
    await page.keyboard.press("End");
    await expect(page.locator(INC)).toHaveAttribute("aria-disabled", "true");
    const after = await box(page, ROOT);
    expect([after.x, after.y, after.width, after.height]).toEqual([
      before.x,
      before.y,
      before.width,
      before.height,
    ]);
  });

  test("P4 NUM-06 [viewport]: coarse pointer gives 44px steppers 8px apart and a numeric keypad hint", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await page.goto(
      `/?${new URLSearchParams({ c: SLUG, s: "interactive-demo", pointer: "coarse", w: "840" }).toString()}`,
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    const d = await box(page, DEC);
    const b = await box(page, BOX);
    const p = await box(page, INC);
    expect([d.width, d.height, p.width, p.height]).toEqual([44, 44, 44, 44]);
    expect(b.x - (d.x + d.width)).toBe(8);
    expect(p.x - (b.x + b.width)).toBe(8);
    await expect(page.locator(INPUT)).toHaveAttribute("inputmode", "numeric");
    await ctx.close();
  });

  test("P5 G-07 G-08 [visual]: forced colors keep the edges and the dashed bound", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ forcedColors: "active" });
    const page = await ctx.newPage();
    await openState(page, { slug: SLUG, stateId: "stepper-at-max" });
    const edge = (sel: string) =>
      page
        .locator(sel)
        .first()
        .evaluate((e) => {
          const s = getComputedStyle(e);
          return [s.borderTopWidth, s.borderTopStyle];
        });
    expect(await edge(INC)).toEqual(["1px", "dashed"]);
    expect(await edge(DEC)).toEqual(["1px", "solid"]);
    expect(await edge(BOX)).toEqual(["1px", "solid"]);
    await ctx.close();
  });

  test("P5 G-08 [visual]: contrast more makes the focus ring 3px on the box", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    await page.locator(INPUT).focus();
    expect(
      await page.locator(BOX).evaluate((e) => getComputedStyle(e).outlineWidth),
    ).toBe("3px");
  });

  test("P5 G-32 [visual]: reduced motion removes the box transition; motion allowed uses the fast token", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    expect(
      await page
        .locator(BOX)
        .evaluate((e) => getComputedStyle(e).transitionDuration),
    ).toBe("0s");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    expect(
      await page
        .locator(BOX)
        .evaluate((e) => getComputedStyle(e).transitionDuration),
    ).toBe("0.1s");
  });

  test("P6 NUM-01 NUM-02 [keyboard]: a real wheel over the field scrolls the page and leaves the value", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "scroll-demo" });
    const input = page.locator(INPUT);
    await input.focus();
    const b = await box(page, INPUT);
    await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
    await page.mouse.wheel(0, 300);
    await page.mouse.wheel(0, -300);
    await expect(input).toHaveValue("90");
    await expect(input).toHaveAttribute("type", "text");
  });

  test("NUM-05 [keyboard]: a real blur formats 10000 to 10,000 and a real keyboard steps the value", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    const input = page.locator(INPUT);
    await input.fill("");
    await input.pressSequentially("300");
    await page.keyboard.press("ArrowUp");
    await expect(input).toHaveValue("301");
    await page.keyboard.press("Shift+ArrowUp");
    await expect(input).toHaveValue("311");
    await page.keyboard.press("Tab");
    await expect(input).toHaveValue("311");
    await openState(page, { slug: SLUG, stateId: "rate-limit-demo" });
    await input.fill("10000");
    await page.keyboard.press("Tab");
    await expect(input).toHaveValue("10,000");
  });

  test("P5 G-27 [keyboard]: Tab skips the buttons and shows the brand ring on the box", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "interactive-demo" });
    const brand = await tokenColor(page, "--brand");
    await page.keyboard.press("Tab");
    await expect(page.locator(INPUT)).toBeFocused();
    const ring = await page.locator(BOX).evaluate((e) => {
      const s = getComputedStyle(e);
      return {
        width: s.outlineWidth,
        style: s.outlineStyle,
        color: s.outlineColor,
      };
    });
    expect(ring).toEqual({ width: "2px", style: "solid", color: brand });
    await page.keyboard.press("Tab");
    await expect(page.locator(INPUT)).not.toBeFocused();
    await expect(page.locator(DEC)).not.toBeFocused();
    await expect(page.locator(INC)).not.toBeFocused();
  });

  test("NUM-06 [keyboard]: a real press-and-hold on the plus repeats after 400 ms", async ({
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
    expect(held).toBeGreaterThanOrEqual(8);
    expect(held).toBeLessThanOrEqual(13);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 G-14 [contrast] ${theme}: the 5.3 pairs meet the contract and the parts use them`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "plain-default", theme });
      const min =
        theme === "light"
          ? { edge: 3.18, text: 17.92, unit: 6.97, error: 6.55 }
          : { edge: 3.74, text: 15.17, unit: 7.1, error: 7.25 };
      const near = (got: number, want: number) =>
        expect(got).toBeGreaterThanOrEqual(want - 0.05);
      near(await ratioOf(page, "--border-strong", "--bg-surface"), min.edge);
      near(await ratioOf(page, "--fg-default", "--bg-surface"), min.text);
      near(await ratioOf(page, "--fg-muted", "--bg-surface"), min.unit);
      near(await ratioOf(page, "--verdict-block", "--bg-surface"), min.error);
      expect(
        await page.locator(UNIT).evaluate((e) => getComputedStyle(e).color),
      ).toBe(await tokenColor(page, "--fg-muted"));
      expect(
        await page.locator(INPUT).evaluate((e) => getComputedStyle(e).color),
      ).toBe(await tokenColor(page, "--fg-default"));
      expect(
        await page
          .locator(BOX)
          .evaluate((e) => getComputedStyle(e).borderTopColor),
      ).toBe(await tokenColor(page, "--border-strong"));
      expect(
        await page
          .locator(INPUT)
          .evaluate((e) => getComputedStyle(e).fontVariantNumeric),
      ).toContain("tabular-nums");
      expect(
        await page
          .locator(INPUT)
          .evaluate((e) => getComputedStyle(e).textAlign),
      ).toBe("end");
    });

    test(`P7 NUM-06 [axe] ${theme}: every state has no violations`, async ({
      page,
    }) => {
      for (const stateId of [
        "interactive-demo",
        "stepper-at-max",
        "unavailable-demo",
        "rate-limit-demo",
      ]) {
        await openState(page, { slug: SLUG, stateId, theme });
        await expectNoAxeViolations(page);
      }
    });
  }

  test("P5 G-27 [keyboard]: an unavailable field is reached by Tab and shows the reason", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "unavailable-demo" });
    await page.keyboard.press("Tab");
    await expect(page.locator(INPUT)).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveText(
      "Requires upstreams:write",
    );
  });
});
