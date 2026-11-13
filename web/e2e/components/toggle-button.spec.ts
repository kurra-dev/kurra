import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
  type Theme,
} from "../support/visual";

visualSuite("toggle-button");

const SLUG = "toggle-button";
const btn = '[data-slot="toggle-button"]';

const box = async (page: Page, sel: string) =>
  (await page.locator(sel).first().boundingBox())!;

const lum = (rgb: string) => {
  const m = rgb.match(/[\d.]+/g)!.map(Number);
  const [r, g, b] = m.slice(0, 3).map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
};
const ratio = (a: string, b: string) => {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x! + 0.05) / (y! + 0.05);
};
const colors = (page: Page) =>
  page
    .locator(btn)
    .first()
    .evaluate((el) => {
      const c = getComputedStyle(el);
      const panel = getComputedStyle(el.parentElement!);
      return {
        color: c.color,
        bg: c.backgroundColor,
        border: c.borderTopColor,
        surface: panel.backgroundColor,
      };
    });

test.describe("toggle-button browser behavior", () => {
  // P1 fragment part 11: the toolbar row shows toggles from 720 of container width, Filters under it.
  test("P1 [viewport]: toggles show at a 720px container and collapse to Filters at 719", async ({
    page,
  }) => {
    // The stage is 32px wider than its content box (vp).
    await openState(page, { slug: SLUG, stateId: "toolbar", width: 752 });
    await expect(
      page.getByRole("button", { name: "Blocked only" }),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: /^Filters/ })).toBeHidden();
    await openState(page, { slug: SLUG, stateId: "toolbar", width: 751 });
    await expect(
      page.getByRole("button", { name: "Blocked only" }),
    ).toBeHidden();
    await expect(page.getByRole("button", { name: /^Filters/ })).toBeVisible();
  });

  test("P2 G-78 [viewport]: no horizontal scroll at 360, 840 and 1280", async ({
    page,
  }) => {
    for (const width of [360, 840, 1280]) {
      // The harness stage is `width` wide; give the viewport room for its own margins.
      await page.setViewportSize({ width: width + 64, height: 800 });
      for (const stateId of ["toolbar", "pressed", "icon-only"]) {
        await openState(page, { slug: SLUG, stateId, width });
        const over = await page.evaluate(
          () =>
            document.documentElement.scrollWidth -
            document.documentElement.clientWidth,
        );
        expect(over, `${stateId} ${width}`).toBeLessThanOrEqual(0);
      }
    }
  });

  // P3 TGB-02, G-83: the box is the same pressed or unpressed, with and without a leading glyph.
  test("P3 TGB-02 G-83 [visual]: pressed and unpressed boxes are equal, with and without leading, both densities", async ({
    page,
  }) => {
    for (const density of ["comfortable", "compact"]) {
      for (const stateId of ["unpressed", "live-no-leading", "icon-only"]) {
        await openState(page, { slug: SLUG, stateId, density });
        const before = await box(page, btn);
        await page.locator(btn).first().click();
        await page.mouse.move(0, 0);
        const after = await box(page, btn);
        expect(after, `${stateId} ${density}`).toEqual(before);
        expect(before.height).toBe(density === "compact" ? 28 : 32);
      }
    }
  });

  test("P3 TGB-02 [visual]: a toggle with no leading is 24px wider than its label, the slot plus the gap", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live-no-leading" });
    const b = await box(page, btn);
    const label = await box(page, '[data-slot="toggle-button-label"]');
    const glyph = await box(page, '[data-slot="toggle-button-glyph"]');
    expect(glyph.width).toBe(16);
    expect(glyph.height).toBe(16);
    expect(label.x - (glyph.x + glyph.width)).toBe(8);
    expect(b.width).toBeCloseTo(label.width + 16 + 8 + 2 * 12 + 2, 0);
  });

  test("P3 TGB-02 [visual]: pressed shows fill, border and the check glyph (two or more cues)", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "pressed" });
    const pressed = await colors(page);
    await openState(page, { slug: SLUG, stateId: "unpressed" });
    const off = await colors(page);
    expect(pressed.bg).not.toBe(off.bg);
    expect(pressed.border).not.toBe(off.border);
    // The label keeps its color; the third cue is the check glyph.
    expect(pressed.color).toBe(off.color);
    await openState(page, { slug: SLUG, stateId: "pressed" });
    await expect(
      page.locator(btn).first().locator('[data-slot="toggle-button-glyph"]'),
    ).toBeVisible();
  });

  test("P4 G-07 G-08 [visual]: forced colors keep the border and the check glyph; contrast more widens the ring", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "pressed" });
    const r = await page.locator(btn).evaluate((el) => {
      const c = getComputedStyle(el);
      const svg = el.querySelector('[data-slot="toggle-button-glyph"] svg');
      return {
        bw: c.borderTopWidth,
        bs: c.borderTopStyle,
        svg: !!svg && getComputedStyle(svg).visibility !== "hidden",
      };
    });
    expect(r).toEqual({ bw: "1px", bs: "solid", svg: true });
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "focus-visible" });
    await page.emulateMedia({ contrast: "more" });
    await page.keyboard.press("Tab");
    const w = await page
      .locator(btn)
      .evaluate((el) => getComputedStyle(el).outlineWidth);
    expect(w).toBe("3px");
  });

  test("P5 G-32 [visual]: reduced motion removes the color transition", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: SLUG, stateId: "pressed" });
    const d = await page
      .locator(btn)
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(d).toBe("0s");
  });

  test("P6 G-27 to G-30 [keyboard]: Tab shows a 2px ring, a click does not; Space toggles; unavailable stays in Tab order", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live-group" });
    const first = page.locator(btn).first();
    const outline = () =>
      first.evaluate((el) => {
        const c = getComputedStyle(el);
        return { w: c.outlineWidth, s: c.outlineStyle };
      });
    await first.click();
    expect((await outline()).s).toBe("none");
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await outline()).toEqual({ w: "2px", s: "solid" });
    await expect(first).toHaveAttribute("aria-pressed", "true");
    await page.keyboard.press("Space");
    await expect(first).toHaveAttribute("aria-pressed", "false");
    await expect(first).toBeFocused();

    await openState(page, { slug: SLUG, stateId: "live-unavailable" });
    await page.keyboard.press("Tab");
    await expect(page.locator(btn)).toBeFocused();
    await expect(page.getByRole("tooltip")).toContainText(
      "Requires policies:read",
    );
    await page.keyboard.press("Enter");
    await expect(page.locator(btn)).toHaveAttribute("aria-pressed", "false");
  });

  test("P7 G-21 [viewport]: the touch row height is the coarse control height, at least 44px, and does not change when pressed", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: SLUG, stateId: "live-no-leading" });
    const token = await page.evaluate(() =>
      parseFloat(
        getComputedStyle(document.body).getPropertyValue("--control-h") || "0",
      ),
    );
    const before = await box(page, btn);
    expect(before.height).toBeGreaterThanOrEqual(44);
    if (token) expect(before.height).toBe(token);
    await page.locator(btn).tap();
    expect(await box(page, btn)).toEqual(before);
    await ctx.close();
  });

  test("P8 TGB-01 [axe]: no violations in both themes for the live states", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as Theme[]) {
      for (const stateId of [
        "live-unavailable",
        "live-no-leading",
        "live-group",
      ]) {
        await openState(page, { slug: SLUG, stateId, theme });
        await expectNoAxeViolations(page);
      }
    }
  });

  test("P8 TGB-01 [axe]: a busy toggle has no violations", async ({ page }) => {
    await openState(page, { slug: SLUG, stateId: "live-async" });
    await page.locator(btn).click();
    await expect(page.locator(btn)).toHaveAttribute("aria-busy", "true");
    await expectNoAxeViolations(page);
    await expect(page.locator(btn)).not.toHaveAttribute("aria-busy", "true", {
      timeout: 3000,
    });
    await expect(page.locator('[data-probe="log"]')).toHaveText("settled true");
  });

  test("P9 TGB-06 [contrast]: the pairs of the contract hold in both themes", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    const min = {
      light: {
        pressed: 5.06,
        border: 5.82,
        off: 17.92,
        edge: 3.18,
        hover: 5.27,
      },
      dark: {
        pressed: 6.55,
        border: 8.83,
        off: 15.17,
        edge: 3.74,
        hover: 7.48,
      },
    } as const;
    for (const theme of ["light", "dark"] as Theme[]) {
      const m = min[theme];
      await openState(page, { slug: SLUG, stateId: "pressed", theme });
      const on = await colors(page);
      expect(
        ratio(on.color, on.bg),
        `${theme} pressed label`,
      ).toBeGreaterThanOrEqual(m.pressed - 0.01);
      expect(
        ratio(on.border, on.surface),
        `${theme} pressed border`,
      ).toBeGreaterThanOrEqual(m.border - 0.01);
      await page.locator(btn).hover();
      const hov = await colors(page);
      expect(
        ratio(hov.color, hov.bg),
        `${theme} pressed hover`,
      ).toBeGreaterThanOrEqual(m.hover - 0.01);
      await openState(page, { slug: SLUG, stateId: "unpressed", theme });
      const off = await colors(page);
      expect(
        ratio(off.color, off.bg),
        `${theme} unpressed label`,
      ).toBeGreaterThanOrEqual(m.off - 0.01);
      expect(
        ratio(off.border, off.surface),
        `${theme} unpressed edge`,
      ).toBeGreaterThanOrEqual(m.edge - 0.01);
    }
  });

  test("P10 TGB-04 [visual]: pressed uses brand tokens, not the verdict colors", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "pressed" });
    const r = await page.locator(btn).evaluate((el) => {
      const probe = (v: string) => {
        const d = document.createElement("span");
        d.style.color = `var(${v})`;
        document.body.append(d);
        const c = getComputedStyle(d).color;
        d.remove();
        return c;
      };
      const fill = (v: string) => {
        const d = document.createElement("span");
        d.style.backgroundColor = `var(${v})`;
        document.body.append(d);
        const c = getComputedStyle(d).backgroundColor;
        d.remove();
        return c;
      };
      const c = getComputedStyle(el);
      return {
        border: c.borderTopColor,
        color: c.color,
        bg: c.backgroundColor,
        brand: probe("--brand"),
        fg: probe("--fg-default"),
        row: fill("--brand-row"),
        block: probe("--verdict-block"),
      };
    });
    expect(r.border).toBe(r.brand);
    expect(r.bg).toBe(r.row);
    expect(r.color).toBe(r.fg);
    expect(r.border).not.toBe(r.block);
  });
});
