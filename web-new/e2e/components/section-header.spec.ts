import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite } from "../support/visual";

visualSuite("section-header");

// The stage is the `vp` container; its content box is the stage width minus 32.
const vpWidth = (vp: number) => vp + 32;
const ROOT = '[data-slot="section-header"]';

async function open(
  page: Page,
  stateId: string,
  vp = 808,
  theme: "light" | "dark" = "light",
  density: "comfortable" | "compact" = "comfortable",
) {
  await openState(page, {
    slug: "section-header",
    stateId,
    width: vpWidth(vp),
    theme,
    density,
  });
  // The header fills the container: give the cell the container width instead of shrink-to-fit.
  await page.evaluate((px) => {
    const cell = document.querySelector<HTMLElement>(".state");
    if (cell) cell.style.width = `${px}px`;
  }, vp);
}

const box = async (page: Page, selector: string) =>
  (await page.locator(selector).first().boundingBox())!;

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

const colors = (page: Page, selector: string) =>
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

test.describe("section-header browser behavior", () => {
  test("P1 fragment 11 [viewport]: at 479, 480, 719 and 720 the actions wrap under 720 and the second folds under 480", async ({
    page,
  }) => {
    for (const vp of [479, 480, 719, 720]) {
      await open(page, "live-strip", vp);
      const title = await box(page, '[data-slot="section-header-title"]');
      const actions = await box(page, '[data-slot="section-header-actions"]');
      const root = await box(page, ROOT);
      if (vp < 720) {
        expect(
          actions.y,
          `actions under the title at ${vp}`,
        ).toBeGreaterThanOrEqual(title.y + title.height - 1);
        // Left aligned under the title (the strip padding is 16px).
        expect(
          Math.abs(actions.x - root.x - 16),
          `left aligned at ${vp}`,
        ).toBeLessThan(2);
      } else {
        expect(actions.y, `actions beside the title at ${vp}`).toBeLessThan(
          title.y + title.height,
        );
        expect(
          Math.abs(root.x + root.width - 16 - (actions.x + actions.width)),
          `actions right at ${vp}`,
        ).toBeLessThan(2);
      }
      await expect(
        page.getByRole("button", { name: "Review all" }),
      ).toBeVisible();
      const filter = page.getByRole("button", { name: "Filter" });
      if (vp < 480) await expect(filter).toHaveCount(0);
      else await expect(filter).toBeVisible();
      await expect(
        page.getByRole("button", { name: "More actions" }),
      ).toBeVisible();
      const fits = await page
        .locator(ROOT)
        .evaluate((el) => el.scrollWidth <= el.clientWidth);
      expect(fits, `no overflow at ${vp}`).toBe(true);
    }
    // Under 480 the folded action is in the menu.
    await open(page, "live-strip", 479);
    await page.getByRole("button", { name: "More actions" }).click();
    await expect(page.getByRole("menuitem", { name: "Filter" })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("menuitem", { name: "Filter" })).toHaveCount(0);
  });

  test("P2 SCH-06 [viewport]: scrolling a long panel moves the header away; it is never sticky or fixed", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 400 });
    await open(page, "live-scroll", 808);
    const position = await page
      .locator(ROOT)
      .evaluate((el) => getComputedStyle(el).position);
    expect(position).not.toBe("sticky");
    expect(position).not.toBe("fixed");
    const before = await box(page, ROOT);
    await page.evaluate(() => window.scrollTo(0, 600));
    const after = await box(page, ROOT);
    expect(after.y).toBeLessThan(before.y);
    expect(after.y + after.height).toBeLessThan(0);
  });

  test("P3 SCH-04 SCH-05 [visual]: the loading count reserves the ready size, the chevron slot never changes width, and compact steps the heights", async ({
    page,
  }) => {
    await open(page, "live-strip", 808);
    const ready = await box(page, ROOT);
    const readyTitle = await box(page, '[data-slot="section-header-title"]');
    await open(page, "live-strip-loading", 808);
    const loading = await box(page, ROOT);
    expect(loading.height).toBe(ready.height);
    // The 1,204 chip is wider than the 24px skeleton; the row height is what must not move.
    const skeleton = await box(
      page,
      '[data-slot="section-header-count"][data-loading]',
    );
    expect(skeleton.height).toBe(18);
    expect(skeleton.width).toBe(24);
    expect((await box(page, '[data-slot="section-header-title"]')).height).toBe(
      readyTitle.height,
    );

    await open(page, "live-collapsible", 808);
    const toggle = page.locator('[data-slot="section-header-toggle"]');
    const open1 = await toggle.boundingBox();
    const iconOpen = await page
      .locator('[data-slot="section-header-toggle"] svg')
      .boundingBox();
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    const closed = await toggle.boundingBox();
    const iconClosed = await page
      .locator('[data-slot="section-header-toggle"] svg')
      .boundingBox();
    expect(closed!.width).toBe(open1!.width);
    expect(closed!.height).toBe(open1!.height);
    expect(iconClosed!.width).toBe(iconOpen!.width);
    expect(iconClosed!.x).toBe(iconOpen!.x);

    // Density follows the ancestor: strip 48 (49 with the 1px edge, as the specimen) to 40, plain pt-4 pb-2.
    await open(page, "live-strip", 808, "light", "comfortable");
    expect((await box(page, ROOT)).height).toBe(49);
    await open(page, "live-strip", 808, "light", "compact");
    expect((await box(page, ROOT)).height).toBe(40);
    await open(page, "live-plain", 808, "light", "comfortable");
    const plainComfortable = (await box(page, ROOT)).height;
    await open(page, "live-plain", 808, "light", "compact");
    const plainCompact = (await box(page, ROOT)).height;
    expect(plainCompact).toBeLessThan(plainComfortable);
    const pads = await page.locator(ROOT).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.paddingTop, cs.paddingBottom];
    });
    expect(pads).toEqual(["16px", "8px"]);
  });

  test("P3 G-83 [viewport]: no layout shift inside the header while it measures its container at 328 and 960", async ({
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
            return !!el?.closest('[data-slot="section-header"]');
          });
          if (!shift.hadRecentInput && inHeader) w.__cls += shift.value;
        }
      }).observe({ type: "layout-shift", buffered: true });
    });
    for (const vp of [328, 960]) {
      await openState(page, {
        slug: "section-header",
        stateId: "live-strip",
        width: vpWidth(vp),
      });
      await page.waitForTimeout(300);
      const cls = await page.evaluate(
        () => (window as unknown as { __cls: number }).__cls,
      );
      expect(cls, `layout shift inside the header at ${vp}`).toBe(0);
    }
  });

  test("P4 SCH-03 [contrast][visual]: strip title, actions and the count chip pass on --bg-subtle in both themes, and the chip edge and fill are present", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "live-strip", 808, theme);
      const pairs: [string, number][] = [
        ['[data-slot="section-header-title"]', 13],
        ['[data-slot="section-header-count"]', 6.9],
        ['[data-action="review"]', 6],
      ];
      for (const [selector, min] of pairs) {
        const { fg, bg } = await colors(page, selector);
        expect(
          ratio(rgb(fg), rgb(bg)),
          `${selector} ${theme}`,
        ).toBeGreaterThanOrEqual(min);
      }
      const chip = await page
        .locator('[data-slot="section-header-count"]')
        .evaluate((el) => {
          const cs = getComputedStyle(el);
          const strip = getComputedStyle(
            el.closest('[data-slot="section-header"]')!,
          );
          return {
            border: cs.borderTopWidth,
            edge: cs.borderTopColor,
            fill: cs.backgroundColor,
            stripFill: strip.backgroundColor,
            height: cs.height,
          };
        });
      expect(chip.border).toBe("1px");
      expect(chip.fill).not.toBe(chip.stripFill);
      expect(chip.edge).not.toBe(chip.stripFill);
      expect(chip.height).toBe("20px");
      // Action buttons are ghost: no border edge of their own (SCH-03).
      const edge = await page
        .locator('[data-action="review"]')
        .evaluate((el) => getComputedStyle(el).borderTopColor);
      expect(edge).toBe("rgba(0, 0, 0, 0)");
    }
  });

  test("P5 G-07 G-08 [visual]: forced colors keep the chip border and a focus outline; contrast more makes the ring 3px", async ({
    page,
  }) => {
    await open(page, "live-collapsible", 808);
    await page.emulateMedia({ forcedColors: "active" });
    const chip = await page
      .locator('[data-slot="section-header-count"]')
      .evaluate((el) => getComputedStyle(el).borderTopWidth);
    expect(chip).toBe("1px");
    await page.keyboard.press("Tab");
    const toggle = page.locator('[data-slot="section-header-toggle"]');
    await expect(toggle).toBeFocused();
    const outline = await toggle.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { style: cs.outlineStyle, width: parseFloat(cs.outlineWidth) };
    });
    expect(outline.style).toBe("solid");
    expect(outline.width).toBeGreaterThan(0);
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    const more = await toggle.evaluate((el) =>
      parseFloat(getComputedStyle(el).outlineWidth),
    );
    expect(more).toBe(3);
    const bd = await page
      .locator('[data-slot="section-header-count"]')
      .evaluate((el) => getComputedStyle(el).borderTopWidth);
    expect(bd).toBe("1px");
  });

  test("P6 SCH-07 [keyboard]: the toggle rings 2px brand on keyboard focus, and hover fills the strip with --bg-inset", async ({
    page,
  }) => {
    await open(page, "live-collapsible", 808);
    await page.keyboard.press("Tab");
    const toggle = page.locator('[data-slot="section-header-toggle"]');
    await expect(toggle).toBeFocused();
    const ring = await toggle.evaluate((el) => {
      const cs = getComputedStyle(el);
      const probe = document.createElement("div");
      probe.style.color = "var(--brand)";
      document.body.append(probe);
      const brand = getComputedStyle(probe).color;
      probe.remove();
      return {
        width: cs.outlineWidth,
        style: cs.outlineStyle,
        color: cs.outlineColor,
        brand,
      };
    });
    expect(ring.width).toBe("2px");
    expect(ring.style).toBe("solid");
    expect(ring.color).toBe(ring.brand);
    // Focus stays on the toggle after toggling.
    await page.keyboard.press("Enter");
    await expect(toggle).toBeFocused();
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await page.mouse.move(0, 0);
    await page.evaluate(() => (document.activeElement as HTMLElement).blur());
    await toggle.hover();
    const fills = await toggle.evaluate((el) => {
      const probe = document.createElement("div");
      probe.style.backgroundColor = "var(--bg-inset)";
      document.body.append(probe);
      const inset = getComputedStyle(probe).backgroundColor;
      probe.remove();
      return { fill: getComputedStyle(el).backgroundColor, inset };
    });
    expect(fills.fill).toBe(fills.inset);
  });

  test("P7 G-21 [viewport]: on a coarse pointer the actions and toggle are at least 44px high", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 1280, height: 800 },
    });
    const page = await context.newPage();
    await open(page, "live-strip", 960);
    const buttons = page.locator('[data-slot="section-header-actions"] button');
    expect(await buttons.count()).toBe(3);
    // D-21: coarse rows are 52px, tokens win over the contract's 44px.
    for (let i = 0; i < 3; i += 1) {
      expect(
        (await buttons.nth(i).boundingBox())!.height,
      ).toBeGreaterThanOrEqual(44);
    }
    await open(page, "live-collapsible", 960);
    expect(
      (await page.locator('[data-slot="section-header-toggle"]').boundingBox())!
        .height,
    ).toBeGreaterThanOrEqual(44);
    await context.close();
  });

  test("P8 SCH-05 [visual]: a long title ends in an ellipsis on one line with the full text in a tooltip; the description wraps and is never clipped", async ({
    page,
  }) => {
    await open(page, "live-long", 400);
    const title = page
      .locator('[data-slot="section-header-title"] > span')
      .first();
    const info = await title.evaluate((el) => {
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
    expect(info.height).toBeLessThanOrEqual(26);
    await title.hover();
    await expect(page.getByRole("tooltip")).toHaveText(info.text!);
    await page.mouse.move(0, 0);

    const desc = await page
      .locator('[data-slot="section-header-description"]')
      .evaluate((el) => {
        const cs = getComputedStyle(el);
        const line = parseFloat(cs.lineHeight);
        return {
          lines: Math.round(el.getBoundingClientRect().height / line),
          clipped: el.scrollHeight > el.clientHeight,
          overflow: cs.textOverflow,
          wrap: cs.whiteSpace,
          width: el.getBoundingClientRect().width,
        };
      });
    expect(desc.lines).toBeGreaterThan(2);
    expect(desc.clipped).toBe(false);
    expect(desc.overflow).toBe("clip");
    expect(desc.wrap).not.toBe("nowrap");
    expect(desc.width).toBeGreaterThan(300);
  });

  test("P9 SCH-08 [visual]: a nested collapsible section logs one dev warning and still renders", async ({
    page,
  }) => {
    const warnings: string[] = [];
    page.on("console", (message) => {
      if (message.type() === "warning") warnings.push(message.text());
    });
    await open(page, "live-nested", 808);
    await expect(
      page.locator('[data-slot="section-header-toggle"]'),
    ).toHaveCount(2);
    await page.waitForTimeout(200);
    expect(warnings.filter((w) => w.includes("SCH-08"))).toHaveLength(1);
  });

  test("V4 SCH-07 [axe]: no violations in both themes for the live states", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      for (const stateId of [
        "live-strip",
        "live-strip-loading",
        "live-plain",
        "live-collapsible",
        "live-full",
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
});
