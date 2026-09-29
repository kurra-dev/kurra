import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite, type Theme } from "../support/visual";

visualSuite("confirm-dialog");

// Browser cases (P1 to P9): the real ConfirmDialog through the overlay stack, opened from an on-page trigger.
const PANEL = '[data-slot="confirm-dialog-content"]';

async function openLive(
  page: Page,
  {
    viewport = { width: 1000, height: 800 },
    theme = "light",
    stateId = "live",
  }: {
    viewport?: { width: number; height: number };
    theme?: Theme;
    stateId?: string;
  } = {},
) {
  await page.setViewportSize(viewport);
  await openState(page, { slug: "confirm-dialog", stateId, theme, width: 840 });
  await reopen(page);
}

async function reopen(page: Page) {
  await page.getByRole("button", { name: "Delete npmjs" }).click();
  await expect(page.getByRole("alertdialog")).toBeVisible();
  await page.waitForFunction(
    (sel) => getComputedStyle(document.querySelector(sel)!).opacity === "1",
    PANEL,
  );
}

const panel = (page: Page) => page.locator(PANEL);
const confirm = (page: Page) =>
  panel(page).getByRole("button", { name: "Delete upstream" });
const cancel = (page: Page) =>
  panel(page).getByRole("button", { name: "Cancel" });
const field = (page: Page) => panel(page).getByRole("textbox");

async function metrics(page: Page) {
  return page.evaluate((sel) => {
    const p = document.querySelector(sel)!;
    const r = p.getBoundingClientRect();
    const cs = getComputedStyle(p);
    const f = getComputedStyle(
      document.querySelector('[data-slot="dialog-footer"]')!,
    );
    return {
      x: r.x,
      w: r.width,
      h: r.height,
      bottom: r.bottom,
      radiusTop: parseFloat(cs.borderTopLeftRadius),
      radiusBottom: parseFloat(cs.borderBottomLeftRadius),
      footerDirection: f.flexDirection,
    };
  }, PANEL);
}

const inViewport = (
  box: { x: number; y: number; width: number; height: number } | null,
  page: Page,
) => {
  const v = page.viewportSize()!;
  expect(box).not.toBeNull();
  expect(box!.y).toBeGreaterThanOrEqual(0);
  expect(box!.y + box!.height).toBeLessThanOrEqual(v.height + 0.5);
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(v.width + 0.5);
};

const colorOf = (page: Page, value: string) =>
  page.evaluate((v) => {
    const probe = document.createElement("div");
    probe.style.color = v;
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, value);

test.describe("confirm-dialog browser behavior", () => {
  test("P1 CFM-08 [viewport]: at 479 the panel is a sheet with the footer stacked, Cancel above confirm; at 480 it is centered and inline", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 479, height: 800 } });
    const sheet = await metrics(page);
    expect(sheet.w).toBe(479);
    expect(sheet.x).toBe(0);
    expect(sheet.bottom).toBe(800);
    expect(sheet.radiusTop).toBe(16);
    expect(sheet.radiusBottom).toBe(0);
    expect(sheet.footerDirection).toBe("column");
    const a = await cancel(page).boundingBox();
    const b = await confirm(page).boundingBox();
    expect(a!.y).toBeLessThan(b!.y);
    expect(a!.width).toBeCloseTo(b!.width, 0);

    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await page.setViewportSize({ width: 480, height: 800 });
    await reopen(page);
    const centered = await metrics(page);
    expect(centered.w).toBe(400);
    expect(centered.x).toBe(40);
    expect(centered.radiusTop).toBe(12);
    expect(centered.footerDirection).toBe("row");
  });

  test("P1 G-82 [viewport]: at 320x568 and 390x844 the virtual keyboard leaves the field and confirm in view; a long name never clips", async ({
    page,
  }) => {
    for (const [w, h] of [
      [320, 568],
      [390, 844],
    ] as const) {
      await openLive(page, {
        viewport: { width: w, height: h },
        stateId: "live-long",
      });
      const p = await page.evaluate((sel) => {
        const el = document.querySelector<HTMLElement>(sel)!;
        const name = el.querySelector<HTMLElement>(
          '[data-slot="confirm-dialog-name"]',
        )!;
        return {
          // The tooltip's visually hidden description is not content.
          overflowX:
            Math.max(
              ...[...el.querySelectorAll("*")]
                .filter((n) => !n.matches('[data-slot="tooltip-description"]'))
                .map((n) => n.getBoundingClientRect().right),
            ) - el.getBoundingClientRect().right,
          nameRight: name.getBoundingClientRect().right,
          panelRight: el.getBoundingClientRect().right,
          nameHeight: name.getBoundingClientRect().height,
          ellipsis: getComputedStyle(name).textOverflow,
        };
      }, PANEL);
      expect(p.overflowX).toBeLessThanOrEqual(0);
      expect(p.nameRight).toBeLessThanOrEqual(p.panelRight);
      expect(p.nameHeight).toBeGreaterThan(20);
      expect(p.ellipsis).toBe("clip");
      // The keyboard takes about half the height: the layout viewport shrinks.
      await page.setViewportSize({ width: w, height: Math.round(h / 2) });
      await field(page).focus();
      await page.keyboard.type("reg");
      inViewport(await field(page).boundingBox(), page);
      inViewport(await confirm(page).boundingBox(), page);
      await page.keyboard.press("Escape");
      await expect(page.getByRole("alertdialog")).toHaveCount(0);
    }
  });

  test("P2 CFM-01 [visual]: busy keeps the box; matching only changes the status line (the specimen's matched cell is 4px shorter, see HANDOFFS)", async ({
    page,
  }) => {
    await openLive(page, { stateId: "live-busy" });
    const unmatched = await panel(page).boundingBox();
    await field(page).fill("npmjs");
    const matched = await panel(page).boundingBox();
    expect(matched!.width).toBe(unmatched!.width);
    expect(unmatched!.height - matched!.height).toBe(4);
    const before = matched!;
    await confirm(page).click();
    await expect(panel(page)).toHaveAttribute("aria-busy", "true");
    await expect(confirm(page)).toHaveAttribute("data-loading", "");
    expect(await panel(page).boundingBox()).toEqual(before);
    await expect(cancel(page)).toBeEnabled();
    await cancel(page).click();
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
  });

  test("P2 CFM-09 [keyboard]: a scrim press never closes it, typed or not; Esc and Cancel do", async ({
    page,
  }) => {
    await openLive(page);
    await page.mouse.click(5, 5);
    await page.waitForTimeout(100);
    await expect(page.getByRole("alertdialog")).toBeVisible();
    await field(page).fill("np");
    await page.mouse.click(5, 5);
    await page.waitForTimeout(100);
    await expect(page.getByRole("alertdialog")).toBeVisible();
    await expect(field(page)).toHaveValue("np");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await reopen(page);
    await cancel(page).click();
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
  });

  test("P3 CFM-04 [visual]: the confirm is solid danger, the on-page trigger is outlined and unfilled, Cancel is secondary", async ({
    page,
  }) => {
    await openState(page, {
      slug: "confirm-dialog",
      stateId: "live",
      width: 840,
    });
    const trigger = page.getByRole("button", { name: "Delete npmjs" });
    const solid = await colorOf(page, "var(--danger-solid)");
    const page_ = await trigger.evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.backgroundColor, cs.borderTopColor, cs.color];
    });
    expect(page_[0]).not.toBe(solid);
    expect(page_[1]).toBe(await colorOf(page, "var(--verdict-block)"));
    expect(page_[2]).toBe(await colorOf(page, "var(--verdict-block)"));
    await reopen(page);
    await field(page).fill("npmjs");
    const c = await confirm(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.backgroundColor, cs.color];
    });
    expect(c[0]).toBe(solid);
    expect(c[1]).toBe(await colorOf(page, "var(--on-danger)"));
    const cancelBg = await cancel(page).evaluate(
      (el) => getComputedStyle(el).backgroundColor,
    );
    expect(cancelBg).not.toBe(solid);
  });

  test("P4 G-07 G-08 [visual]: forced colors keep a confirm border and the dashed unavailable edge; contrast more keeps the dashed edge", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openLive(page);
    const edge = () =>
      confirm(page).evaluate((el) => {
        const cs = getComputedStyle(el);
        return [cs.borderTopWidth, cs.borderTopStyle, cs.borderTopColor];
      });
    const off = await edge();
    expect(off.slice(0, 2)).toEqual(["1px", "dashed"]);
    await field(page).fill("npmjs");
    const on = await edge();
    expect(on.slice(0, 2)).toEqual(["1px", "solid"]);
    expect(on[2]).not.toBe("rgba(0, 0, 0, 0)");
    await page.keyboard.press("Escape");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await reopen(page);
    expect((await edge()).slice(0, 2)).toEqual(["1px", "dashed"]);
  });

  test("P5 G-32 [visual]: reduced motion has no transition on the panel and a mismatch runs no animation", async ({
    page,
  }) => {
    await openLive(page);
    expect(
      await panel(page).evaluate(
        (el) => getComputedStyle(el).transitionDuration,
      ),
    ).toBe("0s");
    await field(page).pressSequentially("npx");
    await page.waitForTimeout(50);
    const running = await page.evaluate(
      (sel) =>
        document
          .querySelector(sel)!
          .getAnimations({ subtree: true })
          .filter(
            (a) =>
              !(
                a as CSSAnimation & { effect: KeyframeEffect }
              ).effect.target!.closest('[data-slot="button-spinner"]'),
          ).length,
      PANEL,
    );
    expect(running).toBe(0);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.getByRole("button", { name: "Delete npmjs" }).click();
    const moving = await panel(page).evaluate(
      (el) => getComputedStyle(el).transitionDuration,
    );
    expect(parseFloat(moving)).toBeGreaterThan(0);
  });

  test("P6 CFM-03 [keyboard]: Cancel has the initial focus; real Tab order reaches the field and confirm; ring 2px, 3px with contrast more", async ({
    page,
  }) => {
    await openLive(page);
    await expect(cancel(page)).toBeFocused();
    const order: string[] = [];
    for (let i = 0; i < 5; i++) {
      order.push(
        await page.evaluate(() => {
          const a = document.activeElement!;
          return a.getAttribute("aria-label") ?? a.textContent ?? a.tagName;
        }),
      );
      await page.keyboard.press("Tab");
    }
    expect(order[0]).toBe("Cancel");
    expect(order).toContain("Delete upstream");
    expect(order).toContain("Close");
    expect(order[4]).toBe("Cancel");
    const ringOf = () =>
      page.evaluate(() => {
        const cs = getComputedStyle(document.activeElement!);
        return [cs.outlineWidth, cs.outlineStyle];
      });
    await cancel(page).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["2px", "solid"]);
    await confirm(page).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["2px", "solid"]);
    // The unavailable confirm's tooltip is open and takes the first Esc.
    await page.keyboard.press("Escape");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await page.emulateMedia({ contrast: "more" });
    await reopen(page);
    await cancel(page).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["3px", "solid"]);
  });

  test("P7 G-21 [viewport]: with a touch pointer the close, field, Cancel and confirm are at least 44px", async ({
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
      for (const target of [
        panel(page).getByRole("button", { name: "Close" }),
        panel(page).locator('[data-slot="text-input"]'),
        cancel(page),
        confirm(page),
      ]) {
        const box = await target.boundingBox();
        expect(box!.height).toBeGreaterThanOrEqual(44);
      }
      expect(
        (await panel(page)
          .getByRole("button", { name: "Close" })
          .boundingBox())!.width,
      ).toBeGreaterThanOrEqual(44);
    } finally {
      await context.close();
    }
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 CFM-08 [axe]: unmatched, matched and busy have no violations (${theme})`, async ({
      page,
    }) => {
      await openLive(page, { theme, stateId: "live-busy" });
      const scan = async () =>
        (await new AxeBuilder({ page }).include(PANEL).analyze()).violations;
      expect(await scan()).toEqual([]);
      await field(page).fill("npmjs");
      expect(await scan()).toEqual([]);
      await confirm(page).click();
      await expect(panel(page)).toHaveAttribute("data-loading", "");
      expect(await scan()).toEqual([]);
    });

    test(`P9 CFM-04 [contrast]: on-danger on danger-solid, the warning glyph, body text and the Cancel edge pass (${theme})`, async ({
      page,
    }) => {
      await openLive(page, { theme });
      const pairs = await page.evaluate((sel) => {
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
        const token = (name: string) => {
          const probe = document.createElement("div");
          probe.style.color = `var(${name})`;
          document.body.append(probe);
          const c = getComputedStyle(probe).color;
          probe.remove();
          return c;
        };
        const p = document.querySelector(sel)!;
        const raised = getComputedStyle(p).backgroundColor;
        return {
          onDanger: ratio(token("--on-danger"), token("--danger-solid")),
          glyph: ratio(token("--verdict-block"), raised),
          body: ratio(token("--fg-default"), raised),
          cancelEdge: ratio(token("--border-strong"), raised),
        };
      }, PANEL);
      expect(pairs.onDanger).toBeGreaterThanOrEqual(4.5);
      expect(pairs.glyph).toBeGreaterThanOrEqual(4.5);
      expect(pairs.body).toBeGreaterThanOrEqual(4.5);
      expect(pairs.cancelEdge).toBeGreaterThanOrEqual(3);
    });
  }
});
