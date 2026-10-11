import { expect, test, type Locator, type Page } from "@playwright/test";

import { expectNoAxeViolations, visualSuite } from "../support/visual";

visualSuite("detail-layout");

const SLUG = "detail-layout";
type Theme = "light" | "dark";

// Stage width is the border box; the `vp` content box is 32px narrower (CC-58).
const stage = (content: number) => content + 32;

async function open(
  page: Page,
  stateId: string,
  o: { content?: number; width?: number; theme?: Theme } = {},
) {
  const width = o.width ?? stage(o.content ?? 1000);
  await page.setViewportSize({ width: width + 64, height: 900 });
  await goto(page, stateId, width, o.theme ?? "light");
}

// The cell spans the whole stage content (the specimen grid gives this page one full-width column).
async function goto(page: Page, stateId: string, width: number, theme: Theme) {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, theme, w: String(width), cw: String(width - 32) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

const box = async (loc: Locator, nth = 0) => {
  const b = await loc.nth(nth).boundingBox();
  if (!b) throw new Error("no box");
  return b;
};
const main = (p: Page) => p.locator('[data-slot="detail-layout-main"]');
const side = (p: Page) => p.locator('[data-slot="detail-layout-sidebar"]');
const panels = (p: Page) => p.locator('[data-slot="detail-layout-panel"]');
const noHScroll = (p: Page) =>
  p.evaluate(
    () =>
      document.documentElement.scrollWidth <=
      document.documentElement.clientWidth,
  );

test.describe("detail-layout geometry", () => {
  // P1 DTL-01, DTL-11
  test("P1 DTL-01 DTL-11 [viewport]: at 960 of content the split is 70/30 with a 24px gap", async ({
    page,
  }) => {
    await open(page, "package-detail", { content: 960 });
    const m = await box(main(page));
    const s = await box(side(page));
    expect(m.width / (m.width + s.width)).toBeCloseTo(0.7, 2);
    expect(s.x - (m.x + m.width)).toBeCloseTo(24, 1);
    expect(s.y).toBeCloseTo(m.y, 0);
  });

  test("P1 DTL-01 [viewport]: at 959 of content it is one column", async ({
    page,
  }) => {
    await open(page, "package-detail", { content: 959 });
    const m = await box(main(page));
    const s = await box(side(page));
    expect(s.y).toBeGreaterThanOrEqual(m.y + m.height);
    expect(s.width).toBeCloseTo(m.width, 0);
  });

  test("P1 DTL-01 R-21 [viewport]: at 1600 of content the sidebar is 420px, not 472, and main takes the rest", async ({
    page,
  }) => {
    await open(page, "package-detail", { content: 1600 });
    const m = await box(main(page));
    const s = await box(side(page));
    expect(s.width).toBeCloseTo(420, 1);
    expect(m.width).toBeCloseTo(1600 - 24 - 420, 1);
    expect(s.x - (m.x + m.width)).toBeCloseTo(24, 1);
  });

  test("P1 DTL-01 [viewport]: the root is capped at the content max on a wide stage", async ({
    page,
  }) => {
    await open(page, "package-detail", { content: 2400 });
    const root = await box(page.locator('[data-slot="detail-layout"]'));
    expect(root.width).toBeCloseTo(1600, 0);
    expect((await box(side(page))).width).toBeCloseTo(420, 1);
  });

  // P2 DTL-02
  for (const [w, split] of [
    [768, false],
    [1024, true],
  ] as const) {
    test(`P2 DTL-02 [viewport]: at ${w} the panel order is the same and the sidebar is ${split ? "beside" : "below"} main`, async ({
      page,
    }) => {
      await open(page, "package-detail", { width: w });
      const titles = await panels(page).locator("h2").allTextContents();
      expect(titles).toEqual([
        "Cached since",
        "Upstream",
        "Size",
        "Dependents",
        "Package license summary",
        "Policy that applied",
      ]);
      const m = await box(main(page));
      const s = await box(side(page));
      if (split) expect(s.x).toBeGreaterThanOrEqual(m.x + m.width);
      else expect(s.y).toBeGreaterThanOrEqual(m.y + m.height);
    });
  }

  // P3 DTL-11: panel gaps 16 in both forms, the sidebar height is panels plus gaps, the stacked row gap is 16.
  for (const [name, content] of [
    ["split", 1100],
    ["stacked", 700],
  ] as const) {
    for (const theme of ["light", "dark"] as const) {
      test(`P3 DTL-11 [visual]: ${name} panel gaps are exactly 16 and the sidebar height is the sum (${theme})`, async ({
        page,
      }) => {
        await open(page, "package-detail", { content, theme });
        const n = await panels(page).count();
        expect(n).toBe(6);
        let sum = 0;
        for (let i = 0; i < n; i++) {
          const p = await box(panels(page), i);
          sum += p.height;
          if (i > 0) {
            const prev = await box(panels(page), i - 1);
            expect(p.y - (prev.y + prev.height)).toBeCloseTo(16, 2);
          }
        }
        const s = await box(side(page));
        expect(s.height).toBeCloseTo(sum + 16 * (n - 1), 1);
        if (name === "stacked") {
          const m = await box(main(page));
          expect(s.y - (m.y + m.height)).toBeCloseTo(16, 2);
        }
      });
    }
  }

  test("P3 DTL-11 [visual]: no empty gap when the main column is short: the sidebar starts at the top and ends at its last panel", async ({
    page,
  }) => {
    await open(page, "package-detail", { content: 1100 });
    const s = await box(side(page));
    const last = await box(panels(page), 5);
    const m = await box(main(page));
    expect(s.y).toBeCloseTo(m.y, 0);
    expect(s.y + s.height).toBeCloseTo(last.y + last.height, 1);
  });

  test("P3 G-63 [visual]: skeleton panels keep the height of ready panels (no layout shift) at 840 and 1280", async ({
    page,
  }) => {
    for (const width of [360, 840, 1280]) {
      await open(page, "package-detail", { width });
      const ready = (await box(side(page))).height;
      await open(page, "loading", { width });
      await page.waitForTimeout(400);
      const loading = (await box(side(page))).height;
      expect(loading).toBeCloseTo(ready, 0);
    }
  });

  // P4 DTL-06
  for (const content of [960, 359]) {
    test(`P4 DTL-06 [viewport]: a 1000px table scrolls inside main at ${content} and the page does not (G-78)`, async ({
      page,
    }) => {
      await open(page, "wide-table", { content });
      const region = page.getByRole("region", { name: "Versions table" });
      const dims = await region.evaluate((el) => ({
        sw: el.scrollWidth,
        cw: el.clientWidth,
      }));
      expect(dims.sw).toBeGreaterThan(dims.cw);
      expect(await noHScroll(page)).toBe(true);
      const m = await box(main(page));
      expect(dims.cw).toBeLessThanOrEqual(m.width);
      for (const loc of [main(page), side(page)]) {
        expect(await loc.evaluate((el) => getComputedStyle(el).minWidth)).toBe(
          "0px",
        );
      }
    });
  }

  // P5 DTL-05
  test("P5 DTL-05 [viewport]: the sidebar is static and not a scroll container, and moves with the page", async ({
    page,
  }) => {
    await open(page, "package-detail", { content: 1100 });
    const st = await side(page).evaluate((el) => {
      const c = getComputedStyle(el);
      return { position: c.position, ox: c.overflowX, oy: c.overflowY };
    });
    expect(st.position).toBe("static");
    expect(st.ox).toBe("visible");
    expect(st.oy).toBe("visible");
    await page.addStyleTag({
      content: '[data-slot="detail-layout-main"]{height:3000px}',
    });
    const before = (await box(side(page))).y;
    await page.mouse.wheel(0, 600);
    await page.evaluate(() => window.scrollTo(0, 600));
    const after = (await box(side(page))).y;
    expect(after).toBeLessThan(before);
    expect(
      await side(page).evaluate((el) => el.scrollHeight <= el.clientHeight),
    ).toBe(true);
  });

  // P6 DTL-07, DTL-08: six panels of eight rows; identifier rendering is description-list's (its own suite).
  test("P6 DTL-07 [visual]: 6 panels of 8 rows render, use panels not cards, and stay in the sidebar", async ({
    page,
  }) => {
    await open(page, "six-panels-eight-rows", { content: 1100 });
    expect(await panels(page).count()).toBe(6);
    for (let i = 0; i < 6; i++) {
      expect(
        await panels(page)
          .nth(i)
          .locator('[data-slot="description-list-item"]')
          .count(),
      ).toBe(8);
    }
    expect(await page.locator('[data-slot="card"]').count()).toBe(0);
    expect(
      await side(page).locator('[data-slot="detail-layout-panel"]').count(),
    ).toBe(6);
  });

  // P7 matrix
  for (const [w, h] of [
    [320, 568],
    [390, 844],
    [768, 1024],
    [1024, 768],
    [1280, 800],
    [1440, 900],
    [2560, 1080],
    [640, 400],
  ] as const) {
    test(`P7 matrix [viewport]: ${w}x${h}${w === 640 ? " (200% zoom of 1280)" : ""} has no horizontal scroll and the right form`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: w + 64, height: h });
      await goto(page, "package-detail", w, "light");
      expect(await noHScroll(page)).toBe(true);
      const m = await box(main(page));
      const s = await box(side(page));
      const split = s.x >= m.x + m.width;
      expect(split).toBe(w >= 1024);
      if (w === 2560) {
        expect(
          (await box(page.locator('[data-slot="detail-layout"]'))).width,
        ).toBeCloseTo(1600, 0);
        expect(s.width).toBeCloseTo(420, 1);
      }
    });
  }

  // P8 forced colors, contrast more
  test("P8 G-07 [visual]: forced colors keep the panel border", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "package-detail", { content: 1100 });
    const c = await panels(page)
      .first()
      .evaluate((el) => {
        const s = getComputedStyle(el);
        return { w: s.borderTopWidth, style: s.borderTopStyle };
      });
    expect(c.w).toBe("1px");
    expect(c.style).toBe("solid");
  });

  test("P8 G-08 [visual]: contrast more resolves the panel border to --border-strong", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await open(page, "package-detail", { content: 1100 });
    const [edge, strong] = await panels(page)
      .first()
      .evaluate((el) => {
        const probe = document.createElement("i");
        probe.style.color = "var(--border-strong)";
        document.body.append(probe);
        const strongColor = getComputedStyle(probe).color;
        probe.remove();
        return [getComputedStyle(el).borderTopColor, strongColor];
      });
    expect(edge).toBe(strong);
  });

  test("P8 G-93 [visual]: panels paint their own surface and nothing is transformed", async ({
    page,
  }) => {
    await open(page, "package-detail", { content: 1100 });
    const r = await panels(page)
      .first()
      .evaluate((el) => {
        const bg = getComputedStyle(el).backgroundColor;
        const t = getComputedStyle(
          document.querySelector('[data-slot="detail-layout-body"]')!,
        ).transform;
        const shadow = getComputedStyle(el).boxShadow;
        return { bg, t, shadow };
      });
    expect(r.bg).not.toBe("rgba(0, 0, 0, 0)");
    expect(r.t).toBe("none");
    expect(r.shadow).toBe("none");
  });

  // P9 axe in both themes
  for (const theme of ["light", "dark"] as const) {
    test(`P9 DTL-04 [axe]: package detail has no violations (${theme})`, async ({
      page,
    }) => {
      await open(page, "package-detail", { content: 1100, theme });
      await expectNoAxeViolations(page);
    });
  }

  test("P9 [axe]: loading has no violations", async ({ page }) => {
    await open(page, "loading", { content: 1100 });
    await expectNoAxeViolations(page);
  });

  test("P3 DTL-11 [visual]: a footer sits inside its panel and adds no gap between panels", async ({
    page,
  }) => {
    await open(page, "show-all-footer", { content: 1100 });
    const p = await box(panels(page));
    const f = await box(panels(page).locator('[data-slot="panel-footer"]'));
    expect(f.y + f.height).toBeLessThanOrEqual(p.y + p.height + 0.5);
    expect(await panels(page).count()).toBe(1);
  });
});
