import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Locator, type Page } from "@playwright/test";

import fs from "node:fs";
import path from "node:path";

import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import {
  COARSE_CONTEXT_OPTIONS,
  CONTEXT_OPTIONS,
  SCREENSHOT_OPTIONS,
} from "../support/chromium";
import { outPaths, readManifest, VISUAL_DIR } from "../support/manifest";
import {
  expectNoAxeViolations,
  knownCeiling,
  NOISE_FLOOR_PIXELS,
  openState,
  padToSize,
  PIXEL_THRESHOLD,
} from "../support/visual";

// The specimen draws one live demo and no `.state` cell: every state is `visual: false`. Rows below prove the
// contract in the real browser; the last block diffs the demo (`#c-settings-inheritance .x-sih`) with the
// `specimen` state. The specimen still draws the earlier Override flow and comparison table (see HANDOFFS).
const SLUG = "settings-inheritance";
type Theme = "light" | "dark";
const THEMES: Theme[] = ["light", "dark"];

async function open(
  page: Page,
  stateId: string,
  o: { theme?: Theme; width?: number; content?: number } = {},
) {
  const width = o.width ?? (o.content !== undefined ? o.content + 32 : 840);
  await page.setViewportSize({ width: width + 64, height: 1200 });
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, theme: o.theme ?? "light", w: String(width), cw: String(width - 32) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

const row = (page: Page, id: string) => page.locator(`[data-setting="${id}"]`);
const box = async (loc: Locator) => {
  const b = await loc.first().boundingBox();
  if (!b) throw new Error("no box");
  return b;
};
const style = (loc: Locator, prop: string) =>
  loc
    .first()
    .evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);
const rgb = (s: string) => (s.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
const lum = ([r, g, b]: number[]) => {
  const f = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};
const noHScroll = (p: Page) =>
  p.evaluate(
    () =>
      document.documentElement.scrollWidth <=
      document.documentElement.clientWidth,
  );

test.describe("settings-inheritance layout", () => {
  // P1 SIH-09 [viewport]
  for (const content of [479, 480, 719, 720, 959, 960]) {
    test(`P1 SIH-09 [viewport]: at ${content} of content the row is ${content >= 720 ? "two columns" : "stacked"} and nothing overflows`, async ({
      page,
    }) => {
      await open(page, "tenant-page", { content });
      const el = row(page, "retention");
      const label = await box(el.locator('[data-slot="settings-row-text"]'));
      const controls = await box(
        el.locator('[data-slot="settings-row-controls"]'),
      );
      if (content >= 720) {
        expect(controls.x).toBeGreaterThanOrEqual(label.x + label.width);
      } else {
        expect(controls.y).toBeGreaterThanOrEqual(label.y + label.height - 1);
      }
      expect(await noHScroll(page)).toBe(true);
      const r = await el.evaluate((n) => ({
        s: n.scrollWidth,
        c: n.clientWidth,
      }));
      expect(r.s).toBeLessThanOrEqual(r.c);
    });
  }

  test("P2 SIH-09 [viewport]: at 390x844 the below-minimum warning wraps inside its row (G-78)", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(
      `/?${new URLSearchParams({ c: SLUG, s: "below-minimum", theme: "light", w: "390", cw: "358" })}`,
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    // The harness stage adds a 1px border each side; nothing of the page itself is wider than the 390 stage.
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBeLessThanOrEqual(392);
    const warning = row(page, "min-age").locator(
      '[data-slot="settings-inheritance-ignored"]',
    );
    const b = await box(warning);
    expect(b.x + b.width).toBeLessThanOrEqual(390);
  });

  test("P1 SIH-09 [viewport]: the action bar stacks under 480 and the primary stays reachable", async ({
    page,
  }) => {
    await open(page, "tenant-page", { content: 400 });
    await row(page, "min-age").getByRole("textbox").fill("14");
    const discard = await box(page.getByRole("button", { name: "Discard" }));
    const save = await box(page.getByRole("button", { name: "Save changes" }));
    expect(save.y).not.toBe(discard.y);
    expect(save.x + save.width).toBeLessThanOrEqual(400 + 32);
  });
});

test.describe("settings-inheritance states", () => {
  for (const theme of THEMES) {
    // P3 G-83: the way back is a line under the organization's minimum, so only the row's height changes; the label
    // and the control stay where they were.
    test(`P3 G-83 [visual][${theme}]: the label and control keep their place between following and stricter`, async ({
      page,
    }) => {
      await open(page, "tenant-page", { theme });
      const el = row(page, "retention");
      const label = () => box(el.locator('[data-slot="settings-row-label"]'));
      const control = () => box(el.getByRole("textbox"));
      const [labelBefore, controlBefore] = [await label(), await control()];
      await el
        .getByRole("button", { name: "Use organization minimum" })
        .click();
      await expect(el).toHaveAttribute("data-standing", "follows");
      const [labelAfter, controlAfter] = [await label(), await control()];
      expect(labelAfter.y).toBeCloseTo(labelBefore.y, 0);
      expect(controlAfter.x).toBeCloseTo(controlBefore.x, 0);
      expect(controlAfter.y).toBeCloseTo(controlBefore.y, 0);
      await page.screenshot({
        path: path.join(VISUAL_DIR, "out", SLUG, `p3-${theme}.png`),
      });
    });

    test(`P3 [visual][${theme}]: editing in place shows the row's unsaved mark and the sticky action bar; save error keeps edits`, async ({
      page,
    }) => {
      await open(page, "save-error", { theme });
      const el = row(page, "min-age");
      await expect(el.getByRole("textbox")).toHaveValue("7");
      await el.getByRole("textbox").fill("14");
      await expect(
        el.locator('[data-slot="settings-row-dirty"]'),
      ).toBeVisible();
      const bar = page.locator('[data-slot="form-layout-footer"]');
      await expect(bar).toBeVisible();
      await page.getByRole("button", { name: "Save changes" }).click();
      await expect(
        page.getByText("The settings could not be saved. Try again."),
      ).toBeVisible();
      await expect(el.getByRole("textbox")).toHaveValue("14");
    });

    test(`P8 [axe][${theme}]: zero violations in every state`, async ({
      page,
    }) => {
      for (const s of [
        "tenant-page",
        "below-minimum",
        "organization-page",
        "no-permission",
      ]) {
        await open(page, s, { theme });
        await expectNoAxeViolations(page);
      }
      await open(page, "save-error", { theme });
      await row(page, "min-age").getByRole("textbox").fill("14");
      await page.getByRole("button", { name: "Save changes" }).click();
      await page.getByText("The settings could not be saved").waitFor();
      await expectNoAxeViolations(page);
      const scan = await new AxeBuilder({ page }).analyze();
      expect(scan.violations.filter((v) => v.id === "color-contrast")).toEqual(
        [],
      );
    });

    // P9 the pairs of contract 5.3 as built (settings-row draws the overridden chip subtle, see HANDOFFS).
    test(`P9 [contrast][${theme}]: chips, the organization minimum and the below-minimum warning reach 4.5`, async ({
      page,
    }) => {
      await open(page, "below-minimum", { theme });
      const pairs: [Locator, Locator | null][] = [
        [
          row(page, "min-age").locator('[data-slot="chip"]'),
          row(page, "min-age").locator('[data-slot="chip"]'),
        ],
        [
          row(page, "retention").locator('[data-slot="chip"]'),
          row(page, "retention").locator('[data-slot="chip"]'),
        ],
        [
          row(page, "ecosystems").locator('[data-slot="chip"]').last(),
          row(page, "ecosystems").locator('[data-slot="chip"]').last(),
        ],
      ];
      for (const [fg, bg] of pairs) {
        const f = rgb(await style(fg, "color"));
        const b = rgb(await style(bg!, "background-color"));
        const bgc = (await style(bg!, "background-color")).includes(
          "0, 0, 0, 0",
        )
          ? rgb(await style(row(page, "min-age"), "background-color"))
          : b;
        expect(ratio(f, bgc)).toBeGreaterThanOrEqual(4.5);
      }
      const panel = rgb(
        await style(
          page.locator('[data-slot="settings-inheritance-group"]').first(),
          "background-color",
        ),
      );
      for (const slot of [
        "settings-inheritance-org-value",
        "settings-inheritance-ignored",
      ]) {
        const text = row(page, "min-age").locator(`[data-slot="${slot}"]`);
        expect(
          ratio(rgb(await style(text, "color")), panel),
        ).toBeGreaterThanOrEqual(4.5);
      }
    });
  }

  test("P4 G-07 G-08 [visual]: forced colors and more contrast keep the glyphs and the words", async ({
    page,
  }) => {
    for (const emulate of [
      { forcedColors: "active" as const },
      { contrast: "more" as const },
    ]) {
      await page.emulateMedia(emulate);
      await open(page, "below-minimum");
      for (const [id, word] of [
        ["min-age", "Below organization minimum"],
        ["retention", "Stricter here"],
        ["ecosystems", "Set by organization"],
      ] as const) {
        const chip = row(page, id).locator('[data-slot="chip"]').last();
        await expect(chip).toContainText(word);
        expect(await chip.locator("svg").count()).toBe(1);
      }
      const warning = row(page, "min-age").locator(
        '[data-slot="settings-inheritance-ignored"]',
      );
      await expect(warning).toContainText("is ignored");
      expect(await warning.locator("svg").count()).toBe(1);
    }
  });

  test("P5 G-32 [visual]: with reduced motion the action bar appears with no transition", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "tenant-page");
    await row(page, "min-age").getByRole("textbox").fill("14");
    const bar = page.locator('[data-slot="form-layout-footer"]');
    await expect(bar).toBeVisible();
    const t = await style(bar, "transition-duration");
    expect(t.split(",").every((d) => parseFloat(d) === 0)).toBe(true);
    expect(await style(bar, "animation-name")).toBe("none");
  });

  test("P6 G-27 [keyboard]: real Tab order reaches the control then Use organization minimum with a visible ring", async ({
    page,
  }) => {
    await open(page, "tenant-page");
    const target = row(page, "retention").getByRole("button", {
      name: "Use organization minimum",
    });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press("Tab");
      if (await target.evaluate((el) => el === document.activeElement)) break;
    }
    await expect(target).toBeFocused();
    const outline = await style(target, "outline-style");
    const shadow = await style(target, "box-shadow");
    expect(outline !== "none" || shadow !== "none").toBe(true);
  });

  test("P7 G-21 [viewport]: with a coarse pointer Use organization minimum is at least 44px tall", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 390, height: 844 },
    });
    const page = await context.newPage();
    try {
      await openState(page, { slug: SLUG, stateId: "tenant-page", width: 390 });
      const reset = await box(
        row(page, "retention").getByRole("button", {
          name: "Use organization minimum",
        }),
      );
      expect(reset.height).toBeGreaterThanOrEqual(44);
    } finally {
      await context.close();
    }
  });
});

test.describe("settings-inheritance flows", () => {
  test("P11 [unit]: edit Storage limit in place, Save, Use organization minimum with no dialog, Undo", async ({
    page,
  }) => {
    await open(page, "tenant-page");
    const el = row(page, "storage");
    const input = el.getByRole("textbox");
    await expect(input).toHaveValue("500");
    await expect(el.getByText("Organization minimum: 500 GB")).toBeVisible();
    await input.fill("300");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(el.getByText("Stricter here", { exact: true })).toBeVisible();
    await el.getByRole("button", { name: "Use organization minimum" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(
      page
        .locator('[data-slot="toast-message"]')
        .filter({ hasText: "Storage limit now uses the organization minimum" }),
    ).toBeVisible();
    await expect(el.getByRole("textbox")).toBeFocused();
    await page.getByRole("button", { name: "Undo" }).click();
    await expect(el.getByText("Stricter here", { exact: true })).toBeVisible();
    await expect(el.getByRole("textbox")).toHaveValue("300");
  });

  test("P12 [keyboard]: a dirty page and a blocked navigation show the guard with Keep editing focused, one dialog only", async ({
    page,
  }) => {
    await open(page, "guard");
    await row(page, "min-age").getByRole("textbox").fill("14");
    await page.getByRole("button", { name: "Leave page" }).click();
    const guard = page.getByRole("group", { name: "Discard changes?" });
    await expect(guard).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Keep editing" }),
    ).toBeFocused();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(guard).toHaveCount(0);
    await page.getByRole("button", { name: "Leave page" }).click();
    await guard.getByRole("button", { name: "Discard changes" }).click();
    await expect(page.getByText("Left the page")).toBeVisible();
  });
});

// ---------------------------------------------------------------------------------------------------------
// Pixel comparison with the specimen demo (`#c-settings-inheritance .x-sih`), same approach as form-layout.
const SPECIMEN = path.join(VISUAL_DIR, "ds", "dist", "component-spec.html");
const FONTS = [
  ["geist", ["400", "500", "600"]],
  ["geist-mono", ["400", "500"]],
] as const;
const fontCss = () =>
  FONTS.flatMap(([pkg, weights]) =>
    weights.map((w) =>
      fs
        .readFileSync(
          path.resolve("node_modules", "@fontsource", pkg, `${w}.css`),
          "utf8",
        )
        .replaceAll("url(./files/", `url(/__fonts__/${pkg}/files/`),
    ),
  ).join("\n");

const SETUP_CSS = `
.hero,.ctl,.layout{display:none!important}
#ref-root{margin:0;padding:0;width:max-content}
#ref-root .cmp{padding:0!important;border:0!important;gap:0!important}
#ref-root .cmp-h,#ref-root .viol,#ref-root .top-rules{display:none!important}
#ref-root .stage-wrap{max-width:none!important;flex:none}
.x-cef-bar,[data-sih-toast]{display:none!important}
`;

async function openSpecimen(page: Page, width: number, theme: string) {
  await page.route("http://spec.local/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/component-spec.html")
      return route.fulfill({
        path: SPECIMEN,
        contentType: "text/html; charset=utf-8",
      });
    const m = /^\/__fonts__\/([^/]+)\/files\/([^/]+)$/.exec(url.pathname);
    if (m?.[1] && m[2])
      return route.fulfill({
        path: path.resolve("node_modules", "@fontsource", m[1], "files", m[2]),
        contentType: "font/woff2",
      });
    return route.abort();
  });
  await page.route(/fonts\.(googleapis|gstatic)\.com/, (r) => r.abort());
  await page.addInitScript(
    ({ w }) =>
      localStorage.setItem(
        "kurra-spec",
        JSON.stringify({
          theme: "light",
          contrast: "normal",
          density: "comfortable",
          vp: "custom",
          w,
          h: 800,
          viol: false,
        }),
      ),
    { w: width },
  );
  await page.goto("http://spec.local/component-spec.html");
  await page.addStyleTag({ content: fontCss() });
  await page.evaluate(
    ({ css, w, t }) => {
      const st = document.createElement("style");
      st.textContent = css;
      document.head.appendChild(st);
      const root = document.createElement("div");
      root.id = "ref-root";
      document.body.appendChild(root);
      const art = document.getElementById("c-settings-inheritance")!;
      root.appendChild(art);
      art
        .querySelectorAll<HTMLElement>(".stage-wrap")
        .forEach((wrap) => (wrap.style.width = `${w + 2}px`));
      window.dispatchEvent(new Event("resize"));
      document.documentElement.setAttribute("data-theme", t);
      document.body.setAttribute("data-density", "comfortable");
    },
    { css: SETUP_CSS, w: width, t: theme },
  );
  await page.evaluate(async () => {
    await document.fonts.ready;
    await new Promise<void>((r) =>
      requestAnimationFrame(() => requestAnimationFrame(() => r())),
    );
  });
}

const PAIRS = [
  {
    id: "specimen",
    compare: false,
    selector:
      ".x-sih-row, .x-sih-val, .x-sih-chip, .x-composite-panel, .x-composite-bar",
    reason:
      "specimen hand-draws the row (240px label column, chips after the control, 96px inputs, spans for values), its own panel header (font t-sub, 12px padding) and toggle; the real settings-row, panel, number-input, switch and chip are taller and place the chip beside the label",
  },
];
const known = (id: string) => {
  const d = readManifest()[SLUG]?.find((st) => st.id === id)?.knownSpecDefect;
  if (!d) throw new Error(`${SLUG}/${id} has no knownSpecDefect`);
  return d;
};

for (const pair of PAIRS) {
  for (const theme of THEMES) {
    for (const width of [360, 840, 1280]) {
      test(`specimen demo pixel match ${pair.id} [${theme}, ${width}px]`, async ({
        browser,
      }) => {
        test.setTimeout(120_000);
        const ctx = await browser.newContext({
          ...CONTEXT_OPTIONS,
          viewport: { width: 1600, height: 1400 },
        });
        const spec = await ctx.newPage();
        await openSpecimen(spec, width, theme);
        const demo = spec.locator("#c-settings-inheritance .x-sih").first();
        await demo.scrollIntoViewIfNeeded();
        const b = (await demo.boundingBox())!;
        const cw =
          Math.abs(b.width - Math.round(b.width)) < 0.02
            ? Math.round(b.width)
            : Number(b.width.toFixed(3));
        const refBuf = await demo.screenshot(SCREENSHOT_OPTIONS);
        const ours = await ctx.newPage();
        await ours.setViewportSize({ width: width + 64, height: 1800 });
        await ours.goto(
          `/?${new URLSearchParams({ c: SLUG, s: pair.id, theme, w: String(width), density: "comfortable", pointer: "fine", cw: String(cw) })}`,
        );
        await ours.waitForFunction(() => window.__KURRA_READY__ === true);
        await ours.evaluate(() => document.fonts.ready);
        const actBuf = await ours
          .locator(".harness .state > :not(.lbl)")
          .first()
          .screenshot(SCREENSHOT_OPTIONS);
        const out = outPaths(SLUG, pair.id, theme, width);
        fs.mkdirSync(path.dirname(out.actual), { recursive: true });
        fs.writeFileSync(out.actual, actBuf);
        fs.writeFileSync(out.reference, refBuf);
        const r0 = PNG.sync.read(refBuf);
        const a0 = PNG.sync.read(actBuf);
        const W = Math.max(r0.width, a0.width);
        const H = Math.max(r0.height, a0.height);
        const ref = padToSize(r0, W, H);
        const act = padToSize(a0, W, H);
        const diff = new PNG({ width: W, height: H });
        const n = pixelmatch(ref.data, act.data, diff.data, W, H, {
          threshold: PIXEL_THRESHOLD,
          includeAA: true,
        });
        fs.writeFileSync(out.diff, PNG.sync.write(diff));
        const ceiling = knownCeiling(known(pair.id), theme, width);
        fs.writeFileSync(
          out.json,
          JSON.stringify(
            {
              diffPixels: n,
              ceiling,
              sizeSpec: [r0.width, r0.height],
              sizeActual: [a0.width, a0.height],
              reason: pair.reason,
              specSelector: pair.selector,
            },
            null,
            2,
          ),
        );
        console.log(
          `known spec defect ${SLUG}/${pair.id} ${theme} ${width}: ${n} px (ceiling ${ceiling}), spec ${r0.width}x${r0.height} vs ${a0.width}x${a0.height}`,
        );
        await ctx.close();
        expect(r0.width).toBe(a0.width);
        expect(n <= NOISE_FLOOR_PIXELS || n <= ceiling).toBe(true);
      });
    }
  }
}
