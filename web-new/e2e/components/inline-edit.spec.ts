import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("inline-edit");

const SLUG = "inline-edit";
const pencil = (page: Page) =>
  page.getByRole("button", { name: "Edit tenant name" });
const cell = (page: Page) => page.locator('[data-probe="cell"]');

type Box = { x: number; y: number; width: number; height: number };
const box = (page: Page, selector: string) =>
  page.evaluate((s) => {
    const r = document.querySelector(s)!.getBoundingClientRect();
    return { x: r.x, y: r.y, width: r.width, height: r.height };
  }, selector) as Promise<Box>;

async function openRow(
  page: Page,
  stateId: "row-single" | "row-two-line",
  {
    width = 1280,
    cellWidth,
    density = "comfortable",
  }: {
    width?: number;
    cellWidth?: number;
    density?: "comfortable" | "compact";
  } = {},
) {
  // `cw` sets the harness cell to the stage content width so the row spans the vp.
  const params = new URLSearchParams({
    c: SLUG,
    s: stateId,
    theme: "light",
    w: String(width),
    density,
    pointer: "fine",
    cw: String(Math.max(width - 32, 100)),
  });
  await page.goto(`/?${params.toString()}`);
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  if (cellWidth !== undefined) {
    await cell(page).evaluate((el, w) => {
      (el as HTMLElement).style.width = `${w}px`;
    }, cellWidth);
  }
}

const snapshot = async (page: Page) => ({
  row: await box(page, '[data-probe="row"]'),
  after: await box(page, '[data-probe="after"]'),
  inner: await box(page, '[data-slot="inline-edit-inner"]'),
});

const tokenRgb = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);
const luminance = (rgb: string) => {
  const [r, g, b] = (rgb.match(/[\d.]+/g) ?? []).slice(0, 3).map((v) => {
    const c = Number(v) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a: string, b: string) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [
    number,
    number,
  ];
  return (hi + 0.05) / (lo + 0.05);
};

test.describe("inline-edit browser behavior", () => {
  for (const density of ["comfortable", "compact"] as const) {
    test(`P1 INE-02 [viewport][visual]: display and edit share height and left edge and nothing below moves in a single-line row, ${density}`, async ({
      page,
    }) => {
      await openRow(page, "row-single", { density });
      const before = await snapshot(page);
      const textLeft = (await box(page, '[data-slot="inline-edit-display"]')).x;
      await pencil(page).click();
      const after = await snapshot(page);
      const inputBox = await box(page, '[data-slot="text-input"]');
      expect(after.inner.height).toBe(before.inner.height);
      expect(after.row.height).toBe(before.row.height);
      expect(after.after.y).toBe(before.after.y);
      expect(inputBox.x).toBe(textLeft);
      expect(inputBox.height).toBe(before.inner.height);
    });
  }

  test("P1 INE-02 [viewport]: layout shift is 0 when the mode toggles in a single-line row at 1280 and at 360", async ({
    page,
  }) => {
    for (const width of [1280, 360]) {
      await page.addInitScript(() => {
        (window as unknown as { __cls: number }).__cls = 0;
        new PerformanceObserver((list) => {
          for (const e of list.getEntries() as unknown as { value: number }[])
            (window as unknown as { __cls: number }).__cls += e.value;
        }).observe({ type: "layout-shift", buffered: true });
      });
      await openRow(page, "row-single", { width });
      await page.evaluate(() => {
        (window as unknown as { __cls: number }).__cls = 0;
      });
      // A scripted click is not "recent input", so a shift would count.
      await pencil(page).evaluate((el) => (el as HTMLElement).click());
      await page.waitForTimeout(150);
      await page
        .getByRole("button", { name: "Cancel" })
        .evaluate((el) => (el as HTMLElement).click());
      await page.waitForTimeout(150);
      expect(
        await page.evaluate(
          () => (window as unknown as { __cls: number }).__cls,
        ),
        `width ${width}`,
      ).toBe(0);
    }
  });

  test("P2 INE §11 E-09 [viewport]: in a two-line row the input takes the full row under 720 (719 wraps, 720 does not) and only then does the content below shift", async ({
    page,
  }) => {
    // 719: Save and Cancel wrap under the full-width input.
    await openRow(page, "row-two-line", { cellWidth: 719 });
    const closed = await snapshot(page);
    await pencil(page).click();
    const input = await box(page, '[data-slot="text-input"]');
    const saveBox = await page
      .getByRole("button", { name: "Save" })
      .boundingBox();
    expect(input.width).toBe(719);
    expect(saveBox!.y).toBeGreaterThanOrEqual(input.y + input.height);
    const wrapped = await snapshot(page);
    expect(wrapped.after.y).toBeGreaterThan(closed.after.y);

    // 720: one line, zero shift.
    await openRow(page, "row-two-line", { cellWidth: 720 });
    const closed720 = await snapshot(page);
    await pencil(page).click();
    const input720 = await box(page, '[data-slot="text-input"]');
    const save720 = await page
      .getByRole("button", { name: "Save" })
      .boundingBox();
    expect(input720.width).toBeLessThanOrEqual(320);
    expect(save720!.y).toBeLessThan(input720.y + input720.height);
    const open720 = await snapshot(page);
    expect(open720.after.y).toBe(closed720.after.y);
    expect(open720.row.height).toBe(closed720.row.height);
  });

  test("P2 INE §11 E-09 [viewport]: a single-line row under 720 never wraps or shifts", async ({
    page,
  }) => {
    await openRow(page, "row-single", { cellWidth: 500 });
    const closed = await snapshot(page);
    await pencil(page).click();
    const input = await box(page, '[data-slot="text-input"]');
    const saveBox = await page
      .getByRole("button", { name: "Save" })
      .boundingBox();
    expect(input.width).toBeLessThanOrEqual(320);
    expect(saveBox!.y).toBeLessThan(input.y + input.height);
    expect((await snapshot(page)).after.y).toBe(closed.after.y);
  });

  test("P4 INE-01 [viewport]: on a touch device the pencil, Save and Cancel are 44px and 8px apart", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    const params = new URLSearchParams({
      c: SLUG,
      s: "row-single",
      theme: "light",
      w: "390",
      density: "comfortable",
      pointer: "coarse",
    });
    await page.goto(`/?${params.toString()}`);
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    const p = await pencil(page).boundingBox();
    expect(p!.width).toBeGreaterThanOrEqual(44);
    expect(p!.height).toBeGreaterThanOrEqual(44);
    await pencil(page).tap();
    const s = await page.getByRole("button", { name: "Save" }).boundingBox();
    const c = await page.getByRole("button", { name: "Cancel" }).boundingBox();
    expect(s!.width).toBe(44);
    expect(s!.height).toBe(44);
    expect(c!.width).toBe(44);
    expect(c!.height).toBe(44);
    expect(c!.x - (s!.x + s!.width)).toBe(8);
    await ctx.close();
  });

  test("INE-01 [viewport]: the pencil is 24px or more on a fine pointer, and visible without hover", async ({
    page,
  }) => {
    await openRow(page, "row-single");
    await page.mouse.move(0, 0);
    await expect(pencil(page)).toBeVisible();
    const p = await pencil(page).boundingBox();
    expect(p!.width).toBeGreaterThanOrEqual(24);
    expect(p!.height).toBeGreaterThanOrEqual(24);
    expect(
      await pencil(page).evaluate((el) => getComputedStyle(el).opacity),
    ).toBe("1");
  });

  test("focus: Tab reaches the pencil with a visible ring; Enter opens with the input ringed; Save returns the ring to the pencil", async ({
    page,
  }) => {
    await openRow(page, "row-single");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(pencil(page)).toBeFocused();
    const ring = (sel: string) =>
      page
        .locator(sel)
        .first()
        .evaluate((el) => {
          const c = getComputedStyle(el);
          return { w: c.outlineWidth, s: c.outlineStyle };
        });
    expect((await ring('button[aria-label="Edit tenant name"]')).s).toBe(
      "solid",
    );
    await page.keyboard.press("Enter");
    await expect(page.getByRole("textbox")).toBeFocused();
    const boxRing = await page
      .locator('[data-slot="text-input"]')
      .evaluate((el) => getComputedStyle(el).outlineStyle);
    expect(boxRing).toBe("solid");
    await page.keyboard.type("x");
    await page.keyboard.press("Enter");
    await expect(pencil(page)).toBeFocused();
    expect((await ring('button[aria-label="Edit tenant name"]')).s).toBe(
      "solid",
    );
  });

  test("G-41 [viewport]: a display value wider than its cell is end-truncated and the full value opens in a tooltip", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "long-value" });
    const text = page.locator('[data-slot="inline-edit-display"]');
    expect(await text.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(
      true,
    );
    expect(await text.evaluate((el) => getComputedStyle(el).textOverflow)).toBe(
      "ellipsis",
    );
    const cellBox = await box(page, '[data-probe="cell"]');
    const pencilBox = await pencil(page).boundingBox();
    expect(pencilBox!.x + pencilBox!.width).toBeLessThanOrEqual(
      cellBox.x + cellBox.width + 0.5,
    );
    await text.hover();
    await expect(page.getByRole("tooltip")).toHaveText(
      "platform-engineering-and-reliability-team",
    );
  });

  test("layering: the field adds no stacking context or z-index; tooltips leave through the overlay root", async ({
    page,
  }) => {
    await openRow(page, "row-single");
    const root = await page
      .locator('[data-slot="inline-edit"]')
      .evaluate((el) => {
        const c = getComputedStyle(el);
        return { z: c.zIndex, pos: c.position };
      });
    expect(root).toEqual({ z: "auto", pos: "static" });
    await pencil(page).hover();
    const tip = page.getByRole("tooltip");
    await expect(tip).toBeVisible();
    expect(
      await tip.evaluate((el) => !el.closest('[data-slot="inline-edit"]')),
    ).toBe(true);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P6 G-07 [visual]: contrast pairs in ${theme}`, async ({ page }) => {
      await openState(page, { slug: SLUG, stateId: "row-single", theme });
      const surface = await tokenRgb(page, "--bg-surface");
      const subtle = await tokenRgb(page, "--bg-subtle");
      const fg = await page
        .locator('[data-slot="inline-edit-display"]')
        .evaluate((el) => getComputedStyle(el).color);
      expect(fg).toBe(await tokenRgb(page, "--fg-default"));
      expect(contrast(fg, surface)).toBeGreaterThanOrEqual(4.5);
      const pen = await pencil(page).evaluate(
        (el) => getComputedStyle(el).color,
      );
      expect(pen).toBe(await tokenRgb(page, "--fg-muted"));
      expect(contrast(pen, surface)).toBeGreaterThanOrEqual(4.5);
      // Hover: cell on --bg-subtle with --fg-default, pencil --fg-default.
      await page.locator('[data-slot="inline-edit-cell"]').hover();
      const cellBg = await page
        .locator('[data-slot="inline-edit-cell"]')
        .evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(cellBg).toBe(subtle);
      const penHover = await pencil(page).evaluate(
        (el) => getComputedStyle(el).color,
      );
      expect(penHover).toBe(await tokenRgb(page, "--fg-default"));
      expect(contrast(penHover, subtle)).toBeGreaterThanOrEqual(4.5);
      // Edit edge: --border-strong on the surface reaches 3:1.
      const edge = await tokenRgb(page, "--border-strong");
      expect(contrast(edge, surface)).toBeGreaterThanOrEqual(3);
    });
  }

  test("P6 G-08 [visual]: forced colors keep the pencil and the edit controls outlined", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openRow(page, "row-single");
    const buttonText = await page.evaluate(() => {
      const probe = document.createElement("i");
      probe.style.color = "ButtonText";
      document.body.append(probe);
      const c = getComputedStyle(probe).color;
      probe.remove();
      return c;
    });
    const pencilBorder = await pencil(page).evaluate((el) => {
      const c = getComputedStyle(el);
      return {
        w: c.borderTopWidth,
        style: c.borderTopStyle,
        color: c.borderTopColor,
      };
    });
    expect(pencilBorder).toEqual({
      w: "1px",
      style: "solid",
      color: buttonText,
    });
    await pencil(page).click();
    for (const sel of [
      '[data-slot="text-input"]',
      'button[aria-label="Save"]',
      'button[aria-label="Cancel"]',
    ]) {
      const b = await page.locator(sel).evaluate((el) => {
        const c = getComputedStyle(el);
        return { w: c.borderTopWidth, style: c.borderTopStyle };
      });
      expect(b.w, sel).toBe("1px");
      expect(b.style, sel).not.toBe("none");
    }
  });

  test("P6 G-32 [visual]: the saving spinner slows to the reduced-motion token under reduced motion (LDG-10, the shared spinner's rule)", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: SLUG, stateId: "saving-live" });
    await page.waitForTimeout(500);
    const spin = () =>
      page
        .locator('button[aria-label="Save"] [data-slot="spinner"] svg')
        .first()
        .evaluate((el) => {
          const c = getComputedStyle(el);
          return { name: c.animationName, ms: parseFloat(c.animationDuration) };
        });
    const normal = await spin();
    expect(normal.name).not.toBe("none");
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.waitForTimeout(100);
    const reduced = await spin();
    expect(reduced.ms).toBeGreaterThan(normal.ms);
    // The field's own transitions are off too.
    const transition = await page
      .locator('button[aria-label="Save"]')
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(transition).toBe("0s");
  });
});
