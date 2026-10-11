import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("tooltip");

const tip = (page: Page) => page.locator('[data-slot="tooltip-content"]');

async function box(page: Page, selector: string) {
  const b = await page.locator(selector).first().boundingBox();
  if (!b) throw new Error(`no box for ${selector}`);
  return b;
}

test.describe("tooltip browser behavior", () => {
  test("P6 TIP-03 [keyboard]: a real Tab opens the tip, a mouse click focus does not", async ({
    page,
  }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    const copy = page.getByRole("button", { name: "Copy install command" });
    await page.mouse.click(1, 1);
    await page.keyboard.press("Tab");
    await expect(copy).toBeFocused();
    await expect(tip(page)).toHaveText("Copy install command");
    await page.keyboard.press("Escape");
    await expect(tip(page)).toHaveCount(0);
    await expect(copy).toBeFocused();
    await page.mouse.move(400, 400);
    await copy.click();
    await expect(copy).toBeFocused();
    await page.waitForTimeout(700);
    await expect(tip(page)).toHaveCount(0);
  });

  test("P6 TIP-03 [keyboard]: a programmatic focus() does not open", async ({
    page,
  }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    await page.getByRole("button", { name: "Revoke token" }).focus();
    await page.waitForTimeout(200);
    await expect(tip(page)).toHaveCount(0);
  });

  test("TIP-02: hover opens after 500ms and the trigger does not shift (CLS)", async ({
    page,
  }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    const copy = page.getByRole("button", { name: "Copy install command" });
    const before = await copy.boundingBox();
    await copy.hover();
    await page.waitForTimeout(250);
    await expect(tip(page)).toHaveCount(0);
    await expect(tip(page)).toBeVisible({ timeout: 1500 });
    expect(await copy.boundingBox()).toEqual(before);
    const t = await tip(page).boundingBox();
    const c = before!;
    // top, centered, 4px from the trigger (TIP-08)
    expect(Math.round(c.y - (t!.y + t!.height))).toBe(4);
    expect(Math.abs(t!.x + t!.width / 2 - (c.x + c.width / 2))).toBeLessThan(1);
  });

  test("TIP-03 the skip window: the second and third icon open at once once warm", async ({
    page,
  }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    await page.getByRole("button", { name: "Copy install command" }).hover();
    await expect(tip(page)).toBeVisible({ timeout: 1500 });
    const next = page.getByRole("button", { name: "Open in registry" });
    await next.hover();
    // Radix ignores the first move while the pointer is still in transit from the open tip; a real pointer keeps moving.
    const nb = (await next.boundingBox())!;
    await page.mouse.move(nb.x + nb.width / 2 + 16, nb.y + nb.height / 2 + 12, {
      steps: 6,
    });
    await expect(tip(page)).toHaveText("Open in registry", { timeout: 150 });
    await expect(tip(page)).toHaveCount(1);
  });

  test("TIP-14 [keyboard]: the tip is hoverable and stays while the pointer is on it", async ({
    page,
  }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    const copy = page.getByRole("button", { name: "Copy install command" });
    await copy.hover();
    await expect(tip(page)).toBeVisible({ timeout: 1500 });
    const t = await tip(page).boundingBox();
    await page.mouse.move(t!.x + t!.width / 2, t!.y + t!.height / 2, {
      steps: 4,
    });
    await page.waitForTimeout(300);
    await expect(tip(page)).toBeVisible();
    await page.mouse.move(700, 700);
    await page.mouse.move(760, 740, { steps: 3 });
    await expect(tip(page)).toHaveCount(0);
  });

  test("TIP-04: scrolling the window closes an open tip", async ({ page }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    await page.evaluate(() => {
      document.body.style.minHeight = "3000px";
    });
    await page.keyboard.press("Tab");
    await expect(tip(page)).toBeVisible();
    await page.mouse.wheel(0, 300);
    await expect(tip(page)).toHaveCount(0);
  });

  test("TIP-11 [keyboard]: truncated tips only where the value is cut", async ({
    page,
  }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    const cut = page.getByText("platform-team-eu-central-production");
    const notCut = page.getByText("ci-tokens");
    await expect(cut).toHaveAttribute("tabindex", "0");
    await expect(notCut).not.toHaveAttribute("tabindex", /.*/);
    await notCut.hover();
    await page.waitForTimeout(700);
    await expect(tip(page)).toHaveCount(0);
    await cut.hover();
    await expect(tip(page)).toHaveText("platform-team-eu-central-production", {
      timeout: 1500,
    });
  });

  test("TIP-06 [axe]: the description of an unavailable control is permanent", async ({
    page,
  }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    const add = page.getByRole("button", { name: "Add upstream" });
    await expect(add).toHaveAccessibleDescription("Requires upstreams:write");
    const name = page.getByRole("button", { name: "Copy install command" });
    await expect(name).not.toHaveAttribute("aria-describedby", /.*/);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 TIP-06 [axe]: open tips in the ${theme} theme have no violations`, async ({
      page,
    }) => {
      await openState(page, { slug: "tooltip", stateId: "live", theme });
      await page.keyboard.press("Tab");
      await expect(tip(page)).toBeVisible();
      const results = await new AxeBuilder({ page })
        // Page-level rules do not apply to a component harness page.
        .disableRules(["landmark-one-main", "page-has-heading-one", "region"])
        .analyze();
      expect(results.violations.map((v) => v.id)).toEqual([]);
      await page.keyboard.press("Tab");
      await page.keyboard.press("Tab");
      await page.keyboard.press("Tab");
      await expect(tip(page)).toHaveText("Requires upstreams:write");
      const again = await new AxeBuilder({ page })
        // Page-level rules do not apply to a component harness page.
        .disableRules(["landmark-one-main", "page-has-heading-one", "region"])
        .analyze();
      expect(again.violations.map((v) => v.id)).toEqual([]);
    });
  }

  test("P1 TIP-08 [viewport]: at each edge the tip flips and stays 8px inside the viewport", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 800, height: 600 });
    await openState(page, { slug: "tooltip", stateId: "edges" });
    const vp = page.viewportSize()!;
    for (const name of ["Left edge", "Right edge", "Top edge", "Bottom edge"]) {
      const trigger = page.getByRole("button", { name });
      await page.mouse.move(400, 300);
      await trigger.focus();
      await page.keyboard.press("Shift+Tab");
      await page.keyboard.press("Tab");
      await expect(trigger).toBeFocused();
      const t = await tip(page).boundingBox();
      expect(t!.x).toBeGreaterThanOrEqual(8 - 0.5);
      expect(t!.y).toBeGreaterThanOrEqual(8 - 0.5);
      expect(t!.x + t!.width).toBeLessThanOrEqual(vp.width - 8 + 0.5);
      expect(t!.y + t!.height).toBeLessThanOrEqual(vp.height - 8 + 0.5);
      const c = (await trigger.boundingBox())!;
      const above = t!.y + t!.height <= c.y + 0.5;
      const below = t!.y >= c.y + c.height - 0.5;
      expect(above || below).toBe(true);
      if (name === "Top edge") expect(below).toBe(true);
      if (name === "Left edge" || name === "Right edge")
        expect(above).toBe(true);
      await page.keyboard.press("Escape");
    }
  });

  for (const [label, width, height] of [
    ["320px", 320, 640],
    ["200% zoom (640 CSS px at 2x)", 640, 400],
  ] as const) {
    test(`P1 TIP-08 [viewport]: at ${label} the tip is at most the viewport minus 16px and wraps`, async ({
      browser,
    }) => {
      const ctx = await browser.newContext({
        viewport: { width, height },
        deviceScaleFactor: label.startsWith("200") ? 2 : 1,
        reducedMotion: "reduce",
      });
      const page = await ctx.newPage();
      await openState(page, { slug: "tooltip", stateId: "edges" });
      await page.getByRole("button", { name: "Long" }).focus();
      await page.keyboard.press("Shift+Tab");
      await page.keyboard.press("Tab");
      await expect(tip(page)).toBeVisible();
      const t = (await tip(page).boundingBox())!;
      expect(t.width).toBeLessThanOrEqual(Math.min(280, width - 16) + 0.5);
      expect(t.x).toBeGreaterThanOrEqual(8 - 0.5);
      expect(t.x + t.width).toBeLessThanOrEqual(width - 8 + 0.5);
      const lines = await tip(page).evaluate((el) => {
        const lh = parseFloat(getComputedStyle(el).lineHeight);
        const pad =
          parseFloat(getComputedStyle(el).paddingTop) +
          parseFloat(getComputedStyle(el).paddingBottom);
        return Math.round((el.getBoundingClientRect().height - pad) / lh);
      });
      expect(lines).toBeGreaterThan(1);
      expect(lines).toBeLessThanOrEqual(3);
      await ctx.close();
    });
  }

  test("P2 TIP-08 [viewport]: the tip is above a dialog and a toast region", async ({
    page,
  }) => {
    await openState(page, { slug: "tooltip", stateId: "in-dialog" });
    await expect(page.getByRole("dialog")).toBeVisible();
    const trigger = page.getByRole("button", { name: "Revoke token" });
    await trigger.hover();
    await expect(tip(page)).toBeVisible({ timeout: 1500 });
    const t = (await tip(page).boundingBox())!;
    const z = await tip(page).evaluate((el) => getComputedStyle(el).zIndex);
    expect(z).toBe("700");
    // Hit-test the tip centre: it wins over the dialog. Then move the toast under the tip and test again.
    const hit = (x: number, y: number) =>
      page.evaluate(
        ([px, py]) =>
          document
            .elementFromPoint(px!, py!)
            ?.closest('[data-slot="tooltip-content"]') !== null,
        [x, y],
      );
    expect(await hit(t.x + t.width / 2, t.y + t.height / 2)).toBe(true);
    await page.evaluate(
      ([x, y]) => {
        const toast = document.querySelector<HTMLElement>("[data-fake-toast]");
        if (!toast) throw new Error("no toast");
        toast.style.left = `${x! - 100}px`;
        toast.style.top = `${y! - 30}px`;
      },
      [t.x + t.width / 2, t.y + t.height / 2],
    );
    expect(await hit(t.x + t.width / 2, t.y + t.height / 2)).toBe(true);
  });

  test("P4 G-07 [visual]: high contrast adds a 1px currentColor border; forced colors use Canvas", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "reduce" });
    const page = await ctx.newPage();
    await openState(page, { slug: "tooltip", stateId: "live" });
    await page.keyboard.press("Tab");
    await expect(tip(page)).toBeVisible();
    const plain = await tip(page).evaluate(
      (el) => getComputedStyle(el).borderTopWidth,
    );
    expect(plain).toBe("0px");
    await page.emulateMedia({ contrast: "more" });
    const more = await tip(page).evaluate((el) => {
      const s = getComputedStyle(el);
      return [s.borderTopWidth, s.borderTopStyle, s.borderTopColor, s.color];
    });
    expect(more[0]).toBe("1px");
    expect(more[1]).toBe("solid");
    expect(more[2]).toBe(more[3]);
    await page.emulateMedia({ forcedColors: "active" });
    const forced = await tip(page).evaluate((el) => {
      const s = getComputedStyle(el);
      return [s.borderTopWidth, s.backgroundColor, s.color, s.borderTopColor];
    });
    expect(forced[0]).toBe("1px");
    // Canvas and CanvasText resolve to system colors, never the tooltip tokens.
    expect(forced[1]).not.toBe("rgb(15, 23, 42)");
    expect(forced[2]).toBe(forced[3]);
    await ctx.close();
  });

  test("P5 G-32 [visual]: with reduced motion the tip has no entrance animation", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "reduce" });
    const page = await ctx.newPage();
    await openState(page, { slug: "tooltip", stateId: "live" });
    await page.keyboard.press("Tab");
    await expect(tip(page)).toBeVisible();
    const reduced = await tip(page).evaluate((el) => {
      const s = getComputedStyle(el);
      return { name: s.animationName, opacity: s.opacity };
    });
    expect(reduced.name).toBe("none");
    expect(reduced.opacity).toBe("1");
    await ctx.close();

    const motion = await browser.newContext({ reducedMotion: "no-preference" });
    const p2 = await motion.newPage();
    await openState(p2, { slug: "tooltip", stateId: "live" });
    await p2.keyboard.press("Tab");
    await expect(tip(p2)).toBeVisible();
    const name = await tip(p2).evaluate(
      (el) => getComputedStyle(el).animationName,
    );
    expect(name).not.toBe("none");
    await motion.close();
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P9 [contrast]: text on the fill and the fill on the three surfaces in ${theme}`, async ({
      page,
    }) => {
      await openState(page, { slug: "tooltip", stateId: "live", theme });
      await page.keyboard.press("Tab");
      await expect(tip(page)).toBeVisible();
      const ratios = await page.evaluate(() => {
        const rgb = (v: string) => {
          const probe = document.createElement("i");
          probe.style.color = v;
          document.body.append(probe);
          const c = getComputedStyle(probe).color;
          probe.remove();
          return (c.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        };
        const lum = (c: number[]) => {
          const [r, g, b] = c.map((x) => {
            const s = x / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          });
          return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
        };
        const ratio = (a: number[], b: number[]) => {
          const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
          return (hi! + 0.05) / (lo! + 0.05);
        };
        const el = document.querySelector('[data-slot="tooltip-content"]')!;
        const s = getComputedStyle(el);
        const fill = rgb(s.backgroundColor);
        const scope = document.querySelector("[data-overlay-root]") ?? el;
        const surface = (n: string) =>
          rgb(getComputedStyle(scope).getPropertyValue(n));
        return {
          text: ratio(rgb(s.color), fill),
          surface: ratio(fill, surface("--bg-surface")),
          canvas: ratio(fill, surface("--bg-canvas")),
          raised: ratio(fill, surface("--bg-raised")),
        };
      });
      expect(ratios.text).toBeGreaterThanOrEqual(4.5);
      expect(ratios.surface).toBeGreaterThanOrEqual(3);
      expect(ratios.canvas).toBeGreaterThanOrEqual(3);
      expect(ratios.raised).toBeGreaterThanOrEqual(3);
    });
  }

  test("P7 TIP-13 [viewport]: on a coarse pointer a tap opens nothing; a 500ms long press opens and hides 1.5s after release", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      reducedMotion: "reduce",
    });
    const page = await ctx.newPage();
    await openState(page, { slug: "tooltip", stateId: "long-press" });
    const trigger = page.getByRole("button", { name: "Copy install command" });
    const b = (await trigger.boundingBox())!;
    const x = b.x + b.width / 2;
    const y = b.y + b.height / 2;
    await page.touchscreen.tap(x, y);
    await page.waitForTimeout(800);
    await expect(tip(page)).toHaveCount(0);

    const cdp = await ctx.newCDPSession(page);
    const touch = (type: "touchStart" | "touchEnd") =>
      cdp.send("Input.dispatchTouchEvent", {
        type,
        touchPoints: type === "touchStart" ? [{ x, y }] : [],
      });
    await touch("touchStart");
    await page.waitForTimeout(350);
    await expect(tip(page)).toHaveCount(0);
    await expect(tip(page)).toBeVisible({ timeout: 600 });
    await touch("touchEnd");
    await page.waitForTimeout(1000);
    await expect(tip(page)).toBeVisible();
    await expect(tip(page)).toHaveCount(0, { timeout: 1500 });
    await ctx.close();
  });

  test("TIP-05: a fine-pointer press closes the tip", async ({ page }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    const copy = page.getByRole("button", { name: "Copy install command" });
    await copy.hover();
    await expect(tip(page)).toBeVisible({ timeout: 1500 });
    await page.mouse.down();
    await expect(tip(page)).toHaveCount(0);
    await page.mouse.up();
  });

  test("TIP-09: the live tip has no arrow and no shadow", async ({ page }) => {
    await openState(page, { slug: "tooltip", stateId: "live" });
    await page.keyboard.press("Tab");
    await expect(tip(page)).toBeVisible();
    const style = await tip(page).evaluate((el) => ({
      shadow: getComputedStyle(el).boxShadow,
      arrow: el.querySelector("svg") !== null,
      border: getComputedStyle(el).borderTopWidth,
      radius: getComputedStyle(el).borderTopLeftRadius,
    }));
    expect(style.shadow).toBe("none");
    expect(style.arrow).toBe(false);
    expect(style.border).toBe("0px");
    expect(style.radius).not.toBe("0px");
    void box;
  });
});
