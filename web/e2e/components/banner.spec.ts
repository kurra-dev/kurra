import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("banner");

const box = async (page: Page, sel: string) => {
  const b = await page.locator(sel).first().boundingBox();
  if (!b) throw new Error(`no box for ${sel}`);
  return b;
};

// Content width of the harness vp container (stage width minus 32). A page banner spans the
// viewport, so the cell spans every column of the harness grid instead of one 200px track.
async function setVp(page: Page, vp: number) {
  await page.evaluate((w) => {
    (document.querySelector(".stage") as HTMLElement).style.width =
      `${w + 32}px`;
    (document.querySelector(".state") as HTMLElement).style.gridColumn =
      "1 / -1";
  }, vp);
}

const ratio = (a: number[], b: number[]) => {
  const lum = (c: number[]) => {
    const [r, g, bl] = c.map((v) => {
      const s = v / 255;
      return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r! + 0.7152 * g! + 0.0722 * bl!;
  };
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};

test.describe("banner browser behavior", () => {
  test("P1 part 11 [viewport]: 480 is one row, 479 puts the action under the text, no overflow", async ({
    page,
  }) => {
    await openState(page, { slug: "banner", stateId: "warning-dismissible" });
    const check = async (vp: number) => {
      await setVp(page, vp);
      const root = await box(page, '[data-slot="banner"]');
      const msg = await box(page, '[data-slot="banner-message"]');
      const act = await box(page, '[data-slot="banner-action"] > *');
      const dis = await box(page, '[data-slot="banner-dismiss"]');
      const overflow = await page.evaluate(() => {
        const el = document.querySelector(
          '[data-slot="banner"]',
        ) as HTMLElement;
        return el.scrollWidth <= el.clientWidth;
      });
      return { root, msg, act, dis, overflow };
    };
    const wide = await check(480);
    expect(wide.act.y).toBeLessThan(wide.msg.y + wide.msg.height);
    expect(wide.act.width).toBeLessThan(wide.root.width / 2);
    expect(wide.overflow).toBe(true);
    const narrow = await check(479);
    expect(narrow.act.y).toBeGreaterThanOrEqual(
      narrow.msg.y + narrow.msg.height,
    );
    expect(Math.abs(narrow.act.width - (narrow.root.width - 34))).toBeLessThan(
      2,
    );
    expect(narrow.dis.y).toBeLessThan(narrow.act.y);
    expect(narrow.dis.x + narrow.dis.width).toBeGreaterThan(
      narrow.root.x + narrow.root.width - 24,
    );
    expect(narrow.overflow).toBe(true);
    for (const vp of [360, 359]) expect((await check(vp)).overflow).toBe(true);
  });

  test("P2 BNR-02 [viewport]: in flow, never sticky, full width, scrolls away", async ({
    page,
  }) => {
    await openState(page, { slug: "banner", stateId: "warning-dismissible" });
    for (const [w, h] of [
      [320, 568],
      [1366, 600],
      [2560, 1080],
    ] as const) {
      await page.setViewportSize({ width: w, height: h });
      const style = await page.evaluate(() => {
        const el = document.querySelector(
          '[data-slot="banner"]',
        ) as HTMLElement;
        const cs = getComputedStyle(el);
        return {
          position: cs.position,
          w: el.getBoundingClientRect().width,
          parent: (el.parentElement as HTMLElement).getBoundingClientRect()
            .width,
        };
      });
      expect(["static", "relative"]).toContain(style.position);
      expect(Math.abs(style.w - style.parent)).toBeLessThan(1);
    }
    await page.setViewportSize({ width: 800, height: 200 });
    await page.evaluate(() => {
      const spacer = document.createElement("div");
      spacer.style.height = "3000px";
      document.body.append(spacer);
      window.scrollTo(0, 1500);
    });
    const b = await box(page, '[data-slot="banner"]');
    expect(b.y + b.height).toBeLessThan(0);
  });

  test("P3 BNR-03 / G-83 [visual]: tones with the same text have the same box height", async ({
    page,
  }) => {
    await openState(page, { slug: "banner", stateId: "tones-same-text" });
    const heights = await page
      .locator('[data-slot="banner"]')
      .evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
    expect(heights).toHaveLength(3);
    expect(new Set(heights).size).toBe(1);
  });

  test("P4 G-07 G-08 [visual]: contrast more gives a current-color border, forced colors keep the glyph", async ({
    page,
  }) => {
    await openState(page, { slug: "banner", stateId: "warning-dismissible" });
    await page.emulateMedia({ contrast: "more" });
    const more = await page.evaluate(() => {
      const el = document.querySelector('[data-slot="banner"]') as HTMLElement;
      const cs = getComputedStyle(el);
      return { border: cs.borderTopColor, color: cs.color };
    });
    expect(more.border).toBe(more.color);
    await page.emulateMedia({
      contrast: "no-preference",
      forcedColors: "active",
    });
    const forced = await page.evaluate(() => {
      const el = document.querySelector('[data-slot="banner"]') as HTMLElement;
      const g = el.querySelector("svg") as SVGElement;
      const r = g.getBoundingClientRect();
      return {
        border: getComputedStyle(el).borderTopWidth,
        gw: r.width,
        label: el.textContent,
      };
    });
    expect(forced.border).toBe("1px");
    expect(forced.gw).toBeGreaterThan(0);
    expect(forced.label).toContain("Warning");
  });

  test("P5 G-33 [visual]: no animation or transition runs on load", async ({
    page,
  }) => {
    await openState(page, { slug: "banner", stateId: "warning-dismissible" });
    // Button's busy slot holds an invisible spinner that always runs; only visible motion counts.
    const visibleAnims = () =>
      page.evaluate(
        () =>
          (document.querySelector('[data-slot="banner"]') as HTMLElement)
            .getAnimations({ subtree: true })
            .filter(
              (a) =>
                !(a.effect as KeyframeEffect).target?.closest(".invisible"),
            ).length,
      );
    expect(await visibleAnims()).toBe(0);
    const t = await page.evaluate(
      () =>
        getComputedStyle(
          document.querySelector('[data-slot="banner"]') as HTMLElement,
        ).transitionDuration,
    );
    expect(t).toBe("0s");
    await page.emulateMedia({ reducedMotion: "reduce" });
    expect(await visibleAnims()).toBe(0);
  });

  test("P6 G-27 [keyboard]: real Tab shows a 2px ring on the action, 3px with contrast more", async ({
    page,
  }) => {
    await openState(page, { slug: "banner", stateId: "warning-dismissible" });
    await page.keyboard.press("Tab");
    const action = page.getByRole("button", { name: "View Kurra license" });
    await expect(action).toBeFocused();
    const width = () =>
      action.evaluate((el) => getComputedStyle(el).outlineWidth);
    expect(await width()).toBe("2px");
    await page.emulateMedia({ contrast: "more" });
    expect(await width()).toBe("3px");
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("button", { name: "Dismiss Kurra license expiry" }),
    ).toBeFocused();
  });

  test("P7 G-21 [viewport]: a coarse pointer gives 44px action and dismiss targets", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: "banner", stateId: "warning-dismissible" });
    const act = await box(page, '[data-slot="banner-action"] > *');
    const dis = await box(page, '[data-slot="banner-dismiss"] > *');
    expect(act.height).toBe(44);
    expect(dis.width).toBeGreaterThanOrEqual(44);
    expect(dis.height).toBeGreaterThanOrEqual(44);
    await ctx.close();
  });

  test("P9 part 7 [contrast]: text, glyph and link pairs of every tone pass in both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await openState(page, {
        slug: "banner",
        stateId: "tones-same-text",
        theme,
      });
      const rows = await page.evaluate(() => {
        const px = (css: string) => {
          const c = document.createElement("canvas");
          c.width = c.height = 1;
          const ctx = c.getContext("2d")!;
          ctx.fillStyle = css;
          ctx.fillRect(0, 0, 1, 1);
          return [...ctx.getImageData(0, 0, 1, 1).data].slice(0, 3);
        };
        return [
          ...document.querySelectorAll<HTMLElement>('[data-slot="banner"]'),
        ].map((el) => {
          const cs = getComputedStyle(el);
          const glyph = getComputedStyle(
            el.querySelector('[data-slot="banner-glyph"]') as HTMLElement,
          );
          const probe = document.createElement("a");
          probe.href = "#";
          probe.className = "text-brand";
          el.append(probe);
          const brand = getComputedStyle(probe).color;
          probe.remove();
          return {
            text: px(cs.color),
            bg: px(cs.backgroundColor),
            glyph: px(glyph.color),
            brand: px(brand),
          };
        });
      });
      for (const r of rows) {
        expect(ratio(r.text, r.bg)).toBeGreaterThanOrEqual(4.5);
        expect(ratio(r.glyph, r.bg)).toBeGreaterThanOrEqual(3);
        expect(ratio(r.brand, r.bg)).toBeGreaterThanOrEqual(4.5);
      }
    }
  });
});
