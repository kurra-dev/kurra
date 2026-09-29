import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Locator, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite } from "../support/visual";

visualSuite("popover");

// Browser cases P1 to P11 of the contract against the real component (popover.demo.tsx, live-* states).
const SLUG = "popover";
const SURFACE = '[data-slot="popover-content"]';

type Box = { x: number; y: number; w: number; h: number; r: number; b: number };
async function box(loc: Locator): Promise<Box> {
  return loc.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return { x: r.x, y: r.y, w: r.width, h: r.height, r: r.right, b: r.bottom };
  });
}
async function scene(
  page: Page,
  stateId: string,
  opts: {
    width?: number;
    height?: number;
    density?: string;
    theme?: "light" | "dark";
  } = {},
) {
  const { width = 1280, height = 900, density, theme } = opts;
  await page.setViewportSize({ width: Math.max(width + 32, 320), height });
  await openState(page, { slug: SLUG, stateId, width, density, theme });
}
const surface = (page: Page) => page.locator(SURFACE);
const trig = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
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
const openBy = async (page: Page, name: string) => {
  await trig(page, name).click();
  await settled(page);
};

test.describe("popover browser behavior", () => {
  test("P1 POP-04 [viewport]: at 480 the surface is anchored, 200 to 360 wide, and flips above near the bottom edge", async ({
    page,
  }) => {
    await scene(page, "live-edge", { width: 448, height: 700 });
    await openBy(page, "+3");
    const t = await box(trig(page, "+3"));
    const s = await box(surface(page));
    expect(s.w).toBeGreaterThanOrEqual(200);
    expect(s.w).toBeLessThanOrEqual(360);
    expect(s.b).toBeLessThanOrEqual(t.y);
    await expect(surface(page)).not.toHaveAttribute("aria-modal");
    expect(await page.locator('[data-slot="modal-layer-scrim"]').count()).toBe(
      0,
    );
    await expect(surface(page)).toHaveAttribute("data-side", "top");
  });

  test("P1 POP-04 [viewport]: at 479 it stays anchored (no sheet) and takes the whole width less the two 8px margins", async ({
    page,
  }) => {
    await scene(page, "live-ready", { width: 447, height: 700 });
    await openBy(page, "+3");
    const s = await box(surface(page));
    expect(Math.abs(s.w - (479 - 16))).toBeLessThanOrEqual(1);
    expect(Math.abs(s.x - 8)).toBeLessThanOrEqual(1);
    expect(Math.abs(479 - s.r - 8)).toBeLessThanOrEqual(1);
    expect(await page.locator('[data-slot="modal-layer-scrim"]').count()).toBe(
      0,
    );
    await expect(surface(page)).not.toHaveAttribute("aria-modal");
    // The trigger is still visible above or below: it is a popover, not a sheet.
    const t = await box(trig(page, "+3"));
    expect(s.y >= t.b || s.b <= t.y).toBe(true);
  });

  test("P1 POP-04 [viewport]: at 360 and 320 the surface never leaves the viewport", async ({
    page,
  }) => {
    for (const w of [360, 320]) {
      await scene(page, "live-ready", { width: w - 32, height: 640 });
      await openBy(page, "+3");
      const s = await box(surface(page));
      expect(s.x).toBeGreaterThanOrEqual(7);
      expect(s.r).toBeLessThanOrEqual(w - 7);
      expect(s.w).toBeGreaterThanOrEqual(200);
      await page.keyboard.press("Escape");
      await expect(surface(page)).toHaveCount(0);
    }
  });

  test("P2 POP-04 [viewport][visual]: content taller than 60dvh scrolls its body, never sideways, never the page", async ({
    page,
  }) => {
    for (const width of [1280, 390]) {
      await scene(page, "live-tall", { width, height: 700 });
      await openBy(page, "+40");
      const s = await box(surface(page));
      expect(s.h).toBeLessThanOrEqual(700 * 0.6 + 1);
      expect(s.w).toBeGreaterThanOrEqual(200);
      expect(s.w).toBeLessThanOrEqual(360 + (width < 480 ? 200 : 0));
      const body = await page
        .locator('[data-slot="popover-body"]')
        .evaluate((el) => ({
          sh: el.scrollHeight,
          ch: el.clientHeight,
          sw: el.scrollWidth,
          cw: el.clientWidth,
          oy: getComputedStyle(el).overflowY,
        }));
      expect(body.sh).toBeGreaterThan(body.ch);
      expect(body.sw).toBeLessThanOrEqual(body.cw);
      expect(["auto", "scroll"]).toContain(body.oy);
      const page_ = await page.evaluate(() => ({
        sw: document.documentElement.scrollWidth,
        cw: document.documentElement.clientWidth,
      }));
      expect(page_.sw).toBeLessThanOrEqual(page_.cw);
      await page.keyboard.press("Escape");
    }
  });

  test("P2 POP-04 [viewport]: the wheel over the body scrolls the body, not the page", async ({
    page,
  }) => {
    await scene(page, "live-tall", { width: 1280, height: 700 });
    await openBy(page, "+40");
    const body = page.locator('[data-slot="popover-body"]');
    await body.hover();
    await page.mouse.wheel(0, 300);
    await expect
      .poll(() => body.evaluate((el) => el.scrollTop))
      .toBeGreaterThan(0);
    expect(await page.evaluate(() => window.scrollY)).toBe(0);
  });

  test("P3 [visual]: the gap under the trigger is 8px comfortable and 4px compact; loading and error live states", async ({
    page,
  }) => {
    for (const [density, gap] of [
      ["comfortable", 8],
      ["compact", 4],
    ] as const) {
      await scene(page, "live-ready", { density });
      await openBy(page, "+3");
      const t = await box(trig(page, "+3"));
      const s = await box(surface(page));
      expect(Math.abs(s.y - t.b - gap)).toBeLessThanOrEqual(1);
      await page.keyboard.press("Escape");
      await expect(surface(page)).toHaveCount(0);
    }
    await scene(page, "live-loading");
    await openBy(page, "+3");
    await expect(page.locator('[data-slot="popover-body"]')).toHaveAttribute(
      "aria-busy",
      "true",
    );
    await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(3);
    await page.keyboard.press("Escape");
    await scene(page, "live-error");
    await openBy(page, "+3");
    await expect(page.getByRole("button", { name: "Retry" })).toBeVisible();
    await page.getByRole("button", { name: "Retry" }).click();
    await expect(page.getByText("attempt 2")).toBeVisible();
  });

  test("P4 G-07 G-08 [visual]: forced colors keep a 1px border and an outline focus ring; contrast more uses the strong edge", async ({
    page,
  }) => {
    await scene(page, "live-tab");
    await page.emulateMedia({ forcedColors: "active" });
    await openBy(page, "+3");
    const forced = await surface(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return { style: cs.borderTopStyle, width: cs.borderTopWidth };
    });
    expect(forced).toEqual({ style: "solid", width: "1px" });
    await page.keyboard.press("Tab");
    const ring = await page
      .getByRole("link", { name: "Registry settings" })
      .evaluate((el) => {
        const cs = getComputedStyle(el);
        return { style: cs.outlineStyle, width: cs.outlineWidth };
      });
    expect(ring.style).toBe("solid");
    expect(parseFloat(ring.width)).toBeGreaterThanOrEqual(2);
    await page.keyboard.press("Escape");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await openBy(page, "+3");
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

  test("P5 G-32 [visual]: reduced motion removes the animation and any translation; otherwise it fades in", async ({
    page,
  }) => {
    await scene(page, "live-ready");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await trig(page, "+3").click();
    await expect(surface(page)).toBeAttached();
    const anim = await surface(page).evaluate(
      (el) => getComputedStyle(el).animationName,
    );
    expect(anim).not.toBe("none");
    await page.keyboard.press("Escape");
    await expect(surface(page)).toHaveCount(0);
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openBy(page, "+3");
    const reduced = await surface(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return { name: cs.animationName, duration: cs.animationDuration };
    });
    expect(reduced.name).toBe("none");
    expect(["0s", "0ms"]).toContain(reduced.duration);
  });

  test("P6 POP-03 [keyboard]: real Tab order, the ring is 2px, 3px under contrast more", async ({
    page,
  }) => {
    await scene(page, "live-tab");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const target = trig(page, "+3");
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press("Tab");
      if (await target.evaluate((el) => el === document.activeElement)) break;
    }
    await expect(target).toBeFocused();
    await page.keyboard.press("Enter");
    await settled(page);
    await expect(target).toHaveAttribute("aria-expanded", "true");
    // Focus enters the popover itself; the first Tab reaches the first link.
    await page.keyboard.press("Tab");
    const first = page.getByRole("link", { name: "Registry settings" });
    await expect(first).toBeFocused();
    const ring = await first.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        matches: el.matches(":focus-visible"),
        width: cs.outlineWidth,
        style: cs.outlineStyle,
      };
    });
    expect(ring).toEqual({ matches: true, width: "2px", style: "solid" });
    await page.emulateMedia({ contrast: "more" });
    expect(
      await first.evaluate((el) => getComputedStyle(el).outlineWidth),
    ).toBe("3px");
  });

  test("P7 G-21 POP-07 [viewport]: with touch the list rows are at least 44px and a tap opens and dismisses it", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await scene(page, "live-ready", { width: 390, height: 844 });
    await trig(page, "+3").tap();
    await settled(page);
    const rows = await page
      .locator('[data-slot="popover-body"] li')
      .evaluateAll((els) => els.map((el) => el.getBoundingClientRect().height));
    expect(rows.length).toBe(5);
    for (const h of rows) expect(h).toBeGreaterThanOrEqual(44);
    const close = await box(page.getByRole("button", { name: "Close" }));
    expect(close.h).toBeGreaterThanOrEqual(44);
    await page.getByRole("button", { name: "Close" }).tap();
    await expect(surface(page)).toHaveCount(0);
    await ctx.close();
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 POP-02 [axe]: no violations in ${theme} for every live state`, async ({
      page,
    }) => {
      for (const [stateId, name] of [
        ["live-tab", "+3"],
        ["live-ready", "+3"],
        ["live-loading", "+3"],
        ["live-error", "+3"],
        ["live-form", "Rename"],
        ["live-tall", "+40"],
      ] as const) {
        await scene(page, stateId, { theme });
        await openBy(page, name);
        const results = await new AxeBuilder({ page })
          .include("[data-overlay-root]")
          .analyze();
        expect(results.violations, `${theme} ${stateId}`).toEqual([]);
        await page.keyboard.press("Escape");
        await expect(surface(page)).toHaveCount(0);
      }
    });
  }

  test("P9 contrast [contrast]: body text and secondary text meet 4.5:1 on the raised surface, both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await scene(page, "live-form", { theme });
      await openBy(page, "Rename");
      const pairs = await page.evaluate(() => {
        const parse = (c: string) => {
          const m = c.match(/[\d.]+/g)!.map(Number);
          return m.slice(0, 3);
        };
        const lum = ([r, g, b]: number[]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (fg: string, bg: string) => {
          const a = lum(parse(fg));
          const b = lum(parse(bg));
          return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
        };
        const surface = document.querySelector<HTMLElement>(
          '[data-slot="popover-content"]',
        )!;
        const bg = getComputedStyle(surface).backgroundColor;
        const title = getComputedStyle(
          surface.querySelector('[data-slot="popover-title"]')!,
        ).color;
        const muted = getComputedStyle(
          surface.querySelector('[data-slot="popover-description"]')!,
        ).color;
        return { default: ratio(title, bg), muted: ratio(muted, bg) };
      });
      expect(pairs.default, theme).toBeGreaterThanOrEqual(4.5);
      expect(pairs.muted, theme).toBeGreaterThanOrEqual(4.5);
    }
  });

  test("P11 POP-03 [keyboard] (required, R-03): Tab from the last item closes and focuses the next tabbable after the trigger; Shift+Tab from the first closes to the trigger; no loop", async ({
    page,
  }) => {
    await scene(page, "live-tab");
    const trigger = trig(page, "+3");
    const first = page.getByRole("link", { name: "Registry settings" });
    const last = page.getByRole("link", { name: "View upstreams" });
    const after = page.getByRole("button", { name: "After", exact: true });

    // Tab forward: trigger, first, last, then out to After with the popover closed.
    await trigger.focus();
    await page.keyboard.press("Enter");
    await settled(page);
    await page.keyboard.press("Tab");
    await expect(first).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(last).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(after).toBeFocused();
    await expect(surface(page)).toHaveCount(0);
    await expect(trigger).toHaveAttribute("aria-expanded", "false");

    // Shift+Tab inside: last goes back to first (no close), first goes to the trigger (closed).
    await trigger.focus();
    await page.keyboard.press("Enter");
    await settled(page);
    await last.focus();
    await page.keyboard.press("Shift+Tab");
    await expect(first).toBeFocused();
    await expect(surface(page)).toHaveCount(1);
    await page.keyboard.press("Shift+Tab");
    await expect(trigger).toBeFocused();
    await expect(surface(page)).toHaveCount(0);
    await expect(trigger).toHaveAttribute("aria-expanded", "false");

    // From the trigger, Tab enters the popover, and Escape returns to the trigger.
    await page.keyboard.press("Enter");
    await settled(page);
    await page.keyboard.press("Escape");
    await expect(surface(page)).toHaveCount(0);
    await expect(trigger).toBeFocused();
  });

  test("POP-03 [keyboard]: an outside press closes it and does not steal the focus from what was pressed", async ({
    page,
  }) => {
    await scene(page, "live-tab");
    await openBy(page, "+3");
    await page.getByRole("button", { name: "After", exact: true }).click();
    await expect(surface(page)).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "After", exact: true }),
    ).toBeFocused();
  });

  test("POP-05 [layer]: the surface sits on the menu layer above page content", async ({
    page,
  }) => {
    await scene(page, "live-ready");
    await openBy(page, "+3");
    await expect(surface(page)).toHaveAttribute("data-layer", "menu");
    const z = await surface(page).evaluate((el) => getComputedStyle(el).zIndex);
    const menu = await page.evaluate(() =>
      getComputedStyle(document.documentElement)
        .getPropertyValue("--z-menu")
        .trim(),
    );
    expect(z).toBe(menu);
  });
});
