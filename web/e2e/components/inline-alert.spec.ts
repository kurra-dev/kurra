import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("inline-alert");

const SLUG = "inline-alert";
const alert = (page: Page) =>
  page.locator('[data-slot="inline-alert"]').first();

async function rgbOf(page: Page, css: string) {
  return page.evaluate((c) => {
    const ctx = document.createElement("canvas").getContext("2d")!;
    ctx.fillStyle = "#000";
    ctx.fillStyle = c;
    ctx.fillRect(0, 0, 1, 1);
    return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3));
  }, css);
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
const token = (page: Page, t: string) =>
  page.evaluate(
    (n) =>
      getComputedStyle(document.documentElement).getPropertyValue(n).trim(),
    t,
  );

test.describe("inline-alert browser behavior", () => {
  // P1 part 11: under 480 of container width the action goes full width, no overflow.
  test("P1 part 11 [viewport]: action is full width at 479 and content width at 480; no overflow", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "vp-probe" });
    const at = async (w: number) => {
      await page.evaluate((px) => {
        document.getElementById("host")!.style.width = `${px}px`;
      }, w);
      return page.evaluate(() => {
        const a = document.querySelector('[data-slot="inline-alert"]')!;
        const body = a.querySelector(
          '[data-slot="inline-alert-action"]',
        ) as HTMLElement;
        const btn = body.querySelector("button")!;
        return {
          btn: btn.getBoundingClientRect().width,
          cell: body.getBoundingClientRect().width,
          sw: a.scrollWidth,
          cw: a.clientWidth,
          docSw: document.documentElement.scrollWidth,
          docCw: document.documentElement.clientWidth,
        };
      });
    };
    const narrow = await at(479);
    expect(narrow.btn).toBeCloseTo(narrow.cell, 0);
    expect(narrow.sw).toBeLessThanOrEqual(narrow.cw);
    const wide = await at(480);
    expect(wide.btn).toBeLessThan(wide.cell - 20);
    expect(wide.sw).toBeLessThanOrEqual(wide.cw);
  });

  test("P1 G-78 [viewport]: a dialog body at 320 wraps the long body with no overflow", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await openState(page, {
      slug: SLUG,
      stateId: "dialog-body-320",
      width: 318,
    });
    const info = await page.evaluate(() => {
      const a = document.querySelector('[data-slot="inline-alert"]')!;
      const body = a.querySelector('[data-slot="inline-alert-body"]')!;
      const r = document.createRange();
      r.selectNodeContents(body);
      const t = r.getBoundingClientRect();
      const b = a.getBoundingClientRect();
      const btn = a.querySelector("button")!.getBoundingClientRect();
      return {
        sw: a.scrollWidth,
        cw: a.clientWidth,
        docSw: document.documentElement.scrollWidth,
        docCw: document.documentElement.clientWidth,
        textRight: t.right,
        textBottom: t.bottom,
        boxRight: b.right,
        boxBottom: b.bottom,
        lines: Math.round(t.height / 20),
        btnRight: btn.right,
        overflow: getComputedStyle(body).textOverflow,
      };
    });
    expect(info.sw).toBeLessThanOrEqual(info.cw);
    expect(info.docSw).toBeLessThanOrEqual(info.docCw);
    expect(info.textRight).toBeLessThanOrEqual(info.boxRight + 0.5);
    expect(info.textBottom).toBeLessThanOrEqual(info.boxBottom + 0.5);
    expect(info.btnRight).toBeLessThanOrEqual(info.boxRight);
    expect(info.lines).toBeGreaterThan(2);
    expect(info.overflow).toBe("clip");
  });

  // P2 ALT-08: the alert sits at the top of a dialog body, above the content, inside the same region.
  test("P2 ALT-08 [visual]: the alert is the first thing in the dialog body region", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "dialog-body-320" });
    const r = await page.evaluate(() => {
      const body = document.querySelector('[data-slot="dialog-body"]')!;
      const a = body.querySelector('[data-slot="inline-alert"]')!;
      return {
        first: body.firstElementChild === a,
        top: a.getBoundingClientRect().y - body.getBoundingClientRect().y,
      };
    });
    expect(r.first).toBe(true);
    expect(r.top).toBe(16);
  });

  // P3 ALT-01: the same text gives the same height in every tone.
  test("P3 ALT-01 [visual]: height is stable across tones for the same text", async ({
    page,
  }) => {
    const heights: number[] = [];
    for (const tone of ["info", "success", "warning", "error"]) {
      await openState(page, { slug: SLUG, stateId: `tone-${tone}` });
      heights.push((await alert(page).boundingBox())!.height);
    }
    expect(new Set(heights).size).toBe(1);
  });

  // P4 G-07 G-08: contrast more widens the border to full color; forced colors keep glyph, text and a border.
  for (const tone of ["success", "warning", "error"] as const) {
    test(`P4 G-07 [visual]: contrast more makes the ${tone} border the text color`, async ({
      page,
    }) => {
      const id = tone === "error" ? "error-with-action" : tone;
      await openState(page, { slug: SLUG, stateId: id });
      const border = () =>
        alert(page).evaluate((el) => {
          const c = getComputedStyle(el);
          return { b: c.borderTopColor, color: c.color };
        });
      const before = await border();
      expect(before.b).not.toBe(before.color);
      await page.emulateMedia({ contrast: "more" });
      await page.waitForTimeout(100);
      const after = await border();
      expect(after.b).toBe(after.color);
    });
  }

  test("P4 G-08 [visual]: forced colors keep the glyph shape, the text and a 1px border", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "error-with-action" });
    await page.emulateMedia({ forcedColors: "active" });
    await page.waitForTimeout(100);
    const f = await alert(page).evaluate((el) => {
      const svg = el.querySelector("svg")!;
      const b = svg.getBoundingClientRect();
      const c = getComputedStyle(el);
      return {
        w: b.width,
        h: b.height,
        stroke: getComputedStyle(svg).stroke,
        color: c.color,
        borderW: c.borderTopWidth,
        borderStyle: c.borderTopStyle,
        borderColor: c.borderTopColor,
        title: getComputedStyle(
          el.querySelector('[data-slot="inline-alert-title"]')!,
        ).color,
      };
    });
    expect(f.w).toBe(16);
    expect(f.h).toBe(16);
    expect(f.stroke).toBe(f.color);
    expect(f.title).toBe(f.color);
    expect(f.borderW).toBe("1px");
    expect(f.borderStyle).toBe("solid");
    expect(f.borderColor).not.toBe("rgba(0, 0, 0, 0)");
    await expect(alert(page).locator("button")).toBeVisible();
  });

  // P5 G-32 G-33: no motion on load for static; a 100 ms fade for after-action, none under reduced motion.
  test("P5 G-32 G-33 [visual]: no motion on a static alert; after-action fades in 100 ms, none under reduced motion", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "static-error" });
    expect(
      await alert(page).evaluate((el) => getComputedStyle(el).animationName),
    ).toBe("none");

    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: SLUG, stateId: "after-action" });
    const fade = await alert(page).evaluate((el) => {
      const c = getComputedStyle(el);
      return { n: c.animationName, d: c.animationDuration };
    });
    expect(fade.n).not.toBe("none");
    expect(fade.d).toBe("0.1s");

    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.waitForTimeout(100);
    expect(
      await alert(page).evaluate((el) => getComputedStyle(el).animationName),
    ).toBe("none");
  });

  // P6 G-27: real Tab reaches the action then the dismiss, each with the focus ring.
  test("P6 G-27 [keyboard]: real Tab shows the focus ring on the action and on the dismiss", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "warning" });
    const ring = () =>
      page.evaluate(() => {
        const el = document.activeElement!;
        const c = getComputedStyle(el);
        return {
          name: el.getAttribute("aria-label") ?? el.textContent,
          w: c.outlineWidth,
          s: c.outlineStyle,
        };
      });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    const a = await ring();
    expect(a.name).toBe("Rotate credential");
    expect(a.s).toBe("solid");
    expect(parseFloat(a.w)).toBeGreaterThanOrEqual(2);
    await page.keyboard.press("Tab");
    const d = await ring();
    expect(d.name).toBe("Dismiss message");
    expect(d.s).toBe("solid");
    expect(parseFloat(d.w)).toBeGreaterThanOrEqual(2);
  });

  // P7 G-21: coarse pointer, 44px targets.
  test("P7 G-21 [viewport]: on a touch context the action and dismiss are at least 44px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: SLUG, stateId: "warning" });
    const sizes = await page.evaluate(() =>
      [...document.querySelectorAll("[data-slot=inline-alert] button")].map(
        (b) => {
          const r = b.getBoundingClientRect();
          return [
            b.getAttribute("aria-label") ?? b.textContent,
            r.width,
            r.height,
          ];
        },
      ),
    );
    expect(sizes).toHaveLength(2);
    for (const [name, w, h] of sizes) {
      expect(h, `${name} height`).toBeGreaterThanOrEqual(44);
      if (name === "Dismiss") expect(w).toBeGreaterThanOrEqual(44);
    }
    await ctx.close();
  });

  // P9 5.3 [contrast]: the fragment's pairs, plus the brand link on each tint.
  for (const theme of ["light", "dark"] as const) {
    test(`P9 5.3 [contrast]: body, glyph and link pairs pass (${theme})`, async ({
      page,
    }) => {
      const tones = [
        ["success", "--verdict-allow-bg", "--verdict-allow", 5.1],
        ["warning", "--verdict-quarantine-bg", "--verdict-quarantine", 5.1],
        ["error", "--verdict-block-bg", "--verdict-block", 5.1],
        ["info", "--bg-subtle", "--fg-muted", 6.0],
      ] as const;
      for (const [tone, bgTok, glyphTok, glyphMin] of tones) {
        await openState(page, {
          slug: SLUG,
          stateId: tone === "error" ? "error-with-action" : tone,
          theme,
        });
        const bg = await rgbOf(page, await token(page, bgTok));
        const body = await rgbOf(page, await token(page, "--fg-default"));
        const glyph = await rgbOf(page, await token(page, glyphTok));
        expect(ratio(body, bg), `body on ${tone}`).toBeGreaterThanOrEqual(
          theme === "light" ? 14 : 11,
        );
        expect(ratio(glyph, bg), `glyph on ${tone}`).toBeGreaterThanOrEqual(
          theme === "light" ? glyphMin : 5.5,
        );
        // the rendered tint is the token
        const paint = await rgbOf(
          page,
          await alert(page).evaluate(
            (el) => getComputedStyle(el).backgroundColor,
          ),
        );
        expect(paint).toEqual(bg);
      }
      await openState(page, { slug: SLUG, stateId: "link-contrast", theme });
      const brand = await rgbOf(page, await token(page, "--brand"));
      for (const bgTok of [
        "--bg-subtle",
        "--verdict-allow-bg",
        "--verdict-quarantine-bg",
      ]) {
        const bg = await rgbOf(page, await token(page, bgTok));
        expect(ratio(brand, bg), `brand on ${bgTok}`).toBeGreaterThanOrEqual(
          4.5,
        );
      }
    });
  }
});
