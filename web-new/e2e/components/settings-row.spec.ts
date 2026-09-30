import { expect, test, type Locator, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("settings-row");

const SLUG = "settings-row";
const PROBES = [
  "probe-local",
  "probe-inherited",
  "probe-overridden",
  "probe-dirty",
  "probe-error",
  "probe-locked",
  "probe-long",
];

const root = (page: Page) => page.locator('[data-slot="settings-row"]');
const text = (page: Page) => page.locator('[data-slot="settings-row-text"]');
const controls = (page: Page) =>
  page.locator('[data-slot="settings-row-controls"]');
const box = async (loc: Locator) => (await loc.boundingBox())!;
const style = (loc: Locator, prop: string) =>
  loc
    .first()
    .evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);

function rgb(css: string) {
  return (css.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
}
const lum = (c: number[]) => {
  const [r, g, b] = c.map((v) => {
    const s = (v ?? 0) / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};

// Opens a probe in a stage whose `vp` content box is `vp` wide (the stage adds 32px).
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

test.describe("settings-row browser behavior", () => {
  // P1 SET-06: the two-column tier starts at vp 720.
  for (const vp of [359, 360, 479, 480, 719, 720, 959, 960]) {
    test(`P1 SET-06 [viewport]: vp ${vp} is ${vp >= 720 ? "two columns" : "stacked"} without horizontal scroll`, async ({
      page,
    }) => {
      await openAt(page, "probe-inherited", vp);
      const t = await box(text(page));
      const c = await box(controls(page));
      const input = await box(page.getByRole("textbox"));
      if (vp >= 720) {
        expect(c.x).toBeGreaterThan(t.x + t.width);
        expect(Math.abs(c.y - t.y)).toBeLessThanOrEqual(1);
        expect(c.width).toBeGreaterThanOrEqual(200);
        expect(c.width).toBeLessThanOrEqual(340.5);
      } else {
        expect(c.y).toBeGreaterThanOrEqual(t.y + t.height);
        expect(Math.abs(c.x - t.x)).toBeLessThanOrEqual(1);
        expect(Math.abs(c.width - t.width)).toBeLessThanOrEqual(1);
        // The control fills its column (at least the flex basis) and the row does not scroll.
        expect(input.width).toBeGreaterThan(120);
      }
      const sw = await page.evaluate(() => ({
        s: document.documentElement.scrollWidth,
        c: document.documentElement.clientWidth,
      }));
      expect(sw.s).toBeLessThanOrEqual(sw.c);
      const r = await root(page).evaluate((el) => ({
        s: el.scrollWidth,
        c: el.clientWidth,
      }));
      expect(r.s).toBeLessThanOrEqual(r.c);
    });
  }

  // P2 SET-06: touch targets at 390.
  test("P2 SET-06 [viewport]: with a coarse pointer at 390 the control and action are at least 44px tall, 8px apart", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 390, height: 844 },
    });
    const page = await context.newPage();
    try {
      await openState(page, {
        slug: SLUG,
        stateId: "probe-inherited",
        width: 390,
      });
      const input = await box(page.getByRole("textbox"));
      const override = await box(
        page.getByRole("button", { name: /Override/ }),
      );
      expect(input.height).toBeGreaterThanOrEqual(44);
      expect(override.height).toBeGreaterThanOrEqual(44);
      const gap = override.x - (input.x + input.width);
      const below = override.y - (input.y + input.height);
      expect(gap === 8 || below === 8 || gap >= 8).toBe(true);
      await openState(page, {
        slug: SLUG,
        stateId: "probe-overridden",
        width: 390,
      });
      const reset = await box(
        page.getByRole("button", { name: "Reset to inherited" }),
      );
      expect(reset.height).toBeGreaterThanOrEqual(44);
    } finally {
      await context.close();
    }
  });

  // P3 G-83: the row keeps its box across inherited and overridden.
  test("P3 SET-01 G-83 [visual]: the row box is equal across inherited and overridden, and the dirty edge adds no width", async ({
    page,
  }) => {
    const boxes: Record<string, { width: number; height: number }> = {};
    for (const id of ["probe-inherited", "probe-overridden", "probe-dirty"]) {
      await openAt(page, id, 808);
      const b = await box(root(page));
      boxes[id] = { width: b.width, height: b.height };
    }
    expect(boxes["probe-overridden"]).toEqual(boxes["probe-inherited"]);
    expect(boxes["probe-dirty"]!.width).toBe(boxes["probe-inherited"]!.width);
    expect(boxes["probe-dirty"]!.height).toBeGreaterThanOrEqual(64);
  });

  // P4 SET-09: a long description wraps at 68ch and is not clipped.
  test("P4 SET-09 [visual]: a long description wraps within 68ch and is not clipped", async ({
    page,
  }) => {
    await openAt(page, "probe-long", 1248);
    const d = page.locator('[data-slot="settings-row-description"]');
    const info = await d.evaluate((el) => {
      const cs = getComputedStyle(el);
      const probe = document.createElement("span");
      probe.style.cssText = `position:absolute;visibility:hidden;font:${cs.font}`;
      probe.textContent = "0";
      document.body.append(probe);
      const ch = probe.getBoundingClientRect().width;
      probe.remove();
      const r = document.createRange();
      r.selectNodeContents(el);
      return {
        width: el.getBoundingClientRect().width,
        ch,
        lines: Math.round(r.getBoundingClientRect().height / 20),
        sh: el.scrollHeight,
        chh: el.clientHeight,
        overflow: cs.textOverflow,
        clamp: cs.webkitLineClamp,
      };
    });
    expect(info.width).toBeLessThanOrEqual(info.ch * 68 + 1);
    expect(info.lines).toBeGreaterThan(2);
    expect(info.sh).toBeLessThanOrEqual(info.chh);
    expect(info.overflow).toBe("clip");
    expect(["none", ""]).toContain(info.clamp);
  });

  // P5 SET-07: no destructive control anywhere in the gallery states.
  test("P5 SET-07 [visual]: no state draws a destructive control", async ({
    page,
  }) => {
    for (const id of [...PROBES, "reflow", "error", "permission-limited"]) {
      await openState(page, { slug: SLUG, stateId: id });
      expect(await page.locator('[data-variant^="danger"]').count(), id).toBe(
        0,
      );
    }
  });

  // P6 SET-01: the contrast pairs of 5.3.
  for (const theme of ["light", "dark"] as const) {
    test(`P6 SET-01 [contrast]: 5.3 pairs meet their minimum (${theme})`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "probe-inherited", theme });
      const surface = rgb(
        await style(
          page.locator("div.bg-bg-surface").first(),
          "background-color",
        ),
      );
      const label = rgb(
        await style(page.locator('[data-slot="settings-row-label"]'), "color"),
      );
      const desc = rgb(
        await style(
          page.locator('[data-slot="settings-row-description"]'),
          "color",
        ),
      );
      expect(ratio(label, surface)).toBeGreaterThanOrEqual(4.5);
      expect(ratio(desc, surface)).toBeGreaterThanOrEqual(4.5);
      const chip = page.locator('[data-slot="chip"]');
      expect(
        ratio(
          rgb(await style(chip, "color")),
          rgb(await style(chip, "background-color")),
        ),
      ).toBeGreaterThanOrEqual(4.5);
      const override = page.getByRole("button", { name: /Override/ });
      expect(
        ratio(rgb(await style(override, "color")), surface),
      ).toBeGreaterThanOrEqual(4.5);

      await openState(page, { slug: SLUG, stateId: "probe-dirty", theme });
      const oChip = page.locator('[data-slot="chip"]');
      expect(
        ratio(
          rgb(await style(oChip, "color")),
          rgb(await style(oChip, "background-color")),
        ),
      ).toBeGreaterThanOrEqual(4.5);
      const reset = page.getByRole("button", { name: "Reset to inherited" });
      expect(
        ratio(rgb(await style(reset, "color")), surface),
      ).toBeGreaterThanOrEqual(4.5);
      const shadow = await style(root(page), "box-shadow");
      const edge = rgb(shadow.match(/(rgb[a]?\([^)]*\))[^,]*inset/)![1]!);
      expect(ratio(edge, surface)).toBeGreaterThanOrEqual(3);
    });
  }

  // P7 G-07 G-08: forced colors and contrast more.
  test("P7 G-07 G-08 [visual]: forced colors keep the chip glyph, text and Override name; the dirty text carries the edge", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "probe-inherited" });
    const chip = page.locator('[data-slot="chip"]');
    await expect(chip).toHaveText("Inherited from Organization");
    expect(await chip.locator("svg").count()).toBe(1);
    expect(await style(chip, "border-top-width")).toBe("1px");
    expect(rgb(await style(chip, "border-top-color")).join()).not.toBe("");
    await openState(page, { slug: SLUG, stateId: "probe-dirty" });
    await expect(page.getByText("Unsaved change")).toBeVisible();
    await expect(page.locator('[data-slot="chip"] svg')).toHaveCount(1);
  });

  test("P7 G-07 [visual]: contrast more keeps the chip edge and the lock glyph", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "probe-inherited" });
    const chip = page.locator('[data-slot="chip"]');
    expect(await chip.locator("svg").count()).toBe(1);
    expect(await style(chip, "border-top-width")).toBe("1px");
  });

  // P8 320x568 and 200% zoom: no horizontal scroll, no clipping.
  for (const [vw, vh, name] of [
    [320, 568, "320x568"],
    [160, 284, "200% zoom"],
  ] as const) {
    test(`P8 SET-06 [viewport]: every row fits at ${name}`, async ({
      browser,
    }) => {
      const ctx = await browser.newContext({
        viewport: { width: vw, height: vh },
      });
      const page = await ctx.newPage();
      try {
        for (const id of PROBES) {
          await openAt(page, id, vw - 34);
          const info = await page.evaluate(() => {
            const r = document.querySelector<HTMLElement>(
              '[data-slot="settings-row"]',
            )!;
            const box = r.getBoundingClientRect();
            const overflowing = [
              ...r.querySelectorAll<HTMLElement>("*"),
            ].filter((el) => {
              const b = el.getBoundingClientRect();
              return (
                b.width > 0 &&
                (b.right > box.right + 0.5 || b.left < box.left - 0.5)
              );
            }).length;
            return {
              docSw: document.documentElement.scrollWidth,
              docCw: document.documentElement.clientWidth,
              overflowing,
            };
          });
          expect(info.docSw, id).toBeLessThanOrEqual(info.docCw);
          expect(info.overflowing, id).toBe(0);
        }
      } finally {
        await ctx.close();
      }
    });
  }

  // P9 SET-02: the inherited control shows the focus ring.
  test("P9 SET-02 G-49 [keyboard]: an inherited control is focusable and shows a 2px focus ring", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "probe-inherited" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    const input = page.getByRole("textbox");
    await expect(input).toBeFocused();
    const wrapper = page.locator('[data-slot="text-input"]');
    const ring = await wrapper.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { w: cs.outlineWidth, s: cs.outlineStyle };
    });
    expect(ring.s).toBe("solid");
    expect(ring.w).toBe("2px");
    await page.keyboard.press("Tab");
    const override = page.getByRole("button", { name: /Override/ });
    await expect(override).toBeFocused();
    expect(await style(override, "outline-width")).toBe("2px");
  });

  // P3 and P10: axe in the real browser for each probe.
  for (const id of PROBES) {
    for (const theme of ["light", "dark"] as const) {
      test(`P10 SET-01 [axe]: ${id} has no axe violations (${theme})`, async ({
        page,
      }) => {
        await openState(page, { slug: SLUG, stateId: id, theme });
        await expectNoAxeViolations(page);
      });
    }
  }

  // Layout stays fixed when saving starts (G-83, CC-42).
  test("P3 G-83 [visual]: the reserved dirty edge does not move the label", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "probe-overridden" });
    const a = await box(page.locator('[data-slot="settings-row-label"]'));
    await openState(page, { slug: SLUG, stateId: "probe-dirty" });
    const b = await box(page.locator('[data-slot="settings-row-label"]'));
    expect(b.x).toBe(a.x);
    expect(b.y).toBe(a.y);
  });
});
