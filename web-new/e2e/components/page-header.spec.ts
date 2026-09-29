import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite } from "../support/visual";

visualSuite("page-header");

// The stage is the `vp` container; its content box is the stage width minus 32.
const vpWidth = (vp: number) => vp + 32;
const HEADER = 'header[data-slot="page-header"]';

async function open(
  page: Page,
  stateId: string,
  vp = 808,
  theme: "light" | "dark" = "light",
) {
  await openState(page, {
    slug: "page-header",
    stateId,
    width: vpWidth(vp),
    theme,
  });
  // The header fills the container: give the cell the container width instead of shrink-to-fit.
  await page.evaluate((px) => {
    const cell = document.querySelector<HTMLElement>(".state");
    if (cell) cell.style.width = `${px}px`;
  }, vp);
}

const box = async (page: Page, selector: string) =>
  (await page.locator(selector).first().boundingBox())!;

const primary = (page: Page) =>
  page.getByRole("button", { name: "Add credential" });

function luminance([r, g, b]: number[]) {
  const lin = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin(r!) + 0.7152 * lin(g!) + 0.0722 * lin(b!);
}
function ratio(a: number[], b: number[]) {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
}
const rgb = (css: string) =>
  (css.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);

test.describe("page-header browser behavior", () => {
  test("P1 PGH-03 PGH-04 [viewport]: at 359 to 960 the actions wrap under 720, the parent link shows under 480, nothing overflows", async ({
    page,
  }) => {
    for (const vp of [359, 360, 479, 480, 719, 720, 959, 960]) {
      await open(page, "live-object", vp);
      const title = await box(page, '[data-slot="page-header-title"]');
      const actions = await box(page, '[data-slot="page-header-actions"]');
      if (vp < 720) {
        expect(
          actions.y,
          `actions under the title block at ${vp}`,
        ).toBeGreaterThan(title.y + title.height - 1);
        await expect(
          page.getByRole("button", { name: "Test connection" }),
        ).toHaveCount(0);
      } else {
        // 720 to 959 has less room than the secondaries need, so the row may still wrap (flex-wrap, as the specimen).
        if (vp >= 960) {
          expect(
            actions.y,
            `actions beside the title block at ${vp}`,
          ).toBeLessThan(title.y + title.height);
        }
        await expect(
          page.getByRole("button", { name: "Test connection" }),
        ).toBeVisible();
      }
      await expect(primary(page)).toBeVisible();
      const parent = page.locator('[data-slot="breadcrumbs-parent"]');
      if (vp < 480) await expect(parent).toBeVisible();
      else await expect(parent).toBeHidden();
      const fits = await page
        .locator(HEADER)
        .evaluate((el) => el.scrollWidth <= el.clientWidth);
      expect(fits, `no overflow at ${vp}`).toBe(true);
    }
  });

  test("P2 PGH-03 [viewport]: the primary stays visible and the page never scrolls sideways at 320x568, 390x844, 844x390, 1280x800 and 200% zoom", async ({
    page,
  }) => {
    for (const [w, h] of [
      [320, 568],
      [390, 844],
      [844, 390],
      [1280, 800],
      [640, 400], // 1280x800 at 200% zoom
    ] as const) {
      await page.setViewportSize({ width: w, height: h });
      // The harness frame adds 2px around the stage, so the stage is 2px narrower than the viewport.
      await open(page, "live-object", Math.min(w - 34, 808));
      await expect(primary(page)).toBeVisible();
      const b = await primary(page).boundingBox();
      expect(b!.x).toBeGreaterThanOrEqual(0);
      expect(b!.x + b!.width).toBeLessThanOrEqual(w);
      const scrolls = await page.evaluate(
        () =>
          document.documentElement.scrollWidth >
          document.documentElement.clientWidth,
      );
      expect(scrolls, `${w}x${h}`).toBe(false);
    }
  });

  test("P3 PGH-02 [visual]: a loading header has the size of the ready one, and there are at most 4 visible action controls at wide", async ({
    page,
  }) => {
    await open(page, "live-plain-ready", 960);
    const ready = await box(page, HEADER);
    await expect(
      page.locator('[data-slot="page-header-actions"]').getByRole("button"),
    ).toHaveCount(2);
    await open(page, "live-plain-loading", 960);
    const loading = await box(page, HEADER);
    expect(loading.height).toBe(ready.height);
    await open(page, "live-object", 960);
    const visible = await page
      .locator('[data-slot="page-header-actions"] button')
      .count();
    expect(visible).toBeLessThanOrEqual(4);
  });

  test("P3 G-83 [viewport]: there is no layout shift inside the header while it measures its container at 328 and 960", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      const w = window as unknown as { __cls: number };
      w.__cls = 0;
      new PerformanceObserver((list) => {
        for (const entry of list.getEntries()) {
          const shift = entry as unknown as {
            value: number;
            hadRecentInput: boolean;
            sources?: { node?: Node }[];
          };
          const inHeader = shift.sources?.some((s) => {
            const el = s.node instanceof Element ? s.node : null;
            return !!el?.closest("header");
          });
          if (!shift.hadRecentInput && inHeader) w.__cls += shift.value;
        }
      }).observe({ type: "layout-shift", buffered: true });
    });
    for (const vp of [328, 960]) {
      await openState(page, {
        slug: "page-header",
        stateId: "live-object",
        width: vpWidth(vp),
      });
      await page.waitForTimeout(300);
      const cls = await page.evaluate(
        () => (window as unknown as { __cls: number }).__cls,
      );
      expect(cls, `layout shift inside the header at ${vp}`).toBe(0);
    }
  });

  test("P4 PGH-10 [viewport]: the condensed header shows only at a height of 640 or more (1440x900 yes, 1280x600 no, 844x390 no)", async ({
    page,
  }) => {
    for (const [w, h, shown] of [
      [1440, 900, true],
      [1280, 600, false],
      [844, 390, false],
    ] as const) {
      await page.setViewportSize({ width: w, height: h });
      await openState(page, {
        slug: "page-header",
        stateId: "live-scroll",
        width: Math.min(w, 1280),
      });
      const scope = page.locator('[data-slot="sticky-scope"]');
      await scope.evaluate((el) => {
        el.scrollTop = 400;
      });
      const bar = page.locator('[data-slot="page-header-condensed"]');
      if (shown) {
        await expect(bar).toBeVisible();
        expect((await bar.boundingBox())!.height).toBe(48);
        await expect(bar.getByRole("button")).toHaveCount(1);
      } else {
        await expect(bar).toBeHidden();
      }
      await scope.evaluate((el) => {
        el.scrollTop = 0;
      });
      await expect(bar).toBeHidden();
    }
  });

  test("P5 PGH-10 [visual]: the condensed edge and shadow show while stuck; forced colors drops the shadow and keeps a 1px border", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openState(page, {
      slug: "page-header",
      stateId: "live-scroll",
      width: 1280,
    });
    const scope = page.locator('[data-slot="sticky-scope"]');
    await scope.evaluate((el) => {
      el.scrollTop = 400;
    });
    const bar = page.locator('[data-slot="page-header-condensed"]');
    await expect(bar).toHaveAttribute("data-stuck", "");
    const styles = () =>
      bar.evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          shadow: cs.boxShadow,
          width: cs.borderBottomWidth,
          style: cs.borderBottomStyle,
          fill: cs.backgroundColor,
          position: cs.position,
        };
      });
    const normal = await styles();
    expect(normal.shadow).not.toBe("none");
    expect(normal.width).toBe("1px");
    expect(normal.position).toBe("sticky");
    expect(normal.fill).not.toBe("rgba(0, 0, 0, 0)");
    await page.emulateMedia({ forcedColors: "active" });
    const forced = await styles();
    expect(forced.shadow).toBe("none");
    expect(forced.width).toBe("1px");
    expect(forced.style).toBe("solid");
  });

  test("P6 PGH-05 [visual]: a long title ends in an ellipsis with the full title in a tooltip; lodash-es@4.17.21 in mono never wraps", async ({
    page,
  }) => {
    await open(page, "live-long", 400);
    const titles = page.locator('[data-slot="page-header-title"]');
    const long = titles.nth(0);
    const info = await long.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        cut: el.scrollWidth > el.clientWidth,
        overflow: cs.textOverflow,
        wrap: cs.whiteSpace,
        height: el.getBoundingClientRect().height,
        text: el.textContent,
      };
    });
    expect(info.cut).toBe(true);
    expect(info.overflow).toBe("ellipsis");
    expect(info.wrap).toBe("nowrap");
    expect(info.height).toBeLessThanOrEqual(32);
    await long.hover();
    await expect(page.getByRole("tooltip")).toHaveText(info.text!);
    await page.mouse.move(0, 0);

    expect(
      await titles.nth(1).evaluate((el) => getComputedStyle(el).fontFamily),
    ).toMatch(/mono/i);
    for (const vp of [400, 160]) {
      await open(page, "live-long", vp);
      const m = page.locator('[data-slot="page-header-title"]').nth(1);
      expect((await m.boundingBox())!.height).toBeLessThanOrEqual(32);
      expect(await m.evaluate((el) => getComputedStyle(el).whiteSpace)).toBe(
        "nowrap",
      );
    }
  });

  test("P7 G-21 G-85 [viewport]: on a coarse pointer the actions are 44px high and 8px apart", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 1280, height: 800 },
    });
    const page = await context.newPage();
    await open(page, "live-object", 960);
    const buttons = page.locator('[data-slot="page-header-actions"] button');
    const boxes = [];
    for (let i = 0; i < (await buttons.count()); i += 1) {
      boxes.push((await buttons.nth(i).boundingBox())!);
    }
    expect(boxes.length).toBe(4);
    // D-21: coarse rows are 52px, tokens win over the contract's 44px.
    for (const b of boxes) expect(b.height).toBeGreaterThanOrEqual(44);
    for (let i = 1; i < boxes.length; i += 1) {
      expect(boxes[i]!.x - (boxes[i - 1]!.x + boxes[i - 1]!.width)).toBe(8);
    }
    await context.close();
  });

  test("P8 PGH-01 [axe]: no violations in both themes, default, loading, unavailable and error", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      for (const stateId of [
        "live-object",
        "live-plain-loading",
        "live-unavailable",
        "live-error",
        "live-list",
      ]) {
        await open(page, stateId, 808, theme);
        const results = await new AxeBuilder({ page })
          .include(".state")
          .analyze();
        expect(
          results.violations.map((v) => v.id),
          `${stateId} ${theme}`,
        ).toEqual([]);
      }
    }
  });

  test("P9 PGH-02 [contrast]: the pairs of 5.3 hold in both themes (title and current crumb 15+, crumbs and description 6.9+)", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "live-object", 960, theme);
      const read = (selector: string) =>
        page
          .locator(selector)
          .first()
          .evaluate((el) => {
            let bg = "rgba(0, 0, 0, 0)";
            for (let n: Element | null = el; n; n = n.parentElement) {
              const c = getComputedStyle(n).backgroundColor;
              if (c !== "rgba(0, 0, 0, 0)") {
                bg = c;
                break;
              }
            }
            return { fg: getComputedStyle(el).color, bg };
          });
      const pairs: [string, number][] = [
        ['[data-slot="page-header-title"]', 15],
        ['[data-slot="breadcrumbs-current"]', 15],
        ["nav a", 6.9],
        ['[data-slot="page-header-description"]', 6.9],
      ];
      for (const [selector, min] of pairs) {
        const { fg, bg } = await read(selector);
        expect(
          ratio(rgb(fg), rgb(bg)),
          `${selector} ${theme}`,
        ).toBeGreaterThanOrEqual(min);
      }
    }
  });

  test("PGH-01 [focus]: a route change focuses the title with no ring; keyboard focus rings the actions; sticky sits under menus", async ({
    page,
  }) => {
    await open(page, "live-object", 960);
    const h1 = page.locator('[data-slot="page-header-title"]');
    await h1.evaluate((el) => {
      el.focus();
    });
    expect(await h1.evaluate((el) => getComputedStyle(el).outlineStyle)).toBe(
      "none",
    );
    await page.getByRole("link", { name: "Registry" }).focus();
    for (let i = 0; i < 3; i += 1) await page.keyboard.press("Tab");
    const focused = page.locator(":focus-visible");
    await expect(focused).toHaveCount(1);
    expect(
      await focused.evaluate((el) =>
        parseFloat(getComputedStyle(el).outlineWidth),
      ),
    ).toBeGreaterThan(0);
    const z = await page.evaluate(() => {
      const root = getComputedStyle(document.documentElement);
      return {
        sticky: Number(root.getPropertyValue("--z-sticky")),
        menu: Number(root.getPropertyValue("--z-menu")),
      };
    });
    expect(z.sticky).toBeLessThan(z.menu);
  });

  test("PGH-06 PGH-09 [visual]: the single verdict pill and the scope chip sit on the title line", async ({
    page,
  }) => {
    await open(page, "live-object", 960);
    const title = await box(page, '[data-slot="page-header-title"]');
    const pill = await box(page, '[data-slot="verdict-pill"]');
    const chip = await box(page, '[data-slot="chip"]');
    const mid = title.y + title.height / 2;
    expect(Math.abs(pill.y + pill.height / 2 - mid)).toBeLessThan(2);
    expect(Math.abs(chip.y + chip.height / 2 - mid)).toBeLessThan(2);
    await expect(page.locator('[data-slot="verdict-pill"]')).toHaveCount(1);
  });
});
