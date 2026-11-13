import AxeBuilder from "@axe-core/playwright";
import {
  expect,
  test,
  type Browser,
  type Locator,
  type Page,
} from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite } from "../support/visual";

visualSuite("anchored-overlay");

// Browser cases P1 to P16 of the contract, against the real component in the harness scenes
// (anchored-overlay.demo.tsx, states live-*). P14 (lint) is proved by `npm run lint`.
const SLUG = "anchored-overlay";
const SURFACE = '[data-slot="anchored-overlay-content"]';
const SHEET = '[data-slot="modal-layer-content"]';

async function scene(
  page: Page,
  stateId: string,
  opts: { width?: number; height?: number; theme?: "light" | "dark" } = {},
) {
  const { width = 1280, height = 900, theme = "light" } = opts;
  await page.setViewportSize({ width: Math.max(width, 320), height });
  await openState(page, { slug: SLUG, stateId, theme, width });
}

const trig = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
const surface = (page: Page) => page.locator(SURFACE);

type Box = { x: number; y: number; w: number; h: number; r: number; b: number };
async function box(loc: Locator): Promise<Box> {
  return loc.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return { x: r.x, y: r.y, w: r.width, h: r.height, r: r.right, b: r.bottom };
  });
}
const settled = async (page: Page) => {
  await expect(surface(page)).toBeVisible();
  await expect
    .poll(() => surface(page).evaluate((el) => getComputedStyle(el).visibility))
    .toBe("visible");
  await page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
};
async function openMenu(page: Page, name: string) {
  await trig(page, name).click();
  await settled(page);
}
const frames = (page: Page, n = 2) =>
  page.evaluate(
    (count) =>
      new Promise<void>((resolve) => {
        let left = count;
        const step = () =>
          --left <= 0 ? resolve() : requestAnimationFrame(step);
        requestAnimationFrame(step);
      }),
    n,
  );

test.describe("anchored-overlay browser behavior", () => {
  test("P1 ANO-02 [visual]: the gap between trigger edge and surface is 4px, side bottom, end alignment shares the trailing edge", async ({
    page,
  }) => {
    await scene(page, "live-basic");
    await openMenu(page, "Light actions");
    const t = await box(trig(page, "Light actions"));
    const s = await box(surface(page));
    expect(Math.abs(s.y - t.b - 4)).toBeLessThanOrEqual(0.5);
    await expect(surface(page)).toHaveAttribute("data-side", "bottom");
    await expect(surface(page)).toHaveAttribute("data-align", "start");
    expect(Math.abs(s.x - t.x)).toBeLessThanOrEqual(0.5);
    await page.keyboard.press("Escape");
    await expect(surface(page)).toHaveCount(0);
    await openMenu(page, "Row actions");
    const t2 = await box(trig(page, "Row actions"));
    const s2 = await box(surface(page));
    await expect(surface(page)).toHaveAttribute("data-align", "end");
    expect(Math.abs(s2.r - t2.r)).toBeLessThanOrEqual(0.5);
    expect(Math.abs(s2.y - t2.b - 4)).toBeLessThanOrEqual(0.5);
  });

  test("P2 ANO-03 [viewport]: a trigger on the last row flips above, gap still 4px, the page does not scroll", async ({
    page,
  }) => {
    await scene(page, "live-edges");
    await openMenu(page, "Bottom actions");
    await expect(surface(page)).toHaveAttribute("data-side", "top");
    const t = await box(trig(page, "Bottom actions"));
    const s = await box(surface(page));
    expect(Math.abs(t.y - s.b - 4)).toBeLessThanOrEqual(0.5);
    expect(await page.evaluate(() => window.scrollY)).toBe(0);
  });

  test("P3 ANO-04 [viewport]: surfaces stay 8px inside the viewport, side unchanged", async ({
    page,
  }) => {
    await scene(page, "live-edges");
    const vw = await page.evaluate(() => document.documentElement.clientWidth);
    for (const name of [
      "Left actions",
      "Right actions",
      "Right start actions",
    ]) {
      await openMenu(page, name);
      const s = await box(surface(page));
      expect(s.x, name).toBeGreaterThanOrEqual(8 - 0.5);
      expect(s.r, name).toBeLessThanOrEqual(vw - 8 + 0.5);
      await expect(surface(page)).toHaveAttribute("data-side", "bottom");
      await page.keyboard.press("Escape");
      await expect(surface(page)).toHaveCount(0);
    }
  });

  test("P4 ANO-05 [viewport][visual]: a squeezed surface is capped, scrolls its body, keeps header and footer", async ({
    page,
  }) => {
    await scene(page, "live-squeeze", { height: 340 });
    await openMenu(page, "Squeezed");
    const s = await box(surface(page));
    const t = await box(trig(page, "Squeezed"));
    const side = await surface(page).getAttribute("data-side");
    const space = side === "top" ? t.y - 4 : 340 - t.b - 4;
    expect(s.h).toBeGreaterThanOrEqual(120);
    expect(Math.abs(s.h - Math.max(120, space - 8))).toBeLessThanOrEqual(1);
    const body = surface(page).locator('[data-slot="anchored-overlay-body"]');
    const info = await body.evaluate((el) => ({
      scrolls: el.scrollHeight > el.clientHeight,
      overscroll: getComputedStyle(el).overscrollBehaviorY,
      overflow: getComputedStyle(el).overflowY,
    }));
    expect(info.scrolls).toBe(true);
    expect(info.overscroll).toBe("contain");
    expect(info.overflow).toBe("auto");
    const header = surface(page).locator(
      '[data-slot="anchored-overlay-header"]',
    );
    const footer = surface(page).locator(
      '[data-slot="anchored-overlay-footer"]',
    );
    const h0 = await box(header);
    const f0 = await box(footer);
    await body.evaluate((el) => (el.scrollTop = 200));
    await frames(page);
    expect(await box(header)).toEqual(h0);
    expect(await box(footer)).toEqual(f0);
    expect(f0.b).toBeLessThanOrEqual(s.b);
    expect(h0.y).toBeGreaterThanOrEqual(s.y);
    expect(await page.evaluate(() => window.scrollY)).toBe(0);
  });

  test("P5 ANO-15 ANO-17 [visual]: no frame paints the surface at the top-left; reduced motion removes the animation", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await scene(page, "live-basic");
    await page.evaluate(() => {
      const w = window as unknown as { __frames: unknown[]; __cls: number };
      w.__frames = [];
      w.__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries()) {
          const shift = e as PerformanceEntry & {
            value: number;
            hadRecentInput: boolean;
          };
          if (!shift.hadRecentInput) w.__cls += shift.value;
        }
      }).observe({ type: "layout-shift", buffered: false });
      const tick = () => {
        const el = document.querySelector(
          '[data-slot="anchored-overlay-content"]',
        );
        if (el) {
          const r = el.getBoundingClientRect();
          w.__frames.push({
            x: r.x,
            y: r.y,
            visibility: getComputedStyle(el).visibility,
          });
        }
        requestAnimationFrame(tick);
      };
      tick();
    });
    await trig(page, "Light actions").click();
    await settled(page);
    await page.waitForTimeout(300);
    const result = await page.evaluate(() => {
      const w = window as unknown as {
        __frames: { x: number; y: number; visibility: string }[];
        __cls: number;
      };
      return { frames: w.__frames, cls: w.__cls };
    });
    expect(result.frames.length).toBeGreaterThan(0);
    const atTopLeft = result.frames.filter(
      (f) => f.visibility === "visible" && f.x < 2 && f.y < 2,
    );
    expect(atTopLeft).toEqual([]);
    expect(result.cls).toBe(0);
    const anim = await surface(page).evaluate(
      (el) => getComputedStyle(el).animationName,
    );
    expect(anim).not.toBe("none");
    await page.keyboard.press("Escape");
    await expect(surface(page)).toHaveCount(0);

    await page.emulateMedia({ reducedMotion: "reduce" });
    await openMenu(page, "Light actions");
    const reduced = await surface(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return { name: cs.animationName, duration: cs.animationDuration };
    });
    expect(reduced.name).toBe("none");
    expect(["0s", "0ms"]).toContain(reduced.duration);
  });

  for (const [w, h] of [
    [390, 844],
    [320, 568],
  ] as const) {
    test(`P6 ANO-13 ANO-14 [viewport]: ${w}x${h} the Select is a bottom sheet with a scrim, 44px items, sticky footer, keyboard follow`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: w, height: h });
      await page.addInitScript(() => {
        const vv = new EventTarget() as EventTarget & {
          height: number;
          offsetTop: number;
          width: number;
        };
        vv.height = window.innerHeight;
        vv.offsetTop = 0;
        vv.width = window.innerWidth;
        Object.defineProperty(window, "visualViewport", {
          value: vv,
          configurable: true,
        });
        (window as unknown as { __setVV: (height: number) => void }).__setVV = (
          height,
        ) => {
          vv.height = height;
          vv.dispatchEvent(new Event("resize"));
        };
      });
      await openState(page, { slug: SLUG, stateId: "live-basic", width: w });
      await trig(page, "Ecosystem").click();
      const sheet = page.getByRole("dialog", { name: "Ecosystem" });
      await expect(sheet).toBeVisible();
      await expect(sheet).toHaveAttribute("aria-modal", "true");
      await expect(
        page.locator('[data-slot="modal-layer-scrim"]'),
      ).toBeVisible();
      await page.waitForTimeout(250);
      const s = await box(sheet);
      expect(s.x).toBe(0);
      expect(s.w).toBeCloseTo(w, 0);
      expect(Math.abs(s.b - h)).toBeLessThanOrEqual(1);
      const css = await sheet.evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          radius: cs.borderTopLeftRadius,
          padBottom: parseFloat(cs.paddingBottom),
          maxH: parseFloat(cs.maxHeight),
        };
      });
      expect(css.radius).toBe("12px");
      expect(css.padBottom).toBeGreaterThanOrEqual(8);
      expect(css.maxH).toBeCloseTo(h * 0.6, 0);
      const options = sheet.getByRole("option");
      expect(await options.count()).toBe(12);
      for (const item of await options.all()) {
        expect((await box(item)).h).toBeGreaterThanOrEqual(44 - 0.5);
      }
      const footer = sheet.locator('[data-slot="anchored-overlay-footer"]');
      const f0 = await box(footer);
      await sheet
        .locator('[data-slot="anchored-overlay-body"]')
        .evaluate((el) => (el.scrollTop = el.scrollHeight));
      await frames(page);
      expect(await box(footer)).toEqual(f0);
      expect(f0.b).toBeLessThanOrEqual(s.b + 0.5);
      // Virtual keyboard: the bottom edge follows visualViewport (G-82).
      await page.evaluate((height) => {
        (window as unknown as { __setVV: (h: number) => void }).__setVV(height);
      }, h - 300);
      await expect
        .poll(async () => Math.round((await box(sheet)).b))
        .toBe(h - 300);
      await page.keyboard.press("Escape");
      await expect(sheet).toHaveCount(0);
    });
  }

  test("P7 ANO-12 [viewport]: 479 is a sheet, 480 is anchored; a short narrow viewport fills 100dvh; 200% zoom stays anchored", async ({
    page,
    browser,
  }) => {
    // The stage is the container: content box = width less 32.
    await scene(page, "live-basic", { width: 511, height: 800 });
    await trig(page, "Ecosystem").click();
    await expect(page.locator(SHEET)).toBeVisible();
    await expect(surface(page)).toHaveCount(0);
    await page.keyboard.press("Escape");
    await scene(page, "live-basic", { width: 512, height: 800 });
    await trig(page, "Ecosystem").click();
    await expect(surface(page)).toBeVisible();
    await expect(page.locator(SHEET)).toHaveCount(0);

    await scene(page, "live-basic", { width: 420, height: 400 });
    await trig(page, "Ecosystem").click();
    const sheet = page.locator(SHEET);
    await expect(sheet).toBeVisible();
    await page.waitForTimeout(250);
    const s = await box(sheet);
    expect(Math.abs(s.h - 400)).toBeLessThanOrEqual(1);
    const footer = await box(
      sheet.locator('[data-slot="anchored-overlay-footer"]'),
    );
    expect(footer.b).toBeLessThanOrEqual(400.5);

    const zoom = await browser.newContext({
      viewport: { width: 640, height: 800 },
      deviceScaleFactor: 2,
    });
    const zpage = await zoom.newPage();
    await openState(zpage, { slug: SLUG, stateId: "live-basic", width: 640 });
    await zpage
      .getByRole("button", { name: "Light actions", exact: true })
      .click();
    await expect(zpage.locator(SURFACE)).toBeVisible();
    await settled(zpage);
    const zs = await box(zpage.locator(SURFACE));
    expect(zs.x).toBeGreaterThanOrEqual(8 - 0.5);
    await zoom.close();
  });

  test("P8 G-93 [visual]: a scaled preview frame keeps a 4 viewport-px gap and the surface is not scaled", async ({
    page,
  }) => {
    await scene(page, "live-scale");
    await openMenu(page, "Plain actions");
    const plain = await box(surface(page));
    await page.keyboard.press("Escape");
    await expect(surface(page)).toHaveCount(0);
    await openMenu(page, "Scaled actions");
    const t = await box(trig(page, "Scaled actions"));
    const s = await box(surface(page));
    expect(Math.abs(s.y - t.b - 4)).toBeLessThanOrEqual(0.5);
    expect(Math.abs(s.w - plain.w)).toBeLessThanOrEqual(0.5);
    expect(Math.abs(s.h - plain.h)).toBeLessThanOrEqual(0.5);
  });

  test("P9 ANO-01 ANO-08 [viewport]: not clipped by an overflow-hidden card; follows a scrolled card and a resized window", async ({
    page,
  }) => {
    await scene(page, "live-basic");
    await openMenu(page, "Row actions");
    const s = surface(page);
    const info = await s.evaluate((el) => ({
      inRoot: !!el.closest("[data-overlay-root]"),
      inCard: !!el.closest('[data-demo="card"]'),
    }));
    expect(info).toEqual({ inRoot: true, inCard: false });
    const card = await box(page.locator('[data-demo="card"]'));
    const sb = await box(s);
    expect(sb.b).toBeGreaterThan(card.b);
    const bottomHit = await page.evaluate(
      ([x, y]) =>
        document
          .elementFromPoint(x!, y!)
          ?.closest('[data-slot="anchored-overlay-content"]') !== null,
      [sb.x + sb.w / 2, sb.b - 6],
    );
    expect(bottomHit).toBe(true);
    // scroll the card's scroller: follow within two frames
    await page
      .locator('[data-demo="scroller"]')
      .evaluate((el) => (el.scrollTop = 12));
    await frames(page, 2);
    let t = await box(trig(page, "Row actions"));
    let cur = await box(s);
    expect(Math.abs(cur.y - t.b - 4)).toBeLessThanOrEqual(0.5);
    await page.setViewportSize({ width: 900, height: 700 });
    await frames(page, 2);
    t = await box(trig(page, "Row actions"));
    cur = await box(s);
    expect(Math.abs(cur.y - t.b - 4)).toBeLessThanOrEqual(0.5);
    expect(Math.abs(cur.r - t.r)).toBeLessThanOrEqual(0.5);
  });

  test("P10 ANO-06 [viewport]: min-width is the trigger width, capped at the viewport less 16px", async ({
    page,
  }) => {
    await scene(page, "live-edges");
    await openMenu(page, "Narrow");
    expect(
      await surface(page).evaluate((el) =>
        parseFloat(getComputedStyle(el).minWidth),
      ),
    ).toBeCloseTo(120, 0);
    expect(
      await surface(page).evaluate((el) => getComputedStyle(el).width),
    ).not.toBe("");
    await page.keyboard.press("Escape");
    await openMenu(page, "Wide");
    const wide = await box(surface(page));
    expect(wide.w).toBeGreaterThanOrEqual(600 - 0.5);
    await page.keyboard.press("Escape");
    await expect(surface(page)).toHaveCount(0);
    await page.setViewportSize({ width: 500, height: 900 });
    await openMenu(page, "Wide");
    const capped = await box(surface(page));
    expect(capped.w).toBeLessThanOrEqual(500 - 16 + 0.5);
  });

  test("P11 ANO-07 [visual]: a dark scope on a light page opens dark, a light scope on a dark page opens light, a compact scope is compact", async ({
    page,
  }) => {
    const paint = (loc: Locator) =>
      loc.evaluate((el) => getComputedStyle(el).backgroundColor);
    await scene(page, "live-basic", { theme: "light" });
    const pageBg = await page.evaluate(
      () => getComputedStyle(document.body).backgroundColor,
    );
    await openMenu(page, "Dark actions");
    await expect(surface(page)).toHaveAttribute("data-theme", "dark");
    const dark = await paint(surface(page));
    await page.keyboard.press("Escape");
    await openMenu(page, "Light actions");
    const light = await paint(surface(page));
    expect(dark).not.toBe(light);
    expect(dark).not.toBe(pageBg);
    await page.keyboard.press("Escape");
    await openMenu(page, "Compact actions");
    await expect(surface(page)).toHaveAttribute("data-density", "compact");
    const item = await box(surface(page).getByRole("menuitem").first());
    expect(item.h).toBeCloseTo(28, 0);
    await page.keyboard.press("Escape");
    await scene(page, "live-basic", { theme: "dark" });
    await openMenu(page, "Light actions");
    await expect(surface(page)).toHaveAttribute("data-theme", "light");
    const onDark = await paint(surface(page));
    expect(onDark).toBe(light);
  });

  test("P12 ANO-16 ANO-18 [visual]: skin in both themes, forced colors border and selected outline, contrast more edge", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await scene(page, "live-basic", { theme });
      await openMenu(page, "Ecosystem");
      const skin = await surface(page).evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          border: cs.borderTopWidth,
          radius: cs.borderTopLeftRadius,
          shadow: cs.boxShadow,
          pad: cs.paddingTop,
        };
      });
      expect(skin.border).toBe("1px");
      expect(skin.shadow).not.toBe("none");
      expect(surface(page).locator('[data-slot*="arrow"]')).toHaveCount(0);
    }
    await page.emulateMedia({ forcedColors: "active" });
    const forced = await surface(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      const selected = el.querySelector('[aria-selected="true"]');
      const sel = selected ? getComputedStyle(selected) : null;
      return {
        style: cs.borderTopStyle,
        width: cs.borderTopWidth,
        outlineStyle: sel?.outlineStyle,
        outlineWidth: sel?.outlineWidth,
      };
    });
    expect(forced.style).toBe("solid");
    expect(forced.width).toBe("1px");
    expect(forced.outlineStyle).toBe("solid");
    expect(forced.outlineWidth).toBe("2px");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    const strong = await surface(page).evaluate((el) => {
      const probe = document.createElement("i");
      probe.style.color = "var(--border-strong)";
      el.append(probe);
      const expected = getComputedStyle(probe).color;
      probe.remove();
      return { edge: getComputedStyle(el).borderTopColor, expected };
    });
    expect(strong.edge).toBe(strong.expected);
  });

  test("P13 ANO-22 G-21 [axe]: no axe violations open, both themes; targets 24px fine, 44px coarse", async ({
    page,
    browser,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await scene(page, "live-basic", { theme });
      for (const name of ["Light actions", "Ecosystem"]) {
        await openMenu(page, name);
        const results = await new AxeBuilder({ page })
          .include("[data-overlay-root]")
          .analyze();
        expect(results.violations, `${theme} ${name}`).toEqual([]);
        for (const item of await surface(page)
          .locator('[role="menuitem"],[role="option"]')
          .all()) {
          expect((await box(item)).h).toBeGreaterThanOrEqual(24);
        }
        await page.keyboard.press("Escape");
        await expect(surface(page)).toHaveCount(0);
      }
    }
    const touch = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 1280, height: 900 },
    });
    const tpage = await touch.newPage();
    await openState(tpage, { slug: SLUG, stateId: "live-basic", width: 1280 });
    await tpage.getByRole("button", { name: "Ecosystem", exact: true }).tap();
    const sheet = tpage.getByRole("dialog", { name: "Ecosystem" });
    await expect(sheet).toBeVisible();
    await tpage.waitForTimeout(250);
    for (const item of await sheet.getByRole("option").all()) {
      expect((await box(item)).h).toBeGreaterThanOrEqual(44 - 0.5);
    }
    const results = await new AxeBuilder({ page: tpage })
      .include("[data-overlay-root]")
      .analyze();
    expect(results.violations).toEqual([]);
    await touch.close();
  });

  test("ANO-11 [unit]: a menu sits on --z-menu, inside a dialog on --z-dialog-menu above the dialog", async ({
    page,
  }) => {
    await scene(page, "live-basic");
    await openMenu(page, "Light actions");
    const z = await surface(page).evaluate((el) => ({
      layer: el.getAttribute("data-layer"),
      z: getComputedStyle(el).zIndex,
      token: getComputedStyle(document.documentElement)
        .getPropertyValue("--z-menu")
        .trim(),
    }));
    expect(z.layer).toBe("menu");
    expect(z.z).toBe(z.token);
    await scene(page, "live-dialog");
    await expect(
      page.getByRole("dialog", { name: "Add upstream" }),
    ).toBeVisible();
    await trig(page, "Dialog ecosystem").click();
    await settled(page);
    const inner = await surface(page).evaluate((el) => ({
      layer: el.getAttribute("data-layer"),
      z: getComputedStyle(el).zIndex,
      token: getComputedStyle(document.documentElement)
        .getPropertyValue("--z-dialog-menu")
        .trim(),
    }));
    expect(inner.layer).toBe("dialog-menu");
    expect(inner.z).toBe(inner.token);
    const s = await box(surface(page));
    const top = await page.evaluate(
      ([x, y]) =>
        document
          .elementFromPoint(x!, y!)
          ?.closest("[data-slot]")
          ?.getAttribute("data-slot") ?? null,
      [s.x + s.w / 2, s.y + 20],
    );
    expect(["anchored-overlay-content", "anchored-overlay-list"]).toContain(
      top,
    );
  });

  test("P15 G-83 [visual]: an item keeps its box across default, hover, focus and selected", async ({
    page,
  }) => {
    await scene(page, "live-basic");
    await openMenu(page, "Ecosystem");
    const items = surface(page).getByRole("option");
    const second = items.nth(1);
    const boxes: Box[] = [];
    boxes.push(await box(second));
    await second.hover();
    boxes.push(await box(second));
    await page.mouse.move(0, 0);
    await second.focus();
    boxes.push(await box(second));
    boxes.push(await box(items.nth(0)));
    for (const b of boxes) {
      expect(b.w).toBeCloseTo(boxes[0]!.w, 1);
      expect(b.h).toBeCloseTo(boxes[0]!.h, 1);
    }
  });

  test("P16 ANO-09 ANO-10 [keyboard]: real Tab order, the ring is 2px inside the item, 3px under contrast more, focus returns on Escape", async ({
    page,
  }) => {
    await scene(page, "live-basic");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const target = trig(page, "Ecosystem");
    for (let i = 0; i < 10; i++) {
      await page.keyboard.press("Tab");
      if (await target.evaluate((el) => el === document.activeElement)) break;
    }
    await expect(target).toBeFocused();
    await page.keyboard.press("Enter");
    await settled(page);
    const first = surface(page).getByRole("option").first();
    await expect(first).toBeFocused();
    const ring = await first.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        matches: el.matches(":focus-visible"),
        width: cs.outlineWidth,
        offset: parseFloat(cs.outlineOffset),
        style: cs.outlineStyle,
      };
    });
    expect(ring.matches).toBe(true);
    expect(ring.width).toBe("2px");
    expect(ring.style).toBe("solid");
    expect(ring.offset).toBeLessThan(0);
    await page.keyboard.press("ArrowDown");
    await expect(surface(page).getByRole("option").nth(1)).toBeFocused();
    await page.emulateMedia({ contrast: "more" });
    expect(
      await surface(page)
        .getByRole("option")
        .nth(1)
        .evaluate((el) => getComputedStyle(el).outlineWidth),
    ).toBe("3px");
    await page.keyboard.press("Escape");
    await expect(surface(page)).toHaveCount(0);
    await expect(target).toBeFocused();
  });

  test("P9 ANO-19 [viewport]: a trigger removed from layout closes the surface at once", async ({
    page,
  }) => {
    await scene(page, "live-basic");
    await openMenu(page, "Light actions");
    await trig(page, "Light actions").evaluate(
      (el) => ((el as HTMLElement).style.display = "none"),
    );
    await expect(surface(page)).toHaveCount(0);
  });
});

void (undefined as unknown as Browser);
