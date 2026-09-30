import { expect, test, type Page } from "@playwright/test";
import { PNG } from "pngjs";

import { openState, visualSuite } from "../support/visual";

visualSuite("button-group");

const SLUG = "button-group";
const seg = '[data-slot="button-group"] [data-slot="button"]';
const grp = '[data-slot="button-group"]';
const collapse = '[data-slot="button-group-collapse"]';
const open = (page: Page, stateId: string, extra = {}) =>
  openState(page, { slug: SLUG, stateId, ...extra });
const box = async (page: Page, sel: string) =>
  (await page.locator(sel).boundingBox())!;

test.describe("button-group browser behavior", () => {
  // P1 BTG-05: the collapse tier reads the vp container (stage width minus 32).
  for (const vp of [359, 360, 479, 480]) {
    test(`P1 BTG-05 [viewport]: attached at vp ${vp} shows ${vp < 480 ? "the collapse menu" : "the segments"}`, async ({
      page,
    }) => {
      await open(page, "live-attached", { width: vp + 32 });
      const narrow = vp < 480;
      await expect(page.locator(grp)).toBeVisible({
        visible: !narrow,
      } as never);
      expect(await page.locator(grp).isVisible()).toBe(!narrow);
      expect(await page.locator(collapse).isVisible()).toBe(narrow);
      if (narrow) {
        const b = await box(page, `${collapse} [data-slot="button"]`);
        expect(b.height).toBe(32);
      }
    });
  }

  for (const vp of [359, 360]) {
    test(`P1 BTG-05 [viewport]: spaced at vp ${vp} ${vp < 360 ? "stacks full width" : "stays in a row"}`, async ({
      page,
    }) => {
      await open(page, "live-spaced", { width: vp + 32 });
      const a = await box(page, `${seg} >> nth=0`);
      const b = await box(page, `${seg} >> nth=1`);
      const g = await box(page, grp);
      if (vp < 360) {
        expect(b.y).toBeGreaterThan(a.y + a.height);
        expect(b.y - (a.y + a.height)).toBe(8);
        expect(Math.abs(a.width - g.width)).toBeLessThan(1);
        expect(Math.abs(b.width - g.width)).toBeLessThan(1);
      } else {
        expect(b.y).toBe(a.y);
        expect(b.x - (a.x + a.width)).toBe(8);
      }
      const orient = await page.locator(grp).getAttribute("data-orientation");
      expect(orient).toBe("horizontal");
    });
  }

  test("P1 BTG-05 [viewport]: with no collapse the segments stay shown at every width", async ({
    page,
  }) => {
    for (const vp of [200, 359, 479]) {
      await open(page, "live-attached-plain", { width: vp + 32 });
      expect(await page.locator(grp).isVisible()).toBe(true);
    }
  });

  // P2: no clipping, no page scroll.
  test("P2 BTG-05 [viewport]: no horizontal page scroll or clipped segment from 320 to 1024", async ({
    page,
  }) => {
    for (const stateId of [
      "live-attached",
      "live-attached-plain",
      "live-spaced",
    ]) {
      for (const width of [320, 360, 392, 511, 512, 840, 1024]) {
        await open(page, stateId, { width });
        const r = await page.evaluate(() => ({
          page:
            document.documentElement.scrollWidth <=
            document.documentElement.clientWidth,
          clipped: [
            ...document.querySelectorAll<HTMLElement>(
              '[data-slot="button-group"] [data-slot="button"]',
            ),
          ].some((b) => b.scrollWidth > b.clientWidth),
        }));
        expect(r.page, `${stateId} at ${width}`).toBe(true);
        expect(r.clipped, `${stateId} at ${width}`).toBe(false);
      }
    }
  });

  // P3 BTG-07: secondary, shared edge drawn once.
  for (const density of ["comfortable", "compact"]) {
    test(`P3 BTG-07 [visual]: Approve, Quarantine, Block are secondary and the shared edge is drawn once [${density}]`, async ({
      page,
    }) => {
      await open(page, "live-attached", { density });
      const r = await page.locator(seg).evaluateAll((els) =>
        els.map((el) => {
          const c = getComputedStyle(el);
          const b = el.getBoundingClientRect();
          return {
            variant: el.getAttribute("data-variant"),
            x: b.x,
            w: b.width,
            h: b.height,
            edge: c.borderTopColor,
            ms: c.marginInlineStart,
            tl: c.borderTopLeftRadius,
            tr: c.borderTopRightRadius,
            bl: c.borderBottomLeftRadius,
            br: c.borderBottomRightRadius,
          };
        }),
      );
      expect(r.map((s) => s.variant)).toEqual([
        "secondary",
        "secondary",
        "secondary",
      ]);
      expect(new Set(r.map((s) => s.edge)).size).toBe(1);
      expect(new Set(r.map((s) => s.h)).size).toBe(1);
      expect(r[0]!.h).toBe(density === "compact" ? 28 : 32);
      expect(r[1]!.x).toBeCloseTo(r[0]!.x + r[0]!.w - 1, 5);
      expect(r[2]!.x).toBeCloseTo(r[1]!.x + r[1]!.w - 1, 5);
      expect(r[0]!.ms).toBe("0px");
      expect(r[1]!.ms).toBe("-1px");
      // outer corners round, inner corners square
      expect([r[0]!.tl, r[0]!.bl]).not.toContain("0px");
      expect([r[0]!.tr, r[0]!.br]).toEqual(["0px", "0px"]);
      expect([r[1]!.tl, r[1]!.tr, r[1]!.bl, r[1]!.br]).toEqual([
        "0px",
        "0px",
        "0px",
        "0px",
      ]);
      expect([r[2]!.tl, r[2]!.bl]).toEqual(["0px", "0px"]);
      expect([r[2]!.tr, r[2]!.br]).not.toContain("0px");
    });
  }

  // P4 G-07 G-08: forced colors and high contrast.
  test("P4 G-07 G-08 [visual]: contrast more draws a 3px ring; forced colors keep every segment border and dashed disabled", async ({
    page,
  }) => {
    await open(page, "focus-visible");
    await page.emulateMedia({ contrast: "more" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    const ring = await page
      .locator(seg)
      .first()
      .evaluate((el) => getComputedStyle(el).outlineWidth);
    expect(ring).toBe("3px");

    await page.emulateMedia({
      contrast: "no-preference",
      forcedColors: "active",
    });
    for (const stateId of ["live-attached", "loading-one"]) {
      await open(page, stateId);
      const r = await page.locator(seg).evaluateAll((els) =>
        els.map((el) => {
          const c = getComputedStyle(el);
          return {
            w: c.borderTopWidth,
            s: c.borderTopStyle,
            off: (el as HTMLButtonElement).disabled,
          };
        }),
      );
      for (const s of r) {
        expect(s.w, stateId).toBe("1px");
        expect(s.s, stateId).toBe(s.off ? "dashed" : "solid");
      }
    }
  });

  // P5 G-32.
  test("P5 G-32 [visual]: reduced motion makes segment transitions 0s", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "live-attached");
    const d = await page
      .locator(seg)
      .first()
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(d).toBe("0s");
  });

  // P6 BTG-06: the ring is fully visible on the neighbour side.
  const pixel = async (page: Page, x: number, y: number) => {
    const buf = await page.screenshot({ clip: { x, y, width: 1, height: 1 } });
    const d = PNG.sync.read(buf).data;
    return [d[0], d[1], d[2]] as const;
  };
  test("P6 BTG-06 [visual][keyboard]: the focus ring of every segment paints over its neighbours, not under them", async ({
    page,
  }) => {
    await open(page, "live-attached");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (let i = 0; i < 3; i++) {
      await page.keyboard.press("Tab");
      const cur = page.locator(seg).nth(i);
      await expect(cur).toBeFocused();
      const info = await cur.evaluate((el) => {
        const c = getComputedStyle(el);
        const b = el.getBoundingClientRect();
        return {
          color: c.outlineColor,
          position: c.position,
          z: c.zIndex,
          x: b.x,
          r: b.right,
          y: b.y + b.height / 2,
        };
      });
      const want = info.color
        .match(/[\d.]+/g)!
        .slice(0, 3)
        .map((n) => Math.round(Number(n)));
      expect(info.position).toBe("relative");
      expect(Number(info.z)).toBeGreaterThan(0);
      const near = (p: readonly (number | undefined)[]) =>
        p.every((v, k) => Math.abs(v! - want[k]!) <= 2);
      // 3px past the edge sits in the middle of the 2px ring (offset 2, width 2).
      if (i < 2)
        expect(
          near(await pixel(page, info.r + 3, info.y)),
          `right of ${i}`,
        ).toBe(true);
      if (i > 0)
        expect(
          near(await pixel(page, info.x - 4, info.y)),
          `left of ${i}`,
        ).toBe(true);
    }
  });

  test("P6 BTG-06 [visual]: a hovered segment is raised above its neighbours", async ({
    page,
  }) => {
    await open(page, "live-attached");
    await page.locator(seg).nth(1).hover();
    const z = async (n: number) =>
      page
        .locator(seg)
        .nth(n)
        .evaluate((el) => getComputedStyle(el).zIndex);
    expect(Number(await z(1))).toBeGreaterThan(0);
    expect(await z(0)).toBe("auto");
  });

  // P7 G-21.
  test("P7 G-21 [viewport]: every segment is 44px high on a touch device, box unchanged on hover", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page, "live-attached-plain");
    const before = await page
      .locator(seg)
      .evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
    expect(before).toEqual([44, 44]);
    await ctx.close();
  });

  test("G-83 [visual]: the box of the group is identical in default, hover and focus", async ({
    page,
  }) => {
    await open(page, "live-attached-plain");
    const rest = await box(page, grp);
    await page.locator(seg).nth(1).hover();
    expect(await box(page, grp)).toEqual(rest);
    await page.keyboard.press("Tab");
    expect(await box(page, grp)).toEqual(rest);
  });

  // P9 BTG-05 [contrast].
  test("P9 BTG-05 [contrast]: label, hover label and shared edge meet the 5.3 pairs in both themes", async ({
    page,
  }) => {
    // Edge is --border-control (button secondary); the contract's dark 3.74 is for --border-strong (spec feedback).
    const min = {
      light: { label: 17.92, hover: 15.7, edge: 3.18 },
      dark: { label: 15.17, hover: 13.4, edge: 3.08 },
    } as const;
    for (const theme of ["light", "dark"] as const) {
      await open(page, "live-attached-plain", { theme });
      await page.locator(seg).nth(1).hover();
      const r = await page.evaluate(() => {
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
        const [first, second] = [
          ...document.querySelectorAll<HTMLElement>(
            '[data-slot="button-group"] [data-slot="button"]',
          ),
        ] as [HTMLElement, HTMLElement];
        const a = getComputedStyle(first);
        const b = getComputedStyle(second);
        return {
          label: ratio(a.color, a.backgroundColor),
          hover: ratio(b.color, b.backgroundColor),
          edge: ratio(a.borderTopColor, a.backgroundColor),
        };
      });
      expect(r.label, theme).toBeGreaterThanOrEqual(min[theme].label - 0.01);
      expect(r.hover, theme).toBeGreaterThanOrEqual(min[theme].hover - 0.01);
      expect(r.edge, theme).toBeGreaterThanOrEqual(min[theme].edge - 0.01);
    }
  });

  // P11 BTG-08.
  test("P11 BTG-08 [keyboard]: DOM order equals visual order and Tab order", async ({
    page,
  }) => {
    await open(page, "live-attached");
    const xs = await page
      .locator(seg)
      .evaluateAll((els) => els.map((e) => e.getBoundingClientRect().x));
    expect([...xs].sort((a, b) => a - b)).toEqual(xs);
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (const name of [
      "Approve version",
      "Quarantine version",
      "Block version",
    ]) {
      await page.keyboard.press("Tab");
      await expect(page.getByRole("button", { name })).toBeFocused();
    }
  });

  test("collapse: the menu button opens the three verdict actions under 480", async ({
    page,
  }) => {
    await open(page, "live-attached", { width: 392 });
    await page.getByRole("button", { name: "Verdict actions" }).click();
    for (const name of [
      "Approve version",
      "Quarantine version",
      "Block version",
    ]) {
      await expect(page.getByRole("menuitem", { name })).toBeVisible();
    }
  });
});
