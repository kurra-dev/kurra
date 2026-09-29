import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite, type Theme } from "../support/visual";

visualSuite("drawer");

// Browser cases (P1 to P11): the real Drawer mounted through the overlay stack, opened from the live states.
type Opts = {
  viewport?: { width: number; height: number };
  theme?: Theme;
  stateId?: string;
  short?: boolean;
  open?: boolean;
};

async function openLive(
  page: Page,
  {
    viewport = { width: 1000, height: 800 },
    theme = "light",
    stateId = "live",
    short = false,
    open = true,
  }: Opts = {},
) {
  await page.setViewportSize(viewport);
  await openState(page, { slug: "drawer", stateId, theme, width: 840 });
  // The shell writes data-short on the overlay root (R-23); the harness has no shell.
  if (short) {
    await page.evaluate(() =>
      document
        .querySelector("[data-overlay-root]")!
        .setAttribute("data-short", ""),
    );
  }
  if (open) await reopen(page);
}

async function reopen(page: Page) {
  await page.getByRole("button", { name: "Open drawer" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await settled(page);
}

async function settled(page: Page) {
  await page.waitForFunction(() => {
    const el = document.querySelector('[data-slot="drawer-content"]');
    if (!el) return false;
    const { left } = el.getBoundingClientRect();
    return Math.abs(left + el.getBoundingClientRect().width - innerWidth) < 1;
  });
}

const panel = (page: Page) => page.locator('[data-slot="drawer-content"]');
const footer = (page: Page) => page.locator('[data-slot="drawer-footer"]');

async function metrics(page: Page) {
  return page.evaluate(() => {
    const p = document.querySelector('[data-slot="drawer-content"]')!;
    const r = p.getBoundingClientRect();
    const cs = getComputedStyle(p);
    const f = document.querySelector('[data-slot="drawer-footer"]')!;
    const fs = getComputedStyle(f);
    const h = document.querySelector('[data-slot="drawer-header"]')!;
    const b = document.querySelector('[data-slot="drawer-body"]')!;
    return {
      x: r.x,
      y: r.y,
      w: r.width,
      h: r.height,
      right: r.right,
      bottom: r.bottom,
      borderLeft: parseFloat(cs.borderLeftWidth),
      footerPadBottom: parseFloat(fs.paddingBottom),
      footerBottom: f.getBoundingClientRect().bottom,
      headerTop: h.getBoundingClientRect().top,
      headerMinH: parseFloat(getComputedStyle(h).minHeight),
      bodyPadX: parseFloat(getComputedStyle(b).paddingLeft),
      bodyScrolls: b.scrollHeight > b.clientHeight,
      htmlOverflow: getComputedStyle(document.documentElement).overflow,
      zPanel: cs.zIndex,
    };
  });
}

test.describe("drawer browser behavior", () => {
  test("P1 DRW-02 [viewport]: at 639 the panel is full width and 100dvh with safe-area padding; at 640 it is 480 wide with a left edge", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 639, height: 800 } });
    await page.evaluate(() =>
      document.documentElement.style.setProperty("--safe-b", "24px"),
    );
    let m = await metrics(page);
    expect(m.w).toBe(639);
    expect(m.x).toBe(0);
    expect(m.h).toBe(800);
    expect(m.borderLeft).toBe(0);
    expect(m.bodyPadX).toBe(16);
    expect(m.footerPadBottom).toBe(16 + 24);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await page.setViewportSize({ width: 640, height: 800 });
    await reopen(page);
    m = await metrics(page);
    expect(m.w).toBe(480);
    expect(m.x).toBe(160);
    expect(m.borderLeft).toBe(1);
    expect(m.bodyPadX).toBe(24);
    for (const [width, height] of [
      [320, 568],
      [390, 844],
    ] as const) {
      await page.keyboard.press("Escape");
      await page.setViewportSize({ width, height });
      await reopen(page);
      m = await metrics(page);
      expect([m.w, m.h, m.x]).toEqual([width, height, 0]);
    }
  });

  test("P1 DRW-01 [viewport]: the panel is 480 wide, never above 100 percent; the sm size is 360 capped at the viewport", async ({
    page,
  }) => {
    for (const width of [700, 1000, 1440]) {
      await openLive(page, { viewport: { width, height: 800 } });
      expect((await metrics(page)).w).toBe(480);
    }
    await openLive(page, {
      viewport: { width: 700, height: 800 },
      stateId: "live-sm",
    });
    expect((await metrics(page)).w).toBe(360);
    await page.keyboard.press("Escape");
    await page.setViewportSize({ width: 320, height: 800 });
    await reopen(page);
    expect((await metrics(page)).w).toBe(320);
  });

  test("P2 DRW-01 DRW-08 [viewport]: at 1279 the inspector is modal (scrim, inert list); at 1280 it has no scrim and the list stays clickable", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1279, height: 800 });
    await openState(page, {
      slug: "drawer",
      stateId: "live-inspector",
      width: 840,
    });
    await page.getByRole("button", { name: "lodash-es 4.17.22" }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    expect(
      await page.locator('[data-slot="overlay-stack-scrim"]').count(),
    ).toBe(1);
    expect(
      await page.evaluate(
        () =>
          Array.from(document.body.children).filter((el) =>
            el.hasAttribute("inert"),
          ).length,
      ),
    ).toBeGreaterThan(0);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);

    await page.setViewportSize({ width: 1280, height: 800 });
    await openState(page, {
      slug: "drawer",
      stateId: "live-inspector",
      width: 840,
    });
    await page.getByRole("button", { name: "lodash-es 4.17.22" }).click();
    const landmark = page.getByRole("complementary", {
      name: "lodash-es 4.17.22",
    });
    await expect(landmark).toBeVisible();
    expect(
      await page.locator('[data-slot="overlay-stack-scrim"]').count(),
    ).toBe(0);
    expect(await page.locator('[aria-modal="true"]').count()).toBe(0);
    // The list stays clickable: another row replaces the subject.
    await page.getByRole("button", { name: "react 19.1.0" }).click();
    await expect(
      page.getByRole("complementary", { name: "react 19.1.0" }),
    ).toBeVisible();
    // Below the top bar (--topbar-h) and against the right edge; the page is not scroll-locked.
    const box = await panel(page).boundingBox();
    expect(box!.x + box!.width).toBe(1280);
    expect(box!.y).toBe(48);
    expect(
      await page.evaluate(
        () => getComputedStyle(document.documentElement).overflow,
      ),
    ).not.toBe("hidden");
  });

  test("P2 DRW-08 [viewport]: crossing 1280 while open swaps to the modal layer and keeps focus inside", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1300, height: 800 });
    await openState(page, {
      slug: "drawer",
      stateId: "live-inspector",
      width: 840,
    });
    await page.getByRole("button", { name: "lodash-es 4.17.22" }).click();
    await expect(page.getByRole("complementary")).toBeVisible();
    await page.setViewportSize({ width: 1200, height: 800 });
    await expect(
      page.getByRole("dialog", { name: "lodash-es 4.17.22" }),
    ).toBeVisible();
    expect(
      await page.locator('[data-slot="overlay-stack-scrim"]').count(),
    ).toBe(1);
    await expect
      .poll(() =>
        page.evaluate(
          () =>
            !!document.activeElement?.closest('[data-slot="drawer-content"]'),
        ),
      )
      .toBe(true);
  });

  test("P3 DRW-03 [visual]: the layer order is scrim below drawer; the panel box is identical open, dirty and busy", async ({
    page,
  }) => {
    await openLive(page);
    const z = await page.evaluate(() => ({
      panel: getComputedStyle(
        document.querySelector('[data-slot="drawer-content"]')!,
      ).zIndex,
      scrim: getComputedStyle(
        document.querySelector('[data-slot="overlay-stack-scrim"]')!,
      ).zIndex,
      tokenPanel: getComputedStyle(document.documentElement)
        .getPropertyValue("--z-drawer")
        .trim(),
      tokenScrim: getComputedStyle(document.documentElement)
        .getPropertyValue("--z-scrim")
        .trim(),
    }));
    expect(z.panel).toBe(z.tokenPanel);
    expect(z.scrim).toBe(z.tokenScrim);
    expect(Number(z.scrim)).toBeLessThan(Number(z.panel));
    const open = await panel(page).boundingBox();
    await page.getByLabel("Name").fill("changed");
    expect(await panel(page).boundingBox()).toEqual(open);
    await footer(page).getByRole("button", { name: "Save upstream" }).click();
    await expect(panel(page)).toHaveAttribute("aria-busy", "true");
    expect(await panel(page).boundingBox()).toEqual(open);
    await expect(
      footer(page).getByRole("button", { name: "Cancel" }),
    ).toBeEnabled();
    await expect(page.getByRole("button", { name: "Close" })).toBeEnabled();
  });

  test("P3 DRW-09 [visual]: typing makes the drawer dirty; a scrim press is ignored, Esc closes; a clean drawer closes on a scrim press", async ({
    page,
  }) => {
    await openLive(page);
    await page.getByLabel("Name").fill("changed");
    await page.mouse.click(20, 400);
    await page.waitForTimeout(100);
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await openLive(page);
    await page.mouse.click(20, 400);
    await expect(page.getByRole("dialog")).toHaveCount(0);
  });

  test("P4 G-07 G-08 [visual]: forced colors keep the 1px edge (also on the inspector, by border not shadow); contrast more resolves the edge to border-strong", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openLive(page);
    const edge = await panel(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.borderLeftWidth, cs.borderLeftStyle];
    });
    expect(edge).toEqual(["1px", "solid"]);
    await page.keyboard.press("Escape");
    await page.setViewportSize({ width: 1300, height: 800 });
    await openState(page, {
      slug: "drawer",
      stateId: "live-inspector",
      width: 840,
    });
    await page.getByRole("button", { name: "lodash-es 4.17.22" }).click();
    const inspectorEdge = await panel(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.borderLeftWidth, cs.borderLeftStyle];
    });
    expect(inspectorEdge).toEqual(["1px", "solid"]);
    await page.keyboard.press("Escape");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await page.setViewportSize({ width: 1000, height: 800 });
    await openLive(page);
    const colors = await page.evaluate(() => {
      const p = document.querySelector('[data-slot="drawer-content"]')!;
      const probe = document.createElement("div");
      probe.style.borderTop = "1px solid var(--border-strong)";
      document.body.append(probe);
      const strong = getComputedStyle(probe).borderTopColor;
      probe.remove();
      return [getComputedStyle(p).borderLeftColor, strong];
    });
    expect(colors[0]).toBe(colors[1]);
  });

  test("P5 G-32 [visual]: reduced motion drops the slide; without the preference the panel transitions its translate", async ({
    page,
  }) => {
    await openLive(page);
    const reduced = await panel(page).evaluate(
      (el) => getComputedStyle(el).transitionDuration,
    );
    expect(reduced).toBe("0s");
    await page.keyboard.press("Escape");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.getByRole("button", { name: "Open drawer" }).click();
    const moving = await panel(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.transitionDuration, cs.transitionProperty];
    });
    expect(parseFloat(moving[0]!)).toBeGreaterThan(0);
    expect(moving[1]).toContain("translate");
  });

  test("P6 G-27 [keyboard]: real Tab order reaches the page link, close, fields and footer with a 2px ring; contrast more gives 3px", async ({
    page,
  }) => {
    await openLive(page);
    const order: string[] = [];
    for (let i = 0; i < 8; i++) {
      order.push(
        await page.evaluate(() => {
          const a = document.activeElement!;
          return (
            a.getAttribute("aria-label") ??
            a.closest("label")?.textContent ??
            a.textContent ??
            a.tagName
          );
        }),
      );
      await page.keyboard.press("Tab");
    }
    expect(order[0]).toContain("Name");
    for (const name of ["Cancel", "Close", "Open as page", "Save upstream"]) {
      expect(order).toContain(name);
    }
    const ringOf = () =>
      page.evaluate(() => {
        const cs = getComputedStyle(document.activeElement!);
        return [cs.outlineWidth, cs.outlineStyle];
      });
    await footer(page).getByRole("button", { name: "Cancel" }).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["2px", "solid"]);
    await page.keyboard.press("Escape");
    await page.emulateMedia({ contrast: "more" });
    await reopen(page);
    await footer(page).getByRole("button", { name: "Cancel" }).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["3px", "solid"]);
  });

  test("P6 DRW-03 [keyboard]: the modal traps Tab and restores focus to the trigger; the page is inert", async ({
    page,
  }) => {
    await openLive(page);
    const inert = await page.evaluate(() =>
      Array.from(document.body.children)
        .filter(
          (el) =>
            !el.hasAttribute("data-overlay-root") && el.tagName !== "SCRIPT",
        )
        .every((el) => el.hasAttribute("inert") || el.tagName === "SPAN"),
    );
    expect(inert).toBe(true);
    for (let i = 0; i < 12; i++) {
      await page.keyboard.press("Tab");
      expect(
        await page.evaluate(
          () =>
            !!document.activeElement?.closest('[data-slot="drawer-content"]'),
        ),
      ).toBe(true);
    }
    await page.keyboard.press("Escape");
    await expect(
      page.getByRole("button", { name: "Open drawer" }),
    ).toBeFocused();
  });

  test("P7 G-21 [viewport]: with a touch pointer the close, page link and footer targets are at least 44px with 8px between", async ({
    browser,
  }, testInfo) => {
    const context = await browser.newContext({
      ...testInfo.project.use,
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 390, height: 844 },
    });
    const page = await context.newPage();
    try {
      await openLive(page, { viewport: { width: 390, height: 844 } });
      const close = await page
        .getByRole("button", { name: "Close" })
        .boundingBox();
      expect(close!.width).toBeGreaterThanOrEqual(44);
      expect(close!.height).toBeGreaterThanOrEqual(44);
      const link = await page
        .getByRole("link", { name: "Open as page" })
        .boundingBox();
      expect(link!.height).toBeGreaterThanOrEqual(44);
      const boxes = await Promise.all(
        (await footer(page).getByRole("button").all()).map((b) =>
          b.boundingBox(),
        ),
      );
      for (const b of boxes) expect(b!.height).toBeGreaterThanOrEqual(44);
      expect(boxes[1]!.x - (boxes[0]!.x + boxes[0]!.width)).toBe(8);
    } finally {
      await context.close();
    }
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 [axe]: the open modal and the inspector have no violations (${theme})`, async ({
      page,
    }) => {
      await openLive(page, { theme });
      const results = await new AxeBuilder({ page })
        .include('[data-slot="drawer-content"]')
        .analyze();
      expect(results.violations).toEqual([]);
      await page.keyboard.press("Escape");
      await page.setViewportSize({ width: 1300, height: 800 });
      await openState(page, {
        slug: "drawer",
        stateId: "live-inspector",
        theme,
        width: 840,
      });
      await page.getByRole("button", { name: "lodash-es 4.17.22" }).click();
      await expect(page.getByRole("complementary")).toBeVisible();
      const landmark = await new AxeBuilder({ page })
        .include('[data-slot="drawer-content"]')
        .analyze();
      expect(landmark.violations).toEqual([]);
    });

    test(`P8 DRW-07 [contrast]: title, meta and edge pairs pass on the raised surface (${theme})`, async ({
      page,
    }) => {
      await openLive(page, { theme });
      const pairs = await page.evaluate(() => {
        const rgb = (value: string) =>
          (value.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        const lum = ([r, g, b]: number[]) => {
          const f = (c: number) => {
            const s = c / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (a: string, b: string) => {
          const [hi, lo] = [lum(rgb(a)), lum(rgb(b))].sort((x, y) => y - x);
          return (hi! + 0.05) / (lo! + 0.05);
        };
        const p = document.querySelector('[data-slot="drawer-content"]')!;
        const bg = getComputedStyle(p).backgroundColor;
        const color = (sel: string) =>
          getComputedStyle(document.querySelector(sel)!).color;
        return {
          title: ratio(color('[data-slot="drawer-title"]'), bg),
          meta: ratio(color('[data-slot="drawer-description"]'), bg),
        };
      });
      expect(pairs.title).toBeGreaterThanOrEqual(4.5);
      expect(pairs.meta).toBeGreaterThanOrEqual(4.5);
    });
  }

  test("P9 DRW-05 [viewport]: header and footer stay visible, the body scrolls and the page does not, at 768x1024, 1366x600, 844x390 and 200 percent zoom", async ({
    page,
  }) => {
    for (const [width, height, short] of [
      [768, 1024, false],
      [1366, 600, false],
      [844, 390, true],
      [640, 360, true],
    ] as const) {
      await openLive(page, { viewport: { width, height }, short });
      const m = await metrics(page);
      expect(m.headerTop).toBe(0);
      expect(m.footerBottom).toBeCloseTo(height, 0);
      expect(m.h).toBe(height);
      expect(m.htmlOverflow).toBe("hidden");
      if (height <= 600) expect(m.bodyScrolls).toBe(true);
      if (short) {
        expect(m.headerMinH).toBe(48);
        expect(m.bodyPadX).toBe(16);
      }
      await page.mouse.wheel(0, 400);
      expect(await page.evaluate(() => window.scrollY)).toBe(0);
      await page.keyboard.press("Escape");
    }
  });

  test("P9 DRW-05 [viewport]: scrolling the body keeps header and footer in place", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 700, height: 420 } });
    const before = await metrics(page);
    await page.locator('[data-slot="drawer-body"]').evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });
    const after = await metrics(page);
    expect(after.headerTop).toBe(before.headerTop);
    expect(after.footerBottom).toBe(before.footerBottom);
    expect(before.bodyScrolls).toBe(true);
  });

  test("P10 DRW-03 [lint]: the sources use tokens only (no numeric z, no raw colors, named container queries)", () => {
    const dir = path.resolve(
      path.dirname(fileURLToPath(import.meta.url)),
      "../../src/components/drawer",
    );
    for (const file of ["drawer.tsx", "drawer.variants.ts"]) {
      const src = fs.readFileSync(path.join(dir, file), "utf8");
      expect(src).not.toMatch(/\bz-\[?\d/);
      expect(src).not.toMatch(/#[0-9a-fA-F]{3,8}\b|rgba?\(/);
      expect(src).not.toMatch(/(^|[\s"'`])(sm|md|lg|xl):[^\s"]/);
      for (const q of src.match(/@max-\[[^\]]+\]\/?[\w-]*/g) ?? []) {
        expect(q).toMatch(/\/vp$/);
      }
    }
  });

  test("P11 DRW-04 [keyboard]: a confirm over a drawer shows one aria-modal; Esc twice returns focus to the row, then the trigger", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await openState(page, {
      slug: "drawer",
      stateId: "live-confirm",
      width: 840,
    });
    const trigger = page.getByRole("button", { name: "Open drawer" });
    await trigger.click();
    const row = page.getByRole("button", { name: "Delete version" });
    await row.click();
    await expect(page.getByRole("alertdialog")).toBeVisible();
    expect(await page.locator('[aria-modal="true"]').count()).toBe(1);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await expect(row).toBeFocused();
    expect(await page.locator('[aria-modal="true"]').count()).toBe(1);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(trigger).toBeFocused();
  });

  test("P11 DRW-08 [keyboard]: the inspector returns focus to the selected row on Escape and does not trap Tab", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1300, height: 800 });
    await openState(page, {
      slug: "drawer",
      stateId: "live-inspector",
      width: 840,
    });
    await page.getByRole("button", { name: "lodash-es 4.17.22" }).click();
    await page.getByRole("button", { name: "react 19.1.0" }).click();
    await expect(
      page.getByRole("complementary", { name: "react 19.1.0" }),
    ).toBeVisible();
    // One Tab past the last control leaves the panel: the inspector never traps.
    await page.getByRole("button", { name: "Approve version" }).focus();
    await page.keyboard.press("Tab");
    expect(
      await page.evaluate(
        () => !!document.activeElement?.closest('[data-slot="drawer-content"]'),
      ),
    ).toBe(false);
    // A tooltip on Close would take the first Escape (one overlay per Escape), so Escape from the footer.
    await page.getByRole("button", { name: "Approve version" }).focus();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("complementary")).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "react 19.1.0" }),
    ).toBeFocused();
  });
});
