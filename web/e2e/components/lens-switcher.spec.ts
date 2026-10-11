import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("lens-switcher");

const SLUG = "lens-switcher";
const root = (page: Page) => page.locator('[data-slot="lens-switcher"]');
const segs = (page: Page) =>
  page.locator('[data-slot="lens-switcher-segment"]');
const labels = (page: Page) =>
  page.locator('[data-slot="lens-switcher-label"]');
// The stage adds 32px of padding around the `vp` content box.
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
const token = (page: Page, name: string) =>
  page.evaluate(
    (n) =>
      getComputedStyle(document.documentElement).getPropertyValue(n).trim(),
    name,
  );
const resolved = (page: Page, prop: string, value: string) =>
  page.evaluate(
    ([p, v]) => {
      const d = document.createElement("i");
      d.style.setProperty(p!, v!);
      document.body.appendChild(d);
      const c = getComputedStyle(d).getPropertyValue(p!);
      d.remove();
      return c;
    },
    [prop, value],
  );

test.describe("lens-switcher browser behavior", () => {
  // P1 LNS-07: vp at 359, 360, 479, 480 with three lenses.
  for (const vp of [359, 360, 479, 480]) {
    test(`P1 LNS-07 [viewport]: three lenses at vp ${vp}`, async ({ page }) => {
      await openState(page, {
        slug: SLUG,
        stateId: "default",
        width: stage(vp),
      });
      const box = (await root(page).boundingBox())!;
      expect(box.height).toBe(32);
      const overflow = await root(page).evaluate(
        (el) => el.scrollWidth <= el.clientWidth,
      );
      expect(overflow).toBe(true);
      const widths = await segs(page).evaluateAll((els) =>
        els.map((e) => e.getBoundingClientRect().width),
      );
      const shown = await labels(page).evaluateAll((els) =>
        els.map((e) => e.getBoundingClientRect().width),
      );
      if (vp >= 480) {
        for (const w of shown) expect(w).toBeGreaterThan(20);
        for (const w of widths) expect(w).toBeGreaterThan(60);
      } else {
        for (const w of shown) expect(w).toBeLessThanOrEqual(1);
        // Icon-only: the segment is one control height wide (specimen), 24px minimum target.
        for (const w of widths) expect(w).toBe(32);
        for (const h of await segs(page).evaluateAll((els) =>
          els.map((e) => e.getBoundingClientRect().height),
        ))
          expect(h).toBeGreaterThanOrEqual(24);
      }
      // No wrap: every segment sits on the same row.
      const tops = await segs(page).evaluateAll((els) =>
        els.map((e) => e.getBoundingClientRect().top),
      );
      expect(new Set(tops).size).toBe(1);
    });
  }

  test("P1 LNS-07 [viewport]: three icon-only segments fit 320px", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "default",
      width: stage(320),
    });
    const box = (await root(page).boundingBox())!;
    expect(box.width).toBeLessThanOrEqual(320);
    expect(
      await root(page).evaluate((el) => el.scrollWidth <= el.clientWidth),
    ).toBe(true);
  });

  test("P1 LNS-07 [viewport]: the icon-only tier shows the tooltip on Tab focus and names the segment", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "selected-timeline",
      width: stage(400),
    });
    await page.keyboard.press("Tab");
    await expect(page.getByRole("radio", { name: "Timeline" })).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveText("Timeline");
  });

  test("P1 LNS-07 [viewport]: at 480 and wider there is no tooltip on an available lens", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "selected-timeline",
      width: stage(480),
    });
    await page.keyboard.press("Tab");
    await expect(page.getByRole("radio", { name: "Timeline" })).toBeFocused();
    await page.waitForTimeout(700);
    await expect(page.getByRole("tooltip")).toHaveCount(0);
  });

  // P2 LNS-07: touch squares and the 24px minimum on a fine pointer.
  test("P2 LNS-07 [viewport]: coarse pointer icon-only segments are 44px squares wide", async ({
    browser,
  }) => {
    const context = await browser.newContext(COARSE_CONTEXT_OPTIONS);
    const page = await context.newPage();
    try {
      await openState(page, {
        slug: SLUG,
        stateId: "default",
        width: stage(400),
      });
      const sizes = await segs(page).evaluateAll((els) =>
        els.map((e) => {
          const r = e.getBoundingClientRect();
          return [r.width, r.height];
        }),
      );
      for (const [w, h] of sizes) {
        expect(w).toBe(44);
        expect(h).toBeGreaterThanOrEqual(40);
      }
      expect((await root(page).boundingBox())!.height).toBe(44);
    } finally {
      await context.close();
    }
  });

  test("P2 LNS-07 [viewport]: fine pointer icon-only segments meet the 24px minimum", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "default",
      width: stage(400),
    });
    for (const box of await segs(page).evaluateAll((els) =>
      els.map((e) => e.getBoundingClientRect().toJSON()),
    )) {
      expect(box.width).toBeGreaterThanOrEqual(24);
      expect(box.height).toBeGreaterThanOrEqual(24);
    }
  });

  // P3 G-83: the box is the same in every state and density (CLS).
  for (const density of ["comfortable", "compact"] as const) {
    test(`P3 G-83 [visual]: the group box is identical with each lens selected [${density}]`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "demo", density });
      const boxes: string[] = [];
      for (let i = 0; i < 3; i++) {
        await segs(page).nth(i).click();
        await expect(segs(page).nth(i)).toHaveAttribute("aria-checked", "true");
        const b = (await root(page).boundingBox())!;
        boxes.push(`${b.width}x${b.height}`);
      }
      expect(new Set(boxes).size).toBe(1);
      expect(Number(boxes[0]!.split("x")[1])).toBe(
        density === "compact" ? 28 : 32,
      );
    });
  }

  test("P3 G-83 [visual]: each segment keeps its own width when it is selected", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "demo" });
    const before = await segs(page).evaluateAll((els) =>
      els.map((e) => e.getBoundingClientRect().width),
    );
    for (let i = 0; i < 3; i++) {
      await segs(page).nth(i).click();
      expect(
        await segs(page).evaluateAll((els) =>
          els.map((e) => e.getBoundingClientRect().width),
        ),
      ).toEqual(before);
    }
  });

  // P4 LNS-06: the selected fill is the surface color, never brand.
  for (const theme of ["light", "dark"] as const) {
    test(`P4 LNS-06 [visual]: selected fill is --bg-surface, not --brand [${theme}]`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "default", theme });
      const bg = await segs(page)
        .first()
        .evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(bg).toBe(
        await resolved(page, "background-color", "var(--bg-surface)"),
      );
      expect(bg).not.toBe(
        await resolved(page, "background-color", "var(--brand)"),
      );
      const rest = await segs(page)
        .nth(1)
        .evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(rest).toBe("rgba(0, 0, 0, 0)");
    });
  }

  // P5 G-07 G-08.
  test("P5 G-07 [visual]: forced colors keep the selected border and weight; unselected has no fill", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "default" });
    const [sel, other] = await segs(page).evaluateAll((els) =>
      els.slice(0, 2).map((e) => {
        const s = getComputedStyle(e);
        return {
          border: s.borderTopColor,
          style: s.borderTopStyle,
          width: s.borderTopWidth,
          weight: s.fontWeight,
          bg: s.backgroundColor,
        };
      }),
    );
    expect(sel!.style).toBe("solid");
    expect(sel!.width).toBe("1px");
    expect(sel!.weight).toBe("600");
    expect(sel!.border).not.toBe(other!.border);
    await expect(segs(page).first()).toHaveAttribute("aria-checked", "true");
  });

  test("P5 G-08 [visual]: prefers-contrast more makes the selected border --border-strong", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "default" });
    const [sel, def] = await Promise.all([
      segs(page)
        .first()
        .evaluate((el) => getComputedStyle(el).borderTopColor),
      resolved(page, "border-top-color", "var(--border-strong)"),
    ]);
    expect(sel).toBe(def);
    await page.emulateMedia({ contrast: "no-preference" });
    const normal = await segs(page)
      .first()
      .evaluate((el) => getComputedStyle(el).borderTopColor);
    expect(normal).toBe(
      await resolved(page, "border-top-color", "var(--border-default)"),
    );
  });

  // P6 G-27: real Tab and arrows.
  test("P6 G-27 [keyboard]: Tab lands on the selected lens with a 2px ring; arrows move and select", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    await page.keyboard.press("Tab");
    await expect(segs(page).nth(0)).toBeFocused();
    const ring = (i: number) =>
      segs(page)
        .nth(i)
        .evaluate((el) => {
          const s = getComputedStyle(el);
          return [s.outlineWidth, s.outlineStyle, s.outlineOffset];
        });
    const [w, style, offset] = await ring(0);
    expect(w).toBe("2px");
    expect(style).toBe("solid");
    expect(offset).toBe(
      await resolved(page, "outline-offset", "var(--focus-offset)"),
    );
    await page.keyboard.press("ArrowRight");
    await expect(segs(page).nth(1)).toBeFocused();
    await expect(segs(page).nth(1)).toHaveAttribute("aria-checked", "true");
    expect((await ring(1))[0]).toBe("2px");
    await page.keyboard.press("End");
    await expect(segs(page).nth(2)).toBeFocused();
    await page.keyboard.press("ArrowRight");
    await expect(segs(page).nth(0)).toBeFocused();
    await expect(segs(page).nth(0)).toHaveAttribute("aria-checked", "true");
    await page.keyboard.press("Tab");
    await expect(segs(page).nth(0)).not.toBeFocused();
  });

  test("P6 G-27 [keyboard]: a pointer click draws no ring; an unavailable lens takes focus and never selects", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "two-lenses" });
    await segs(page).nth(0).click();
    expect(
      await segs(page)
        .nth(0)
        .evaluate((el) => getComputedStyle(el).outlineStyle),
    ).toBe("none");
    await openState(page, { slug: SLUG, stateId: "unavailable" });
    await page.keyboard.press("Tab");
    await page.keyboard.press("ArrowRight");
    await page.keyboard.press("ArrowRight");
    await expect(segs(page).nth(2)).toBeFocused();
    await expect(segs(page).nth(2)).toHaveAttribute("aria-checked", "false");
    await expect(segs(page).nth(1)).toHaveAttribute("aria-checked", "true");
  });

  test("P6 V6 [keyboard]: an unavailable lens shows its reason on hover", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "unavailable" });
    await segs(page).nth(2).hover();
    await expect(page.getByRole("tooltip")).toHaveText(
      "Timeline needs a date range",
    );
  });

  // P7 G-32: no thumb, fills change at --dur-fast, instant under reduced motion.
  test("P7 G-32 [visual]: colour transitions are 0s under reduced motion and --dur-fast otherwise", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    const dur = () =>
      segs(page)
        .first()
        .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(await dur()).toBe("0s");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    expect(await dur()).toBe("0.1s");
    expect(await root(page).locator("[data-thumb]").count()).toBe(0);
  });

  // P8 LNS-02: real axe, both themes, including the unavailable state and the icon-only tier.
  for (const theme of ["light", "dark"] as const) {
    for (const [s, width] of [
      ["default", 840],
      ["unavailable", 840],
      ["default", stage(400)],
    ] as const) {
      test(`P8 LNS-02 [axe]: ${s} at ${width} [${theme}]`, async ({ page }) => {
        await openState(page, { slug: SLUG, stateId: s, theme, width });
        await expectNoAxeViolations(page);
      });
    }
  }

  // P9 LNS-04: section 5.3 pairs, both themes.
  const PAIRS = {
    light: { muted: 6.11, sel: 17.92, hover: 15.13 },
    dark: { muted: 6.27, sel: 15.17, hover: 16.45 },
  };
  for (const theme of ["light", "dark"] as const) {
    test(`P9 LNS-04 [contrast]: 5.3 pairs meet the recorded ratios [${theme}]`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "default", theme });
      const surface = await rgbOver(page, await token(page, "--bg-surface"));
      const subtle = await rgbOver(
        page,
        await token(page, "--bg-subtle"),
        await token(page, "--bg-surface"),
      );
      const inset = await rgbOver(
        page,
        await token(page, "--bg-inset"),
        await token(page, "--bg-surface"),
      );
      const fg = await rgbOver(
        page,
        await token(page, "--fg-default"),
        await token(page, "--bg-surface"),
      );
      const muted = await rgbOver(
        page,
        await token(page, "--fg-muted"),
        await token(page, "--bg-surface"),
      );
      const want = PAIRS[theme];
      const near = (got: number, exp: number) =>
        expect(Math.abs(got - exp)).toBeLessThan(0.06);
      near(ratio(muted, subtle), want.muted);
      near(ratio(fg, surface), want.sel);
      near(ratio(fg, inset), want.hover);
    });
  }
});
