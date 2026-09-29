import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("slider");

const SLUG = "slider";
const CONTROL = '[data-slot="slider-control"]';
const THUMB = '[data-slot="slider-thumb"]';
const TRACK = '[data-slot="slider-track"]';

const box = async (page: Page, sel: string) =>
  (await page.locator(sel).boundingBox())!;

// openState has no pointer option: same URL contract, waits for the harness flag.
async function openCoarse(page: Page, stateId: string) {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, pointer: "coarse", w: "840" }).toString()}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
}

async function rgbOf(page: Page, css: string) {
  return page.evaluate((c) => {
    const ctx = document.createElement("canvas").getContext("2d")!;
    ctx.fillStyle = "#000";
    ctx.fillStyle = c;
    ctx.fillRect(0, 0, 1, 1);
    return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3));
  }, css);
}
const lum = (rgb: number[]) => {
  const [r, g, b] = rgb.map((v) => {
    const s = (v ?? 0) / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};
const tokenColor = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.appendChild(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);

test.describe("slider browser behavior", () => {
  test("P1 SLD-05 [viewport]: thumb 16, track 6, hit area 24 (comfortable)", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    const t = await box(page, THUMB);
    expect([t.width, t.height]).toEqual([16, 16]);
    expect((await box(page, TRACK)).height).toBe(6);
    expect((await box(page, CONTROL)).height).toBe(24);
  });

  test("P1 SLD-05 [viewport]: thumb 14, track 4, hit area 24 (compact)", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "default",
      density: "compact",
    });
    const t = await box(page, THUMB);
    expect([t.width, t.height]).toEqual([14, 14]);
    expect((await box(page, TRACK)).height).toBe(4);
    expect((await box(page, CONTROL)).height).toBe(24);
  });

  test("P1 SLD-05 [viewport]: thumb 20, track 8, hit area 44 (coarse pointer)", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openCoarse(page, "default");
    const t = await box(page, THUMB);
    expect([t.width, t.height]).toEqual([20, 20]);
    expect((await box(page, TRACK)).height).toBe(8);
    expect((await box(page, CONTROL)).height).toBe(44);
    await ctx.close();
  });

  test("P1 SLD-05 G-83 [viewport]: the dragging thumb is 20 and the outer height does not change; no layout shift", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    await page.evaluate(() => {
      (window as unknown as { __cls: number }).__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries() as unknown as {
          value: number;
          hadRecentInput: boolean;
        }[]) {
          if (!e.hadRecentInput)
            (window as unknown as { __cls: number }).__cls += e.value;
        }
      }).observe({ type: "layout-shift", buffered: false });
    });
    const root = '[data-slot="slider"]';
    const before = await box(page, root);
    const t = await box(page, THUMB);
    await page.mouse.move(t.x + 8, t.y + 8);
    await page.mouse.down();
    await expect(page.locator(THUMB)).toHaveAttribute("data-dragging", "");
    const size = await box(page, THUMB);
    expect([size.width, size.height]).toEqual([20, 20]);
    const during = await box(page, root);
    expect([during.width, during.height]).toEqual([
      before.width,
      before.height,
    ]);
    await page.mouse.up();
    await expect(page.locator(THUMB)).not.toHaveAttribute("data-dragging", "");
    expect(
      await page.evaluate(() => (window as unknown as { __cls: number }).__cls),
    ).toBe(0);
  });

  for (const [w, direction] of [
    [391, "column"],
    [392, "row"],
  ] as const) {
    test(`P2 spec 11 [viewport]: vp ${w - 32} lays the value ${direction === "column" ? "above" : "beside"} the label`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "default", width: w });
      const dir = await page
        .locator('[data-slot="slider-value"]')
        .evaluate((el) => getComputedStyle(el.parentElement!).flexDirection);
      expect(dir).toBe(direction);
      const label = await box(page, '[data-slot="slider-label"]');
      const value = await box(page, '[data-slot="slider-value"]');
      if (direction === "column")
        expect(value.y).toBeGreaterThanOrEqual(label.y + label.height);
      else expect(value.x).toBeGreaterThan(label.x + label.width);
    });
  }

  test("P2 spec 11 [viewport]: the track fills a container under 320 and stops at 320 in a wide one", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default", width: 232 });
    expect((await box(page, TRACK)).width).toBe(200);
    await openState(page, { slug: SLUG, stateId: "default", width: 360 });
    expect((await box(page, TRACK)).width).toBe(320);
    await page.goto(
      `/?${new URLSearchParams({ c: SLUG, s: "default", w: "840", cw: "396" }).toString()}`,
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    expect((await box(page, TRACK)).width).toBe(320);
  });

  test("P4 SLD-04 [keyboard]: real keys and a pointer drag update the value text", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    const value = page.locator('[data-slot="slider-value"]');
    await expect(value).toHaveText("15 px");
    await page.keyboard.press("Tab");
    await expect(page.locator(THUMB)).toBeFocused();
    await page.keyboard.press("ArrowRight");
    await expect(value).toHaveText("16 px");
    await page.keyboard.press("ArrowDown");
    await expect(value).toHaveText("15 px");
    await page.keyboard.press("PageUp");
    await expect(value).toHaveText("18 px");
    await page.keyboard.press("Home");
    await expect(value).toHaveText("12 px");
    await page.keyboard.press("End");
    await expect(value).toHaveText("18 px");
    const track = await box(page, CONTROL);
    const y = track.y + track.height / 2;
    await page.mouse.move(track.x + track.width * 0.5, y);
    await page.mouse.down();
    await page.mouse.move(track.x + track.width * 0.05, y, { steps: 5 });
    await expect(value).toHaveText("12 px");
    await page.mouse.up();
    await page.mouse.click(track.x + track.width * 0.85, y);
    await expect(value).toHaveText("17 px");
  });

  test("P4 SLD-06 [keyboard]: the paired number input follows the slider and commit lands once on release", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "paired" });
    const input = page.getByRole("spinbutton", { name: "Exact size" });
    await page.getByRole("slider", { name: "Text size" }).focus();
    await page.keyboard.press("ArrowRight");
    await expect(input).toHaveValue("15");
    await input.fill("19");
    await expect(page.locator('[data-slot="slider-value"]')).toHaveText(
      "19 px",
    );
    const control = await box(page, CONTROL);
    const y = control.y + control.height / 2;
    await page.mouse.move(control.x + control.width * 0.5, y);
    await page.mouse.down();
    await page.mouse.move(control.x + control.width * 0.7, y, { steps: 4 });
    await expect(page.locator("output")).toHaveText("15");
    await page.mouse.up();
    await expect(page.locator("output")).toHaveText("18");
  });

  test("V6 CC-27 [keyboard]: an unavailable slider shows its reason on keyboard focus and keeps the value", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "unavailable" });
    await page.keyboard.press("Tab");
    await expect(page.locator(THUMB)).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveText(
      "Set by your Organization",
    );
    await page.keyboard.press("ArrowRight");
    await expect(page.locator('[data-slot="slider-value"]')).toHaveText(
      "15 px",
    );
    await expectNoAxeViolations(page);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P5 G-27 [keyboard]: keyboard focus draws a 2px brand outline around the control, unclipped (${theme})`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "focus-visible", theme });
      await page.keyboard.press("Tab");
      await expect(page.locator(THUMB)).toBeFocused();
      const ring = await page.locator(CONTROL).evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          style: cs.outlineStyle,
          width: cs.outlineWidth,
          offset: cs.outlineOffset,
          color: cs.outlineColor,
        };
      });
      expect(ring.style).toBe("solid");
      expect(ring.width).toBe("2px");
      expect(ring.color).toBe(await tokenColor(page, "--brand"));
      // Not clipped: no ancestor of the row clips its overflow, the track included.
      const clipped = await page.locator(CONTROL).evaluate((el) => {
        const out: string[] = [];
        for (
          let n: Element | null = el;
          n && !n.matches(".state");
          n = n.parentElement
        ) {
          const o = getComputedStyle(n);
          if (
            o.overflowX !== "visible" ||
            o.overflowY !== "visible" ||
            o.clipPath !== "none"
          ) {
            out.push(n.tagName + "." + n.className);
          }
        }
        return out;
      });
      expect(clipped).toEqual([]);
      // A pointer press focuses the thumb without the ring.
      await page.locator("body").click({ position: { x: 1, y: 1 } });
      await page.locator(THUMB).click();
      const after = await page
        .locator(CONTROL)
        .evaluate((el) => getComputedStyle(el).outlineStyle);
      expect(after).toBe("none");
    });

    test(`P8 [axe]: default, dragging and disabled have no violations (${theme})`, async ({
      page,
    }) => {
      for (const stateId of ["default", "dragging", "stepped", "paired"]) {
        await openState(page, { slug: SLUG, stateId, theme });
        await expectNoAxeViolations(page);
      }
      await openState(page, { slug: SLUG, stateId: "disabled", theme });
      await expectNoAxeViolations(page, ["color-contrast"]); // disabled is exempt (G-17)
    });

    test(`P7 SLD-05 [contrast]: the 5.3 pairs hold (${theme})`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "default", theme });
      const px = async (sel: string, prop: string) =>
        rgbOf(
          page,
          await page
            .locator(sel)
            .evaluate(
              (el, p) => getComputedStyle(el).getPropertyValue(p),
              prop,
            ),
        );
      const surface = await rgbOf(page, await tokenColor(page, "--bg-surface"));
      const subtle = await rgbOf(page, await tokenColor(page, "--bg-subtle"));
      const light = theme === "light";
      const pairs: [string, number[], number[], number][] = [
        [
          "track edge",
          await px(TRACK, "border-top-color"),
          surface,
          light ? 3.15 : 3.65,
        ],
        [
          "fill on track",
          await px('[data-slot="slider-range"]', "background-color"),
          subtle,
          light ? 5.05 : 7.75,
        ],
        [
          "thumb edge",
          await px(THUMB, "border-top-color"),
          surface,
          light ? 5.8 : 8.8,
        ],
        [
          "value",
          await px('[data-slot="slider-value"]', "color"),
          surface,
          light ? 17.9 : 15.1,
        ],
        [
          "end labels",
          await px('[data-slot="slider-min"]', "color"),
          surface,
          light ? 6.9 : 7.05,
        ],
      ];
      for (const [name, fg, bg, min] of pairs) {
        expect(ratio(fg, bg), `${name} ${theme}`).toBeGreaterThanOrEqual(min);
      }
    });
  }

  test("P6 G-32 [visual]: no easing on the thumb or the fill, with or without reduced motion", async ({
    page,
  }) => {
    for (const reducedMotion of ["no-preference", "reduce"] as const) {
      await page.emulateMedia({ reducedMotion });
      await openState(page, { slug: SLUG, stateId: "default" });
      for (const sel of [THUMB, '[data-slot="slider-range"]', CONTROL]) {
        const d = await page
          .locator(sel)
          .evaluate((el) => getComputedStyle(el).transitionDuration);
        expect(d, `${sel} ${reducedMotion}`).toBe("0s");
      }
      await page.keyboard.press("Tab");
      const before = (await box(page, THUMB)).x;
      await page.keyboard.press("ArrowRight");
      // The next frame already shows the final position (no transition to wait for).
      await page.evaluate(
        () => new Promise((r) => requestAnimationFrame(() => r(null))),
      );
      const after = (await box(page, THUMB)).x;
      expect(after).toBeGreaterThan(before);
      const settled = await page.evaluate(
        () =>
          new Promise<number>((r) =>
            requestAnimationFrame(() =>
              r(
                document
                  .querySelector('[data-slot="slider-thumb"]')!
                  .getBoundingClientRect().x,
              ),
            ),
          ),
      );
      expect(settled).toBe(after);
    }
  });

  test("P3 [visual]: forced colors keep the track edge, fill and thumb in system colors", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    await page.emulateMedia({ forcedColors: "active" });
    await page.waitForTimeout(100);
    const sys = (c: string) => rgbOf(page, c);
    const cs = (sel: string, prop: string) =>
      page
        .locator(sel)
        .evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);
    expect(
      await sys(await cs('[data-slot="slider-range"]', "background-color")),
    ).toEqual(await sys("Highlight"));
    expect(await sys(await cs(THUMB, "border-top-color"))).toEqual(
      await sys("ButtonBorder"),
    );
    expect(await sys(await cs(TRACK, "border-top-color"))).toEqual(
      await sys("ButtonBorder"),
    );
    expect(await cs(TRACK, "border-top-style")).toBe("solid");
    await page.evaluate(() =>
      (
        document.querySelector('[data-slot="slider-thumb"]') as HTMLElement
      ).focus(),
    );
    await page.keyboard.press("Tab");
    await page.keyboard.press("Shift+Tab");
    expect(await cs(CONTROL, "outline-style")).toBe("solid");
  });

  test("P5 [keyboard]: Tab reaches the thumb in one stop and leaves it", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    await page.keyboard.press("Tab");
    await expect(page.locator(THUMB)).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.locator(THUMB)).not.toBeFocused();
  });

  test("P9 G-87 [lint]: the thumb is not centred with a transform", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    const transform = await page
      .locator(THUMB)
      .evaluate((el) => [
        getComputedStyle(el).transform,
        getComputedStyle(el.parentElement!).transform,
      ]);
    expect(transform).toEqual(["none", "none"]);
  });
});
