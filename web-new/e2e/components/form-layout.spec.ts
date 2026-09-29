import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";

// The specimen draws one demo panel and no `.state` cell, so there is no reference to diff: every state is
// `visual: false` and the rows below prove the contract in the real browser (see the handoff notes).
const SLUG = "form-layout";
type Theme = "light" | "dark";

// The cell spans the whole stage content (the specimen grid gives this panel one full-width column).
async function open(
  page: Page,
  stateId: string,
  o: { theme?: Theme; width?: number; height?: number } = {},
) {
  const { theme = "light", width = 840, height } = o;
  const query: Record<string, string> = {
    c: SLUG,
    s: stateId,
    theme,
    w: String(width),
    cw: String(width - 32),
  };
  if (height !== undefined) query.h = String(height);
  await page.goto(`/?${new URLSearchParams(query)}`);
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

const box = async (page: Page, selector: string, nth = 0) => {
  const b = await page.locator(selector).nth(nth).boundingBox();
  if (!b) throw new Error(`no box for ${selector}`);
  return b;
};

const FOOTER = '[data-slot="form-layout-footer"]';

test.describe("form-layout geometry", () => {
  // P1 FRM-01: one column, at most 640, left aligned, at every width.
  for (const width of [320, 720, 1280, 1920, 2560]) {
    test(`P1 FRM-01 [viewport][visual]: a 12-field form is one column, at most 640 wide, left aligned at ${width}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: width + 64, height: 900 });
      await open(page, "twelve-fields", { width });
      const form = await box(page, '[data-slot="form-layout"]');
      const state = await box(page, ".harness .state");
      expect(form.width).toBeLessThanOrEqual(640);
      expect(form.width).toBeCloseTo(Math.min(640, state.width), 0);
      expect(form.x).toBeCloseTo(state.x, 0);
      const xs = await page
        .locator('[data-slot="form-layout"] [data-slot="field"]')
        .evaluateAll((els) =>
          els.map((e) => Math.round(e.getBoundingClientRect().x)),
        );
      expect(new Set(xs).size).toBe(1);
    });
  }

  // P2 FRM-02: the row is one column under 720 of vp content and two from 720, never more than 2.
  for (const [width, columns] of [
    [751, 1],
    [752, 2],
  ] as const) {
    test(`P2 FRM-02 [viewport]: vp content ${width - 32} gives ${columns} column(s)`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: width + 64, height: 900 });
      await open(page, "rows", { width });
      const tracks = await page
        .locator('[data-slot="form-layout-row"]')
        .evaluate(
          (el) => getComputedStyle(el).gridTemplateColumns.split(" ").length,
        );
      expect(tracks).toBe(columns);
      expect(
        await page.locator('[data-slot="form-layout-row"] > *').count(),
      ).toBeLessThanOrEqual(2);
    });
  }

  // P3 FRM-06, FRM-07: 16 between fields, 32 between sections, 12 legend to first field.
  for (const theme of ["light", "dark"] as const) {
    test(`P3 FRM-07 [visual]: field, section and legend spacing (${theme})`, async ({
      page,
    }) => {
      await open(page, "rows", { theme });
      const sections = page.locator('[data-slot="form-layout-section"]');
      const s1 = (await sections.nth(0).boundingBox())!;
      const s2 = (await sections.nth(1).boundingBox())!;
      expect(s2.y - (s1.y + s1.height)).toBe(32);
      const legend = (await sections.nth(1).locator("legend").boundingBox())!;
      const fields = sections.nth(1).locator('[data-slot="field"]');
      const f1 = (await fields.nth(0).boundingBox())!;
      const f2 = (await fields.nth(1).boundingBox())!;
      expect(f1.y - (legend.y + legend.height)).toBe(12);
      expect(f2.y - (f1.y + f1.height)).toBe(16);
    });

    test(`P3 FRM-06 [visual]: after a failed submit the summary sits above the first section (${theme})`, async ({
      page,
    }) => {
      await open(page, "add-upstream-errors", { theme });
      const summary = page.locator('[data-slot="form-layout-error-summary"]');
      await expect(summary).toBeVisible();
      await expect(summary).toContainText("3 fields need attention");
      expect(await summary.getByRole("link").count()).toBe(3);
      const s = (await summary.boundingBox())!;
      const header = await box(page, '[data-slot="form-layout-header"]');
      const first = await box(page, '[data-slot="form-layout-section"]');
      expect(s.y).toBeGreaterThanOrEqual(header.y + header.height);
      expect(s.y + s.height).toBeLessThanOrEqual(first.y);
      await page
        .locator(".harness .state")
        .screenshot({ path: `.visual/out/form-layout/errors.${theme}.png` });
    });
  }

  // P4 FRM-04: Cancel left of the primary, right aligned; under 360 stacked full width in DOM order.
  test("P4 FRM-04 [visual][keyboard]: footer is right aligned with Cancel before the primary", async ({
    page,
  }) => {
    await open(page, "add-upstream-pristine", { width: 840 });
    const form = await box(page, '[data-slot="form-layout"]');
    const cancel = await box(page, `${FOOTER} button`, 0);
    const primary = await box(page, `${FOOTER} button`, 1);
    expect(cancel.x + cancel.width).toBeLessThan(primary.x);
    expect(primary.x - (cancel.x + cancel.width)).toBe(8);
    expect(primary.x + primary.width).toBeCloseTo(form.x + form.width, 0);
    expect(cancel.y).toBe(primary.y);
  });

  for (const [width, stacked] of [
    [391, true],
    [392, false],
  ] as const) {
    test(`P4 FRM-04 [viewport]: vp content ${width - 32} ${stacked ? "stacks the footer full width" : "keeps one row"}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: width + 64, height: 900 });
      await open(page, "add-upstream-pristine", { width });
      const footer = await box(page, FOOTER);
      const cancel = await box(page, `${FOOTER} button`, 0);
      const primary = await box(page, `${FOOTER} button`, 1);
      if (stacked) {
        expect(cancel.width).toBeCloseTo(footer.width, 0);
        expect(primary.width).toBeCloseTo(footer.width, 0);
        expect(primary.y).toBeGreaterThan(cancel.y + cancel.height - 1);
      } else {
        expect(cancel.y).toBe(primary.y);
      }
    });
  }
});

test.describe("form-layout focus and submit", () => {
  // G-98, FRM-06: focus moves once to the first invalid control on a failed submit, not on blur.
  test("V5 G-98 [keyboard]: focus lands on the first invalid field and does not move again on blur or Tab", async ({
    page,
  }) => {
    await open(page, "add-upstream-focus");
    await expect(
      page.getByRole("textbox", { name: "Upstream URL" }),
    ).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.getByRole("textbox", { name: "Name" })).toBeFocused();
    await page.keyboard.type("npmjs");
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("combobox", { name: "Credential" }),
    ).toBeFocused();
    await page.keyboard.press("Shift+Tab");
    await expect(page.getByRole("textbox", { name: "Name" })).toBeFocused();
  });

  test("V6 FRM-06 [keyboard]: a summary link focuses its field and keeps the URL", async ({
    page,
  }) => {
    await open(page, "add-upstream-errors");
    const url = page.url();
    await page.getByRole("link", { name: "Name is required" }).click();
    await expect(page.getByRole("textbox", { name: "Name" })).toBeFocused();
    expect(page.url()).toBe(url);
  });

  test("FRM-11 [keyboard]: nothing is focused on mount of a page form", async ({
    page,
  }) => {
    await open(page, "add-upstream-pristine");
    expect(await page.evaluate(() => document.activeElement?.tagName)).toBe(
      "BODY",
    );
  });

  // P6 FRM-09: inside a dialog Enter in an input submits, Escape cancels.
  test("P6 FRM-09 [keyboard]: in a dialog Enter in an input submits, Enter in a textarea does not, Escape closes", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await open(page, "in-dialog");
    const trigger = page.getByRole("button", { name: "Invite member" });
    await trigger.click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await expect(
      dialog.getByRole("textbox", { name: "Email address" }),
    ).toBeFocused();
    await dialog.getByRole("textbox", { name: "Message" }).click();
    await page.keyboard.press("Enter");
    await expect(dialog).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(page.locator("[data-status]")).toHaveText("outcome open");
    await trigger.click();
    await dialog.getByRole("textbox", { name: "Email address" }).press("Enter");
    await expect(dialog).toHaveCount(0);
    await expect(page.locator("[data-status]")).toHaveText("outcome submitted");
  });

  test("V15 R-28 [keyboard]: Cancel on a dirty form shows the inline guard, Escape keeps editing", async ({
    page,
  }) => {
    await open(page, "dirty");
    await page.getByRole("textbox", { name: "Token name" }).fill("ci");
    await page.getByRole("button", { name: "Cancel" }).click();
    const guard = page.getByRole("group", { name: "Discard changes?" });
    await expect(guard).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(
      guard.getByRole("button", { name: "Keep editing" }),
    ).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(guard).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Cancel" })).toBeFocused();
    await expect(page.getByRole("textbox", { name: "Token name" })).toHaveValue(
      "ci",
    );
    await page.getByRole("button", { name: "Cancel" }).click();
    await page.getByRole("button", { name: "Discard changes" }).click();
    await expect(page.locator("[data-status]")).toHaveText("outcome cancelled");
  });
});

test.describe("form-layout sticky footer", () => {
  const scroller = '[data-slot="sticky-scope"]';

  // P5 FRM-12, G-80: pinned footer pads the safe area, stays reachable with the keyboard open.
  test("P5 FRM-12 [viewport]: the sticky footer pads the mocked safe inset and stays at the scroller bottom", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await open(page, "sticky-footer", { width: 390 });
    await page.evaluate(() =>
      document.documentElement.style.setProperty("--safe-b", "34px"),
    );
    const s = await box(page, scroller);
    const f = await box(page, FOOTER);
    expect(Math.abs(f.y + f.height - (s.y + s.height))).toBeLessThanOrEqual(1);
    expect(
      await page
        .locator(FOOTER)
        .evaluate((el) => getComputedStyle(el).paddingBottom),
    ).toBe("50px");
    expect(
      await page
        .locator(FOOTER)
        .evaluate((el) => getComputedStyle(el).position),
    ).toBe("sticky");
  });

  test("P5 FRM-12 [viewport]: with a 60 percent visual viewport (keyboard) the primary is reachable by scrolling", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      Object.defineProperty(window, "visualViewport", {
        configurable: true,
        value: {
          get height() {
            return window.innerHeight * 0.6;
          },
          addEventListener: () => undefined,
          removeEventListener: () => undefined,
        },
      });
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await open(page, "sticky-footer", { width: 390 });
    await page.getByRole("textbox", { name: "Setting 1", exact: true }).focus();
    const primary = page.getByRole("button", { name: "Save settings" });
    await primary.scrollIntoViewIfNeeded();
    await expect(primary).toBeVisible();
    const s = await box(page, scroller);
    const p = (await primary.boundingBox())!;
    expect(p.y).toBeGreaterThanOrEqual(s.y);
    expect(p.y + p.height).toBeLessThanOrEqual(s.y + s.height + 1);
  });

  // P7: short viewport, the footer returns to the flow on a page.
  test("P7 [viewport]: at a short height the footer is in the flow, not sticky", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 844, height: 390 });
    await open(page, "sticky-footer", { width: 844, height: 390 });
    expect(
      await page
        .locator(FOOTER)
        .evaluate((el) => getComputedStyle(el).position),
    ).toBe("static");
  });

  test("layering: a sticky footer sits on --z-sticky above the fields", async ({
    page,
  }) => {
    await open(page, "sticky-footer");
    const z = await page.evaluate((sel) => {
      const token = getComputedStyle(document.documentElement)
        .getPropertyValue("--z-sticky")
        .trim();
      const el = document.querySelector(sel)!;
      return { token, z: getComputedStyle(el).zIndex };
    }, FOOTER);
    expect(z.z).toBe(z.token);
  });
});

test.describe("form-layout environments", () => {
  test("forced colors: the footer divider stays a border and the summary keeps glyph and text", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "add-upstream-errors");
    const border = await page.locator(FOOTER).evaluate((el) => {
      const cs = getComputedStyle(el);
      return { w: cs.borderTopWidth, style: cs.borderTopStyle };
    });
    expect(border).toEqual({ w: "1px", style: "solid" });
    const summary = page.locator('[data-slot="form-layout-error-summary"]');
    await expect(summary.locator("svg")).toHaveCount(1);
    await expect(summary).toContainText("3 fields need attention");
  });

  test("reduced motion: the summary does not animate", async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "add-upstream-errors");
    const name = await page
      .locator('[data-slot="form-layout-error-summary"]')
      .evaluate((el) => getComputedStyle(el).animationName);
    expect(name).toBe("none");
  });

  test("coarse pointer G-85: footer buttons are at least 44 tall and 8px apart", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 900, height: 900 },
    });
    try {
      const page = await context.newPage();
      await open(page, "add-upstream-pristine");
      const a = await box(page, `${FOOTER} button`, 0);
      const b = await box(page, `${FOOTER} button`, 1);
      expect(a.height).toBeGreaterThanOrEqual(44);
      expect(b.height).toBeGreaterThanOrEqual(44);
      expect(b.x - (a.x + a.width)).toBe(8);
    } finally {
      await context.close();
    }
  });

  test("CLS G-83: typing, focusing and blurring shift nothing", async ({
    page,
  }) => {
    await open(page, "add-upstream-pristine");
    await page.evaluate(() => {
      const w = window as unknown as { __cls: number };
      w.__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries() as unknown as {
          value: number;
          hadRecentInput: boolean;
        }[])
          if (!e.hadRecentInput) w.__cls += e.value;
      }).observe({ type: "layout-shift", buffered: false });
    });
    const description = page.getByRole("textbox", { name: "Description" });
    await description.fill("ci upstream");
    await description.blur();
    await page.waitForTimeout(150);
    expect(
      await page.evaluate(() => (window as unknown as { __cls: number }).__cls),
    ).toBe(0);
  });

  test("busy: submitting sets aria-busy, fields stay readable and focusable", async ({
    page,
  }) => {
    await open(page, "submitting");
    const name = page.getByRole("textbox", { name: "Token name" });
    await page.getByRole("button", { name: "Create token" }).click();
    await expect(page.locator("form")).toHaveAttribute("aria-busy", "true");
    await expect(name).toHaveAttribute("aria-disabled", "true");
    await expect(name).toHaveValue("ci-token");
    await name.focus();
    await expect(name).toBeFocused();
  });
});

for (const theme of ["light", "dark"] as const) {
  // P8 FRM-03 [axe]: both themes; pristine, error, submitting, sectioned.
  for (const stateId of [
    "add-upstream-pristine",
    "add-upstream-errors",
    "submitting",
    "rows",
    "grouped",
    "guard-step",
  ]) {
    test(`P8 FRM-03 [axe]: ${stateId} has no violations (${theme})`, async ({
      page,
    }) => {
      await open(page, stateId, { theme });
      if (stateId === "submitting") {
        await page.getByRole("button", { name: "Create token" }).click();
      }
      const results = await new AxeBuilder({ page })
        .include(".harness .state")
        .analyze();
      expect(
        results.violations.map(
          (v) =>
            `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
        ),
      ).toEqual([]);
    });
  }

  // Contract 5.3 contrast pairs and P9 FRM-08.
  test(`P9 FRM-08 [contrast]: text pairs pass and a field edge passes on the surface (${theme})`, async ({
    page,
  }) => {
    await open(page, "add-upstream-errors", { theme });
    const r = await page.evaluate(() => {
      const probe = (value: string) => {
        const el = document.createElement("i");
        el.style.color = value;
        document.body.append(el);
        const c = getComputedStyle(el).color;
        el.remove();
        return c;
      };
      const rgb = (value: string) =>
        (value.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
      const lum = ([a, b, c]: number[]) => {
        const f = (x: number) => {
          const s = x / 255;
          return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
        };
        return 0.2126 * f(a!) + 0.7152 * f(b!) + 0.0722 * f(c!);
      };
      const ratio = (a: string, b: string) => {
        const [hi, lo] = [lum(rgb(a)), lum(rgb(b))].sort((x, y) => y - x);
        return (hi! + 0.05) / (lo! + 0.05);
      };
      const panel = document.querySelector(".harness .state > div")!;
      const surface = getComputedStyle(panel).backgroundColor;
      const legend = getComputedStyle(
        document.querySelector('[data-slot="form-layout-legend"]')!,
      ).color;
      const input = document.querySelector<HTMLInputElement>(
        '[data-slot="field"] input',
      )!;
      const edge = getComputedStyle(input).borderTopColor;
      const link = document.querySelector(
        '[data-slot="form-layout-error-summary"] a',
      )!;
      const alert = document.querySelector(
        '[data-slot="form-layout-error-summary"]',
      )!;
      return {
        legend: ratio(legend, surface),
        edgeSurface: ratio(edge, surface),
        edgeCanvas: ratio(edge, probe("var(--bg-canvas)")),
        edgeSubtle: ratio(edge, probe("var(--bg-subtle)")),
        edgeInset: ratio(edge, probe("var(--bg-inset)")),
        summary: ratio(
          getComputedStyle(link).color,
          getComputedStyle(alert).backgroundColor,
        ),
      };
    });
    expect(r.legend).toBeGreaterThanOrEqual(4.5);
    expect(r.summary).toBeGreaterThanOrEqual(4.5);
    expect(r.edgeSurface).toBeGreaterThanOrEqual(3);
    test.info().annotations.push({
      type: "contrast",
      description: JSON.stringify(r),
    });
  });
}
