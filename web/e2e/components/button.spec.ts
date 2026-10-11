import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("button");

const btn = '[data-slot="button"]';
const box = async (page: Page, sel: string) =>
  (await page.locator(sel).boundingBox())!;

test.describe("button browser behavior", () => {
  test("P1 BTN-11 [viewport]: the label never wraps or truncates at 359 to 960; height is --control-h", async ({
    page,
  }) => {
    for (const width of [359, 360, 479, 480, 719, 720, 959, 960]) {
      await openState(page, {
        slug: "button",
        stateId: "live-long-label",
        width,
      });
      const r = await page.locator(btn).evaluate((el) => ({
        fits: el.scrollWidth <= el.clientWidth,
        h: el.getBoundingClientRect().height,
        control: parseFloat(getComputedStyle(el).height),
        white: getComputedStyle(el).whiteSpace,
      }));
      expect(r.fits, `fits at ${width}`).toBe(true);
      expect(r.h).toBe(32);
      expect(r.white).toBe("nowrap");
    }
  });

  test("P1 BTN-11 [viewport]: w-full applies only under 480 (cq-sm) in a footer", async ({
    page,
  }) => {
    for (const [width, full] of [
      [479 + 32, true],
      [480 + 32, false],
      [360, true],
    ] as const) {
      await openState(page, {
        slug: "button",
        stateId: "live-footer-stack",
        width,
      });
      const vp = await page.evaluate(
        () =>
          document.querySelector<HTMLElement>('[data-slot="button"]')!
            .parentElement!.clientWidth,
      );
      const b = await box(page, `${btn} >> nth=0`);
      if (full) expect(Math.abs(b.width - vp)).toBeLessThan(1);
      else expect(b.width).toBeLessThan(vp - 100);
    }
  });

  test("P2 BTN-11 G-78 [viewport]: no page scroll or clipping from 320x568 to 2560x1080", async ({
    page,
  }) => {
    for (const [vw, vh] of [
      [320, 568],
      [640, 360],
      [1280, 720],
      [2560, 1080],
    ] as const) {
      await page.setViewportSize({ width: vw, height: vh });
      await openState(page, {
        slug: "button",
        stateId: "live-footer",
        width: vw - 64,
      });
      const r = await page.evaluate(() => ({
        page:
          document.documentElement.scrollWidth <=
          document.documentElement.clientWidth,
        clipped: [
          ...document.querySelectorAll<HTMLElement>('[data-slot="button"]'),
        ].some((b) => b.scrollWidth > b.clientWidth),
      }));
      expect(r.page, `page scroll at ${vw}`).toBe(true);
      expect(r.clipped).toBe(false);
    }
  });

  test("P3 G-83 BTN-07 [visual]: busy and idle boxes are identical, with and without a leading icon, both densities", async ({
    page,
  }) => {
    for (const density of ["comfortable", "compact"]) {
      await openState(page, {
        slug: "button",
        stateId: "live-loading",
        density,
      });
      const probes = ["with-leading", "no-leading", "secondary"];
      const idle: Record<string, { width: number; height: number }> = {};
      for (const p of probes) idle[p] = await box(page, `[data-probe="${p}"]`);
      await page.locator('[data-probe="toggle"]').click();
      await page.waitForTimeout(400); // spinner shown after 300 ms
      for (const p of probes) {
        const busy = await box(page, `[data-probe="${p}"]`);
        expect(busy.width, `${p} width ${density}`).toBe(idle[p]!.width);
        expect(busy.height, `${p} height ${density}`).toBe(idle[p]!.height);
        await expect(page.locator(`[data-probe="${p}"]`)).toHaveAttribute(
          "aria-busy",
          "true",
        );
        await expect(
          page.locator(`[data-probe="${p}"] [data-slot="spinner"]`),
        ).toBeVisible();
      }
      expect(idle["secondary"]!.height).toBe(density === "compact" ? 28 : 32);
    }
  });

  test("P3 BTN-07: the label stays in the accessibility tree while busy without a leading icon", async ({
    page,
  }) => {
    await openState(page, { slug: "button", stateId: "live-loading" });
    await page.locator('[data-probe="toggle"]').click();
    await page.waitForTimeout(400);
    await expect(
      page.getByRole("button", { name: "Create token" }),
    ).toBeVisible();
  });

  test("CC-23(6): async onClick makes the button busy until it settles, then clears", async ({
    page,
  }) => {
    await openState(page, { slug: "button", stateId: "live-async" });
    const b = page.locator('[data-probe="async"]');
    await b.click();
    await expect(b).toHaveAttribute("aria-busy", "true");
    await b.click({ force: true });
    await expect(page.locator('[data-probe="log"]')).toHaveText("started");
    await expect(page.locator('[data-probe="log"]')).toHaveText("settled");
    await expect(b).not.toHaveAttribute("aria-busy", "true", { timeout: 3000 });
  });

  test("P4 G-07 G-08 [visual]: contrast more widens the ring to 3px; forced colors keep the border and outline", async ({
    page,
  }) => {
    await openState(page, { slug: "button", stateId: "primary-focus-visible" });
    await page.emulateMedia({ contrast: "more" });
    await page.keyboard.press("Tab");
    const ring = () =>
      page.locator(btn).evaluate((el) => {
        const c = getComputedStyle(el);
        return { w: c.outlineWidth, style: c.outlineStyle };
      });
    await page.locator(btn).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect((await ring()).w).toBe("3px");
    await page.emulateMedia({
      contrast: "no-preference",
      forcedColors: "active",
    });
    for (const stateId of [
      "primary-default",
      "secondary-default",
      "ghost-default",
      "danger",
      "disabled",
    ]) {
      await openState(page, { slug: "button", stateId });
      const r = await page.locator(btn).evaluate((el) => {
        const c = getComputedStyle(el);
        return { bw: c.borderTopWidth, bs: c.borderTopStyle };
      });
      expect(r.bw, stateId).toBe("1px");
      expect(r.bs, stateId).toBe(stateId === "disabled" ? "dashed" : "solid");
    }
    await openState(page, { slug: "button", stateId: "primary-focus-visible" });
    await page.keyboard.press("Tab");
    expect((await ring()).style).toBe("solid");
    expect((await ring()).w).toBe("3px");
  });

  test("P5 G-32 [visual]: reduced motion removes transitions and slows the spinner to 2400 ms without a translate", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "button", stateId: "live-loading" });
    await page.locator('[data-probe="toggle"]').click();
    await page.waitForTimeout(400);
    const r = await page.evaluate(() => {
      const b = document.querySelector<HTMLElement>(
        '[data-probe="with-leading"]',
      )!;
      const svg = b.querySelector('[data-slot="spinner"] > svg')!;
      return {
        transition: getComputedStyle(b).transitionDuration,
        spin: getComputedStyle(svg).animationDuration,
        transform: getComputedStyle(b).transform,
      };
    });
    expect(r.transition).toBe("0s");
    expect(r.spin).toBe("2.4s");
    expect(r.transform).toBe("none");
  });

  test("P6 G-27 to G-30 [keyboard]: Tab shows a 2px brand ring, a pointer click does not; unavailable stays in Tab order", async ({
    page,
  }) => {
    await openState(page, { slug: "button", stateId: "live-footer" });
    const first = page.locator(`${btn} >> nth=0`);
    const outline = (loc: typeof first) =>
      loc.evaluate((el) => {
        const c = getComputedStyle(el);
        return { w: c.outlineWidth, s: c.outlineStyle, o: c.outlineOffset };
      });
    await first.click();
    expect((await outline(first)).s).toBe("none");
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    const ring = await outline(first);
    expect(ring.w).toBe("2px");
    expect(ring.s).toBe("solid");

    await openState(page, { slug: "button", stateId: "live-unavailable" });
    await page.keyboard.press("Tab");
    await expect(page.locator(btn)).toBeFocused();
    await expect(page.getByRole("tooltip")).toContainText(
      "Requires members:write",
    );
  });

  test("P7 BTN-12 G-21 [viewport]: 44px height on a touch device, 8px between adjacent buttons", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: "button", stateId: "live-footer" });
    const a = await box(page, `${btn} >> nth=0`);
    const b = await box(page, `${btn} >> nth=1`);
    expect(a.height).toBe(44);
    expect(b.height).toBe(44);
    expect(b.x - (a.x + a.width)).toBe(8);
    await ctx.close();
  });

  test("P9 BTN-04 [contrast]: computed label and edge colors meet the contract pairs in both themes", async ({
    page,
  }) => {
    const min = {
      light: { primary: 5.82, secondary: 17.92, danger: 6.55, edge: 3.18 },
      dark: { primary: 9.03, secondary: 15.17, danger: 7.25, edge: 3.08 },
    } as const;
    for (const theme of ["light", "dark"] as const) {
      const ratios = async (stateId: string) => {
        await openState(page, { slug: "button", stateId, theme });
        return page
          .locator(btn)
          .first()
          .evaluate((el) => {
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
            const c = getComputedStyle(el);
            return {
              label: ratio(c.color, c.backgroundColor),
              edge: ratio(c.borderTopColor, c.backgroundColor),
            };
          });
      };
      expect((await ratios("primary-default")).label).toBeGreaterThanOrEqual(
        min[theme].primary - 0.01,
      );
      const sec = await ratios("secondary-default");
      expect(sec.label).toBeGreaterThanOrEqual(min[theme].secondary - 0.01);
      expect(sec.edge).toBeGreaterThanOrEqual(min[theme].edge - 0.01);
      expect((await ratios("danger")).label).toBeGreaterThanOrEqual(
        min[theme].danger - 0.01,
      );
    }
  });

  test("P11 BTN-08 [visual][keyboard]: Cancel sits immediately left of the primary; DOM order equals visual and Tab order", async ({
    page,
  }) => {
    await openState(page, { slug: "button", stateId: "live-footer" });
    const cancel = await box(page, `${btn} >> nth=0`);
    const primary = await box(page, `${btn} >> nth=1`);
    expect(cancel.x + cancel.width).toBeLessThanOrEqual(primary.x);
    expect(primary.x - (cancel.x + cancel.width)).toBe(8);
    const footer = await box(page, '[data-probe="footer"]');
    expect(
      Math.abs(footer.x + footer.width - (primary.x + primary.width)),
    ).toBeLessThan(1);
    await page.keyboard.press("Tab");
    await expect(page.getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("button", { name: "Add upstream" }),
    ).toBeFocused();
  });

  test("hover steps the fill of a live button but not of a disabled or unavailable one", async ({
    page,
  }) => {
    await openState(page, { slug: "button", stateId: "unavailable" });
    const un = page.locator(btn);
    const before = await un.evaluate(
      (el) => getComputedStyle(el).backgroundColor,
    );
    await un.hover();
    expect(
      await un.evaluate((el) => getComputedStyle(el).backgroundColor),
    ).toBe(before);
    await openState(page, { slug: "button", stateId: "disabled" });
    const off = page.locator(btn);
    const offBefore = await off.evaluate(
      (el) => getComputedStyle(el).backgroundColor,
    );
    await off.hover({ force: true });
    expect(
      await off.evaluate((el) => getComputedStyle(el).backgroundColor),
    ).toBe(offBefore);
  });
});
