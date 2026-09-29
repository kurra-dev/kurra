import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("segmented-control");

const SLUG = "segmented-control";
const inner = (page: Page) =>
  page.locator('[data-slot="segmented-control-inner"]');
const group = (page: Page) =>
  page.locator('[data-slot="segmented-control-group"]');
const segs = (page: Page) =>
  page.locator('[data-slot="segmented-control-segment"]');
const badges = (page: Page) => page.locator('[data-slot="count-badge"]');

// Opens a state in a cell as wide as the container (the specimen's cell is a grid track, not 200px).
async function openAt(
  page: Page,
  stateId: string,
  vp: number,
  extra: Record<string, string> = {},
) {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, theme: "light", w: String(vp + 32), density: "comfortable", pointer: "fine", cw: String(vp), ...extra }).toString()}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

// Stage border-box width for a given `vp` content width (the stage adds 32px of padding).
const stage = (vp: number) => vp + 32;

async function rgbOver(page: Page, css: string, under = "#000000") {
  return page.evaluate(
    ([c, u]) => {
      const ctx = document.createElement("canvas").getContext("2d")!;
      ctx.fillStyle = u!;
      ctx.fillRect(0, 0, 1, 1);
      ctx.fillStyle = c!;
      ctx.fillRect(0, 0, 1, 1);
      return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3));
    },
    [css, under],
  );
}
const lum = (rgb: number[]) => {
  const [r, g, b] = rgb.map((v) => {
    const s = (v ?? 0) / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};

test.describe("segmented-control browser behavior", () => {
  // P1 SEG-06 SEG-10: 479 versus 480 of container width.
  test("P1 SEG-06 SEG-10 [viewport]: 4 segments share the width and hide counts at 479, count badges show at 480", async ({
    page,
  }) => {
    await openAt(page, "default-interactive", 479);
    const box = (await inner(page).boundingBox())!;
    const g = (await group(page).boundingBox())!;
    expect(Math.abs(g.width - box.width)).toBeLessThanOrEqual(0.5);
    const widths = await segs(page).evaluateAll((els) =>
      els.map((e) => e.getBoundingClientRect().width),
    );
    expect(Math.max(...widths) - Math.min(...widths)).toBeLessThanOrEqual(1);
    for (const b of await badges(page).all()) await expect(b).toBeHidden();
    await openAt(page, "default-interactive", 480);
    for (const b of await badges(page).all()) await expect(b).toBeVisible();
  });

  test("P1 SEG-06 [viewport]: the group hugs its content at 480 and wider, and fills the row at 479", async ({
    page,
  }) => {
    await openAt(page, "hover", 479);
    const full = (await inner(page).boundingBox())!.width;
    expect((await group(page).boundingBox())!.width).toBeCloseTo(full, 0);
    await openAt(page, "hover", 480);
    expect(
      (await inner(page).boundingBox())!.width -
        (await group(page).boundingBox())!.width,
    ).toBeGreaterThan(20);
  });

  test("P1 SEG-06 [viewport]: 5 segments show the select at 479 and the segments at 480", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "five-segments-collapse",
      width: stage(479),
    });
    await expect(page.getByRole("combobox", { name: "Period" })).toBeVisible();
    await expect(group(page)).toBeHidden();
    await openState(page, {
      slug: SLUG,
      stateId: "five-segments-collapse",
      width: stage(480),
    });
    await expect(page.getByRole("combobox", { name: "Period" })).toBeHidden();
    await expect(group(page)).toBeVisible();
    await expect(segs(page)).toHaveCount(5);
  });

  test("P1 SEG-06 [viewport]: the collapsed select changes the same value", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "five-segments-collapse",
      width: stage(400),
    });
    await page.getByRole("combobox", { name: "Period" }).click();
    await page.getByRole("option", { name: "7 days" }).click();
    await page.setViewportSize({ width: 1280, height: 800 });
    await openState(page, {
      slug: SLUG,
      stateId: "five-segments-collapse",
      width: stage(700),
    });
    await expect(segs(page).nth(1)).toHaveAttribute("aria-checked", "true");
  });

  // P2 SEG-05 G-83: the control never changes width when the selection moves.
  for (const theme of ["light", "dark"] as const) {
    for (const density of ["comfortable", "compact"] as const) {
      test(`P2 SEG-05 [viewport]: group width is identical with each segment selected [${theme}, ${density}]`, async ({
        page,
      }) => {
        await openState(page, {
          slug: SLUG,
          stateId: "default-interactive",
          theme,
          density,
        });
        const widths: number[] = [];
        const heights: number[] = [];
        for (let i = 0; i < 4; i++) {
          await segs(page).nth(i).click();
          await expect(segs(page).nth(i)).toHaveAttribute(
            "aria-checked",
            "true",
          );
          const b = (await group(page).boundingBox())!;
          widths.push(b.width);
          heights.push(b.height);
        }
        expect(new Set(widths).size).toBe(1);
        expect(new Set(heights).size).toBe(1);
        expect(heights[0]).toBe(density === "compact" ? 28 : 32);
      });
    }
  }

  test("P2 SEG-05 [viewport]: each segment keeps its own width when selected (five-segment strip)", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "five-segments-collapse",
      width: 1280,
    });
    const before = await segs(page).evaluateAll((els) =>
      els.map((e) => e.getBoundingClientRect().width),
    );
    for (let i = 0; i < 5; i++) {
      await segs(page).nth(i).click();
      const now = await segs(page).evaluateAll((els) =>
        els.map((e) => e.getBoundingClientRect().width),
      );
      expect(now).toEqual(before);
    }
  });

  // P3 SEG-01 forced colors and prefers-contrast.
  test("P3 SEG-01 [visual]: forced colors mark the selected segment with system colors", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "default-interactive" });
    const [sel, other] = await segs(page).evaluateAll((els) =>
      els.slice(0, 2).map((e) => {
        const s = getComputedStyle(e);
        return [s.backgroundColor, s.color];
      }),
    );
    expect(sel).not.toEqual(other);
    await expect(segs(page).first()).toHaveAttribute("aria-checked", "true");
  });

  test("P3 SEG-01 [visual]: prefers-contrast more draws a 3px ring and strong dividers", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "default-interactive" });
    await page.keyboard.press("Tab");
    await expect(segs(page).first()).toBeFocused();
    expect(
      await segs(page)
        .first()
        .evaluate((el) => getComputedStyle(el).outlineWidth),
    ).toBe("3px");
    const [div, strong] = await page.evaluate(() => {
      const el = document.querySelectorAll(
        '[data-slot="segmented-control-segment"]',
      )[1]!;
      const d = document.createElement("i");
      d.style.borderLeft = "1px solid var(--border-strong)";
      document.body.appendChild(d);
      const c = getComputedStyle(d).borderLeftColor;
      d.remove();
      return [getComputedStyle(el).borderLeftColor, c];
    });
    expect(div).toBe(strong);
  });

  // P4 G-27: real Tab and arrows, 2px inset ring inside the group edge.
  test("P4 G-27 [keyboard]: Tab and arrow ring is 2px, inset, and inside the group box", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default-interactive" });
    await page.keyboard.press("Tab");
    await expect(segs(page).nth(0)).toBeFocused();
    const ring = (i: number) =>
      segs(page)
        .nth(i)
        .evaluate((el) => {
          const s = getComputedStyle(el);
          const r = el.getBoundingClientRect();
          const g = el.parentElement!.getBoundingClientRect();
          return {
            o: [s.outlineWidth, s.outlineStyle, s.outlineOffset],
            inside: r.left >= g.left && r.right <= g.right,
          };
        });
    const first = await ring(0);
    expect(first.o).toEqual(["2px", "solid", "-2px"]);
    expect(first.inside).toBe(true);
    await page.keyboard.press("ArrowRight");
    await expect(segs(page).nth(1)).toBeFocused();
    await expect(segs(page).nth(1)).toHaveAttribute("aria-checked", "true");
    expect((await ring(1)).o).toEqual(["2px", "solid", "-2px"]);
    await page.keyboard.press("End");
    await expect(segs(page).nth(3)).toBeFocused();
    await page.keyboard.press("Home");
    await expect(segs(page).nth(0)).toHaveAttribute("aria-checked", "true");
  });

  test("P4 G-27 [keyboard]: a pointer click draws no ring", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default-interactive" });
    await segs(page).nth(2).click();
    await expect(segs(page).nth(2)).toBeFocused();
    expect(
      await segs(page)
        .nth(2)
        .evaluate((el) => getComputedStyle(el).outlineStyle),
    ).toBe("none");
  });

  test("P4 V6 [keyboard]: an unavailable segment takes focus, shows its reason and never selects", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "unavailable-segment" });
    await page.keyboard.press("Tab");
    await page.keyboard.press("ArrowRight");
    await expect(segs(page).nth(1)).toBeFocused();
    await expect(segs(page).nth(1)).toHaveAttribute("aria-checked", "false");
    await expect(page.getByRole("tooltip")).toHaveText("Requires usage:read");
    await expect(segs(page).nth(0)).toHaveAttribute("aria-checked", "true");
  });

  // P5 SEG-10: label and count never overflow their segment.
  for (const vp of [176, 240, 328, 479, 480, 640, 1280, 2560]) {
    test(`P5 SEG-10 [viewport]: long label with a 5-digit count fits its segment at ${vp}px`, async ({
      page,
    }) => {
      await openAt(page, "extremes", vp);
      const over = await segs(page).evaluateAll((els) =>
        els
          .filter((e) => e.scrollWidth > e.clientWidth + 0.5)
          .map((e) => `${e.textContent}: ${e.scrollWidth} > ${e.clientWidth}`),
      );
      expect(over).toEqual([]);
    });
  }

  test("P5 SEG-10 [viewport]: the count badge keeps its full width", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "extremes", width: 1280 });
    const wide = (await badges(page).first().boundingBox())!.width;
    expect(wide).toBeGreaterThan(30);
    const shrink = await badges(page)
      .first()
      .evaluate((el) => getComputedStyle(el).flexShrink);
    expect(shrink).toBe("0");
  });

  // P6 G-21: 44px coarse rows.
  test("P6 G-21 [viewport]: coarse pointer is 44px high and segments are at least 24px wide", async ({
    browser,
  }) => {
    const context = await browser.newContext(COARSE_CONTEXT_OPTIONS);
    const page = await context.newPage();
    try {
      await openState(page, { slug: SLUG, stateId: "icon-only-2-segments" });
      expect((await group(page).boundingBox())!.height).toBe(44);
      for (const w of await segs(page).evaluateAll((els) =>
        els.map((e) => e.getBoundingClientRect().width),
      ))
        expect(w).toBeGreaterThanOrEqual(24);
      await openState(page, { slug: SLUG, stateId: "default-interactive" });
      expect((await group(page).boundingBox())!.height).toBe(44);
    } finally {
      await context.close();
    }
  });

  // P7 G-32: reduced motion.
  test("P7 G-32 [visual]: colour transitions are 0ms under reduced motion and --dur-fast otherwise", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default-interactive" });
    const dur = () =>
      segs(page)
        .first()
        .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(await dur()).toBe("0s");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    expect(await dur()).toBe("0.1s");
  });

  // P8 SEG-01 [contrast]: section 5.3 pairs, both themes.
  const PAIRS = {
    light: { edge: 3.18, sel: 15.59, brand: 5.06, muted: 6.97, hover: 15.7 },
    dark: { edge: 3.68, sel: 11.25, brand: 6.55, muted: 7.1, hover: 13.4 },
  };
  for (const theme of ["light", "dark"] as const) {
    test(`P8 SEG-01 [contrast]: 5.3 pairs meet the recorded ratios [${theme}]`, async ({
      page,
    }) => {
      await openState(page, {
        slug: SLUG,
        stateId: "default-interactive",
        theme,
      });
      const c = await page.evaluate(() => {
        const cs = getComputedStyle(document.documentElement);
        const g = (n: string) => cs.getPropertyValue(n).trim();
        return {
          surface: g("--bg-surface"),
          edge: g("--border-control"),
          tint: g("--brand-tint"),
          brand: g("--brand"),
          fg: g("--fg-default"),
          muted: g("--fg-muted"),
          subtle: g("--bg-subtle"),
        };
      });
      const surface = await rgbOver(page, c.surface);
      const tint = await rgbOver(page, c.tint, c.surface);
      const subtle = await rgbOver(page, c.subtle, c.surface);
      const want = PAIRS[theme];
      const near = (got: number, exp: number) =>
        expect(Math.abs(got - exp)).toBeLessThan(0.06);
      const edge = ratio(await rgbOver(page, c.edge, c.surface), surface);
      expect(edge).toBeGreaterThanOrEqual(3);
      near(edge, want.edge);
      near(ratio(await rgbOver(page, c.fg, c.surface), tint), want.sel);
      near(ratio(await rgbOver(page, c.brand, c.surface), tint), want.brand);
      near(ratio(await rgbOver(page, c.muted, c.surface), surface), want.muted);
      near(ratio(await rgbOver(page, c.fg, c.surface), subtle), want.hover);
    });
  }

  // P9: behavioral states scanned with real contrast, both themes.
  for (const theme of ["light", "dark"] as const) {
    for (const s of [
      "unavailable-segment",
      "five-segments-collapse",
      "extremes",
    ]) {
      test(`P9 axe [axe]: ${s} [${theme}]`, async ({ page }) => {
        await openState(page, { slug: SLUG, stateId: s, theme });
        await expectNoAxeViolations(page);
      });
    }
  }
});
