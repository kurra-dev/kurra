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
  knownCeiling,
  NOISE_FLOOR_PIXELS,
  padToSize,
  PIXEL_THRESHOLD,
  visualSuite,
} from "../support/visual";

const SLUG = "toolbar";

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
const css = (loc: Locator, prop: string) =>
  loc.evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);
type Theme = "light" | "dark";

visualSuite(SLUG);

// ---------------------------------------------------------------------------------------------------------
// Per-frame pixel comparison. The specimen's single `.state` clips the wide frames (its own overflow scroll), so each
// `.x-page-frame` is screenshotted from the built specimen page at a stage wide enough to show it whole and diffed
// with the harness frame of the same width (same approach as form-layout and wizard).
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
`;

async function openSpecimen(page: Page, width: number, theme: Theme) {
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
      const art = document.getElementById("c-toolbar")!;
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

const FRAMES = [340, 600, 840, 1080, 1320] as const;
const STAGE = 1400;

test.describe("toolbar specimen frames", () => {
  for (const theme of ["light", "dark"] as const) {
    for (const [index, frame] of FRAMES.entries()) {
      test(`frame ${frame} pixel match [${theme}]`, async ({ browser }) => {
        test.setTimeout(120_000);
        const ctx = await browser.newContext({
          ...CONTEXT_OPTIONS,
          viewport: { width: 1600, height: 1000 },
        });
        const spec = await ctx.newPage();
        await openSpecimen(spec, STAGE, theme);
        const node = spec.locator("#c-toolbar .x-page-frame").nth(index);
        await node.scrollIntoViewIfNeeded();
        const refBuf = await node.screenshot(SCREENSHOT_OPTIONS);

        const ours = await ctx.newPage();
        await ours.setViewportSize({ width: STAGE + 64, height: 1400 });
        await ours.goto(
          `/?${new URLSearchParams({ c: SLUG, s: "reflow", theme, w: String(STAGE), density: "comfortable", pointer: "fine", cw: String(STAGE - 32) })}`,
        );
        await ours.waitForFunction(() => window.__KURRA_READY__ === true);
        await ours.evaluate(() => document.fonts.ready);
        if (process.env.DIAG)
          await ours.addStyleTag({
            content:
              '[data-slot="toolbar-view"]{width:62px;overflow:hidden;flex:none}',
          });
        const target = ours.locator('[data-fixture="frame"]').nth(index);
        // Glyph interiors only (the specimen sprite is a stand-in for lucide): the sanctioned `svg.lucide` mask.
        const masks = await target.evaluate((root) => {
          const b = root.getBoundingClientRect();
          return [
            ...root.querySelectorAll(":not(.invisible) > svg.lucide"),
          ].map((el) => {
            const r = el.getBoundingClientRect();
            return {
              x: r.left - b.left,
              y: r.top - b.top,
              w: r.width,
              h: r.height,
            };
          });
        });
        const actBuf = await target.screenshot(SCREENSHOT_OPTIONS);

        const id = `frame-${frame}`;
        const out = outPaths(SLUG, id, theme, STAGE);
        fs.mkdirSync(path.dirname(out.actual), { recursive: true });
        fs.writeFileSync(out.actual, actBuf);
        fs.writeFileSync(out.reference, refBuf);
        const r0 = PNG.sync.read(refBuf);
        const a0 = PNG.sync.read(actBuf);
        const W = Math.max(r0.width, a0.width);
        const H = Math.max(r0.height, a0.height);
        const ref = padToSize(r0, W, H);
        const act = padToSize(a0, W, H);
        for (const img of [ref, act])
          for (const m of masks)
            for (
              let y = Math.max(0, Math.floor(m.y));
              y < Math.min(H, Math.ceil(m.y + m.h));
              y++
            )
              for (
                let x = Math.max(0, Math.floor(m.x));
                x < Math.min(W, Math.ceil(m.x + m.w));
                x++
              )
                img.data.set([255, 0, 255, 255], (y * W + x) * 4);
        const diff = new PNG({ width: W, height: H });
        const n = pixelmatch(ref.data, act.data, diff.data, W, H, {
          threshold: PIXEL_THRESHOLD,
          includeAA: true,
        });
        fs.writeFileSync(out.diff, PNG.sync.write(diff));
        const known = readManifest()[SLUG]?.find(
          (s) => s.id === "reflow",
        )?.knownSpecDefect;
        const ceiling = known ? knownCeiling(known, theme, frame) : 0;
        fs.writeFileSync(
          out.json,
          JSON.stringify(
            {
              diffPixels: n,
              ceiling,
              sizeSpec: [r0.width, r0.height],
              sizeActual: [a0.width, a0.height],
            },
            null,
            2,
          ),
        );
        console.log(
          `frame ${frame} ${theme}: ${n} px differ (ceiling ${ceiling}), spec ${r0.width}x${r0.height} vs ${a0.width}x${a0.height}`,
        );
        await ctx.close();
        expect([r0.width, r0.height]).toEqual([a0.width, a0.height]);
        expect(n <= NOISE_FLOOR_PIXELS || n <= ceiling).toBe(true);
      });
    }
  }
});

// ---------------------------------------------------------------------------------------------------------
// Browser behavior: the tiers, the search minimum, the hint, targets, focus, forced colors, layering.
// The harness page is not an app page: landmark and heading rules are proved by the app shell.
const PAGE_RULES = ["region", "landmark-one-main", "page-has-heading-one"];
const SEL = {
  root: '[data-slot="toolbar"]',
  filter: '[data-slot="toolbar-filter"]',
  filters: '[data-slot="toolbar-filters-button"] button',
  sort: '[data-slot="toolbar-sort"]',
  action: '[data-slot="toolbar-action"]',
  more: '[data-slot="toolbar-more"] button',
  view: '[data-slot="toolbar-view"]',
  search: '[data-slot="toolbar-search"]',
  input: '[data-slot="toolbar-search"] input',
  applied: '[data-slot="toolbar-applied"]',
} as const;

async function live(
  page: Page,
  o: {
    state?: string;
    width: number;
    theme?: Theme;
    density?: string;
    pointer?: "fine" | "coarse";
    stage?: number;
  },
) {
  const { state = "live", width, theme = "light", density, pointer } = o;
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: state, theme, w: String(o.stage ?? 1500), density: density ?? "comfortable", pointer: pointer ?? "fine" })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await frame(page, width);
}

async function frame(page: Page, width: number) {
  await page.evaluate((w) => {
    const el = document.querySelector<HTMLElement>('[data-fixture="live"]');
    if (el) el.style.width = `${w}px`;
  }, width);
  await page.evaluate(
    () =>
      new Promise<void>((r) =>
        requestAnimationFrame(() => requestAnimationFrame(() => r())),
      ),
  );
}

const count = (page: Page, sel: string) => page.locator(sel).count();
const box = async (loc: Locator) => (await loc.boundingBox())!;

type Tier = {
  filters: number;
  filtersButton: boolean;
  sort: boolean;
  action: boolean;
  more: boolean;
  rows: 1 | 2;
};
const TIER_AT: [number, Tier][] = [
  [
    479,
    {
      filters: 0,
      filtersButton: true,
      sort: false,
      action: false,
      more: true,
      rows: 2,
    },
  ],
  [
    480,
    {
      filters: 0,
      filtersButton: true,
      sort: false,
      action: false,
      more: true,
      rows: 1,
    },
  ],
  [
    719,
    {
      filters: 0,
      filtersButton: true,
      sort: false,
      action: false,
      more: true,
      rows: 1,
    },
  ],
  [
    720,
    {
      filters: 1,
      filtersButton: true,
      sort: false,
      action: false,
      more: true,
      rows: 1,
    },
  ],
  [
    999,
    {
      filters: 1,
      filtersButton: true,
      sort: false,
      action: false,
      more: true,
      rows: 1,
    },
  ],
  [
    1000,
    {
      filters: 2,
      filtersButton: true,
      sort: true,
      action: false,
      more: true,
      rows: 1,
    },
  ],
  [
    1279,
    {
      filters: 2,
      filtersButton: true,
      sort: true,
      action: false,
      more: true,
      rows: 1,
    },
  ],
  [
    1280,
    {
      filters: 4,
      filtersButton: false,
      sort: true,
      action: true,
      more: false,
      rows: 1,
    },
  ],
];

test.describe("toolbar browser behavior", () => {
  for (const [width, tier] of TIER_AT) {
    test(`P1 TLB-02 TLB-03 TLB-14 [viewport]: container ${width} shows its tier and fits in ${tier.rows} row`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1600, height: 900 });
      await live(page, { width });
      expect(await count(page, SEL.filter)).toBe(tier.filters);
      expect(await count(page, SEL.filters)).toBe(tier.filtersButton ? 1 : 0);
      expect(await count(page, SEL.sort)).toBe(tier.sort ? 1 : 0);
      expect(await count(page, SEL.action)).toBe(tier.action ? 1 : 0);
      expect(await count(page, SEL.more)).toBe(tier.more ? 1 : 0);
      expect(await count(page, SEL.view)).toBe(1);
      expect(await count(page, SEL.search)).toBe(1);
      const fits = await page
        .locator(SEL.root)
        .evaluate((el) => el.scrollWidth <= el.clientWidth);
      expect(fits).toBe(true);
      const tops = await page.evaluate(() => {
        const row = document.querySelector('[data-slot="toolbar-row"]')!;
        const rects = [...row.children]
          .filter((c) => c.getAttribute("data-slot") !== "toolbar-spacer")
          .map((c) => Math.round(c.getBoundingClientRect().top));
        return new Set(rects).size;
      });
      expect(tops).toBe(tier.rows);
      const root = await box(page.locator(SEL.root));
      expect(root.width).toBe(width);
    });
  }

  test("P2 TLB-12 TLB-14 [viewport][visual]: search is at least 200px wide at 720, 1000 and 1280 and one pixel below, and no tier wraps", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    for (const width of [719, 720, 999, 1000, 1279, 1280]) {
      await live(page, { width });
      const search = await box(page.locator(SEL.search));
      expect(search.width, `search at ${width}`).toBeGreaterThanOrEqual(200);
      expect(search.width).toBeLessThanOrEqual(width < 720 ? width : 360.5);
      const rows = await page.evaluate(() => {
        const row = document.querySelector('[data-slot="toolbar-row"]')!;
        return new Set(
          [...row.children]
            .filter((c) => c.getAttribute("data-slot") !== "toolbar-spacer")
            .map((c) => Math.round(c.getBoundingClientRect().top)),
        ).size;
      });
      expect(rows, `rows at ${width}`).toBe(1);
      // No control is squashed: every button keeps its natural width (no text clipped by the row).
      const clipped = await page.evaluate(() =>
        [...document.querySelectorAll('[data-slot="toolbar-row"] button')].some(
          (b) => b.scrollWidth > b.clientWidth + 1,
        ),
      );
      expect(clipped).toBe(false);
    }
  });

  test("P2 TLB-12 [viewport]: at the narrowest single-row width the row is exactly full without shrinking the search", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    await live(page, { width: 720 });
    const row = await box(page.locator('[data-slot="toolbar-row"]'));
    const right = await page.evaluate(() => {
      const r = document.querySelector('[data-slot="toolbar-row"]')!;
      return Math.max(
        ...[...r.children].map((c) => c.getBoundingClientRect().right),
      );
    });
    expect(right).toBeLessThanOrEqual(row.x + row.width + 0.5);
  });

  for (const density of ["comfortable", "compact"] as const) {
    test(`P3 TLB-01 TLB-04 [visual]: ${density} row height, and a filter becoming active moves nothing (G-83)`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1600, height: 900 });
      const measure = async (state: string) => {
        await live(page, { state, width: 600, density });
        return page.evaluate(() => {
          const origin = document
            .querySelector('[data-slot="toolbar"]')!
            .getBoundingClientRect();
          const r = (s: string) => {
            const b = document.querySelector(s)!.getBoundingClientRect();
            return [b.x - origin.x, b.y - origin.y, b.width, b.height].map(
              (n) => Math.round(n * 100) / 100,
            );
          };
          return {
            search: r('[data-slot="toolbar-search"]'),
            filters: r('[data-slot="toolbar-filters-button"]'),
            view: r('[data-slot="toolbar-view"]'),
            more: r('[data-slot="toolbar-more"]'),
            row: r('[data-slot="toolbar-row"]'),
          };
        });
      };
      const compact = density === "compact";
      const active = await measure(compact ? "live-compact" : "live");
      const activeInner = await box(
        page.locator('[data-slot="toolbar-inner"]'),
      );
      const idle = await measure(compact ? "live-compact-empty" : "live-empty");
      expect(active.filters).toEqual(idle.filters);
      expect(active.view).toEqual(idle.view);
      expect(active.more).toEqual(idle.more);
      expect(active.row[3]).toBe(density === "compact" ? 28 : 32);
      // Row height = control + 2 x 8px and a 1px hairline; the applied row (24 + 8) adds to it only while chips show.
      const empty = await box(page.locator('[data-slot="toolbar-inner"]'));
      expect(empty.height).toBe((compact ? 44 : 48) + 1);
      expect(activeInner.height).toBe(empty.height + 32);
    });
  }

  for (const [hostWidth, hint] of [
    [263, false],
    [264, true],
  ] as const) {
    test(`P4 TLB-13 [visual][viewport]: search ${hostWidth - 24}px wide ${hint ? "shows" : "hides"} the / hint, never overlapping`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1600, height: 900 });
      await live(page, { width: hostWidth });
      const search = await box(page.locator('[data-slot="search-field"]'));
      expect(Math.round(search.width)).toBe(hostWidth - 24);
      const kbd = page.locator(`${SEL.search} kbd`);
      if (!hint) {
        await expect(kbd).toBeHidden();
        const padRight = await page
          .locator(SEL.input)
          .evaluate((el) => getComputedStyle(el).paddingRight);
        expect(padRight).toBe("0px");
        return;
      }
      await expect(kbd).toBeVisible();
      const k = await box(kbd);
      const icon = await box(page.locator(`${SEL.search} svg.lucide`).first());
      const input = await box(page.locator(SEL.input));
      expect(k.x).toBeGreaterThanOrEqual(icon.x + icon.width);
      expect(k.x + k.width).toBeLessThanOrEqual(search.x + search.width);
      // The text area between the icon and the hint is at least 64px.
      expect(k.x - (icon.x + icon.width)).toBeGreaterThanOrEqual(64);
      expect(input.x + input.width).toBeLessThanOrEqual(k.x + 0.5);
    });
  }

  test("P4 TLB-13 [viewport]: a coarse pointer hides the hint at any width; the shortcut still works", async ({
    browser,
  }, testInfo) => {
    const ctx = await browser.newContext({
      ...testInfo.project.use,
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 1600, height: 900 },
    });
    const page = await ctx.newPage();
    await live(page, { width: 1000, pointer: "coarse" });
    await expect(page.locator(`${SEL.search} kbd`)).toBeHidden();
    await expect(page.locator(SEL.input)).toHaveAttribute(
      "aria-keyshortcuts",
      "/",
    );
    await page.keyboard.press("/");
    await expect(page.locator(SEL.input)).toBeFocused();
    await ctx.close();
  });

  test("P5 TLB-05 [contrast]: control edges, placeholder and chip text meet the contract pairs in both themes", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    const expected = {
      light: { edge: 3.18, placeholder: 5.79, chip: 15.7 },
      dark: { edge: 3.74, placeholder: 6.45, chip: 13.4 },
    };
    for (const theme of ["light", "dark"] as const) {
      await live(page, { width: 1280, theme });
      const surface = await tokenRgb(page, "--bg-surface");
      const edge = await css(
        page.locator(`${SEL.filter} button`).first(),
        "border-top-color",
      );
      expect(contrast(edge, surface)).toBeGreaterThanOrEqual(3);
      expect(contrast(edge, surface)).toBeCloseTo(expected[theme].edge, 1);
      const placeholder = await page
        .locator(SEL.input)
        .evaluate((el) => getComputedStyle(el, "::placeholder").color);
      expect(contrast(placeholder, surface)).toBeGreaterThanOrEqual(4.5);
      expect(contrast(placeholder, surface)).toBeCloseTo(
        expected[theme].placeholder,
        1,
      );
      const tag = page.locator('[data-slot="tag"]').first();
      const chipText = await css(tag, "color");
      const chipFill = await css(tag, "background-color");
      expect(contrast(chipText, chipFill)).toBeGreaterThanOrEqual(4.5);
      expect(contrast(chipText, chipFill)).toBeCloseTo(expected[theme].chip, 1);
      // TLB-05: the toolbar sits on --bg-surface and carries no primary button.
      expect(
        await css(
          page.locator('[data-slot="toolbar-inner"]'),
          "background-color",
        ),
      ).toBe(surface);
      expect(
        await page.locator(`${SEL.root} [data-variant="primary"]`).count(),
      ).toBe(0);
    }
  });

  test("P6 TLB-07 [keyboard]: Tab walks search, filters, sort, view, action in visual order with a 2px ring; 3px in more contrast", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    await live(page, { width: 1280 });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const seen: string[] = [];
    const rings: string[] = [];
    for (let i = 0; i < 8; i += 1) {
      await page.keyboard.press("Tab");
      const info = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement;
        const host = el.closest(
          '[data-slot^="toolbar-"]',
        ) as HTMLElement | null;
        const target =
          el.closest('[data-slot="text-input"]') ??
          el.closest("button, [role=radio]") ??
          el;
        const cs = getComputedStyle(target);
        return {
          slot: host?.dataset["slot"] ?? "",
          ring: `${cs.outlineWidth}|${cs.outlineStyle}`,
        };
      });
      seen.push(info.slot);
      rings.push(info.ring);
    }
    const order = seen.filter((s, i) => s !== seen[i - 1]);
    expect(order.indexOf("toolbar-search")).toBeLessThan(
      order.indexOf("toolbar-filter"),
    );
    expect(order.indexOf("toolbar-filter")).toBeLessThan(
      order.indexOf("toolbar-sort"),
    );
    expect(order.indexOf("toolbar-sort")).toBeLessThan(
      order.indexOf("toolbar-view"),
    );
    expect(order.at(-1)).toBe("toolbar-action");
    await page.locator(SEL.filter).first().locator("button").focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    const ring = await page
      .locator(SEL.filter)
      .first()
      .locator("button")
      .evaluate((el) => getComputedStyle(el).outlineWidth);
    expect(ring).toBe("2px");
    await page.emulateMedia({ contrast: "more" });
    const more = await page
      .locator(SEL.filter)
      .first()
      .locator("button")
      .evaluate((el) => getComputedStyle(el).outlineWidth);
    expect(more).toBe("3px");
  });

  test("P7 G-21 [viewport]: with a coarse pointer controls are 44px tall, gaps are 8px and the drawer is full width under 640", async ({
    browser,
  }, testInfo) => {
    const ctx = await browser.newContext({
      ...testInfo.project.use,
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 390, height: 844 },
    });
    const page = await ctx.newPage();
    await live(page, { width: 358, pointer: "coarse", stage: 390 });
    const heights = await page.evaluate(() =>
      [
        '[data-slot="search-field"] [data-slot="text-input"]',
        '[data-slot="toolbar-filters-button"] button',
        '[data-slot="toolbar-more"] button',
        '[data-slot="segmented-control-group"]',
      ].map((s) => document.querySelector(s)!.getBoundingClientRect().height),
    );
    for (const h of heights) expect(h).toBeGreaterThanOrEqual(44);
    const gap = await page.evaluate(
      () =>
        getComputedStyle(document.querySelector('[data-slot="toolbar-row"]')!)
          .columnGap,
    );
    expect(gap).toBe("8px");
    await page.locator(SEL.filters).click();
    const drawer = page.getByRole("dialog", { name: "Filters" });
    await expect(drawer).toBeVisible();
    await page.waitForTimeout(300);
    expect((await box(drawer)).width).toBe(390);
    await ctx.close();
  });

  const MATRIX = [
    { name: "320x568", width: 320, height: 568 },
    { name: "390x844", width: 390, height: 844 },
    { name: "844x390", width: 844, height: 390 },
    { name: "768x1024", width: 768, height: 1024 },
    { name: "1366x600", width: 1366, height: 600 },
    { name: "200% zoom (640x400)", width: 640, height: 400 },
  ] as const;
  for (const vp of MATRIX) {
    test(`P8 matrix [viewport]: ${vp.name} has no horizontal page scroll and the search is reachable`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: vp.width, height: vp.height });
      await page.goto(
        `/?${new URLSearchParams({ c: SLUG, s: "live", theme: "light", w: String(vp.width - 64), density: "comfortable", pointer: "fine", cw: String(vp.width - 96) })}`,
      );
      await page.waitForFunction(() => window.__KURRA_READY__ === true);
      await page.evaluate(() => {
        const el = document.querySelector<HTMLElement>('[data-fixture="live"]');
        if (el) el.style.width = "100%";
      });
      const scroll = await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      );
      expect(scroll).toBe(true);
      const input = page.locator(SEL.input);
      await expect(input).toBeVisible();
      await input.click();
      await expect(input).toBeFocused();
      const b = await box(input);
      expect(b.x).toBeGreaterThanOrEqual(0);
      expect(b.x + b.width).toBeLessThanOrEqual(vp.width);
    });
  }

  test("P8 G-81 [viewport]: a sticky toolbar releases under 500px of height and sticks above it", async ({
    page,
  }) => {
    const position = async (height: number) => {
      await page.setViewportSize({ width: 1200, height });
      await page.goto(
        `/?${new URLSearchParams({ c: SLUG, s: "live-sticky", theme: "light", w: "1000", density: "comfortable", pointer: "fine" })}`,
      );
      await page.waitForFunction(() => window.__KURRA_READY__ === true);
      await page.waitForTimeout(150);
      return page
        .locator(SEL.root)
        .evaluate((el) => getComputedStyle(el).position);
    };
    expect(await position(900)).toBe("sticky");
    expect(await position(480)).toBe("static");
  });

  test("P9 G-07 G-08 [visual]: forced colors and more contrast still tell an active filter by the glyph, the count and the chip", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    await live(page, { width: 600 });
    await page.emulateMedia({ forcedColors: "active" });
    await expect(page.locator(SEL.filters)).toContainText("2");
    await expect(
      page.locator(`${SEL.filters} svg.lucide`).first(),
    ).toBeVisible();
    const chip = page.locator('[data-slot="tag"]').first();
    await expect(chip).toBeVisible();
    expect(await css(chip, "border-top-width")).toBe("1px");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    const hairline = await css(
      page.locator('[data-slot="toolbar-inner"]'),
      "border-bottom-color",
    );
    expect(hairline).toBe(await tokenRgb(page, "--border-strong"));
    await expect(page.locator(SEL.filters)).toContainText("2");
  });

  test("P9 G-32 [visual]: with reduced motion the applied row has no fade", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    await live(page, { width: 900 });
    const duration = await css(
      page.locator(SEL.applied),
      "transition-duration",
    );
    expect(parseFloat(duration)).toBe(0);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await live(page, { width: 900 });
    const fade = await css(page.locator(SEL.applied), "transition-duration");
    expect(fade).toBe("0.1s");
  });

  test("P10 TLB-11 [visual]: the scope chip sits at the trailing end when set and is absent otherwise", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    await live(page, { state: "live-scope", width: 1400 });
    const scope = page.locator('[data-slot="toolbar-scope"]');
    await expect(scope).toHaveText("platform-team");
    const s = await box(scope);
    const rightmost = await page.evaluate(() =>
      Math.max(
        ...[
          ...document.querySelector('[data-slot="toolbar-row"]')!.children,
        ].map((c) => c.getBoundingClientRect().right),
      ),
    );
    expect(Math.round(s.x + s.width)).toBe(Math.round(rightmost));
    await live(page, { state: "live", width: 1400 });
    expect(await count(page, '[data-slot="toolbar-scope"]')).toBe(0);
  });

  test("P12 TLB-05 [axe]: no violations in both themes with the drawer open and with the More menu open", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    for (const theme of ["light", "dark"] as const) {
      await live(page, { width: 900, theme });
      await page.locator(SEL.filters).click();
      await expect(page.getByRole("dialog", { name: "Filters" })).toBeVisible();
      await page.waitForTimeout(250);
      const results = await new AxeBuilder({ page })
        .disableRules(PAGE_RULES)
        .analyze();
      expect(
        results.violations.map(
          (v) =>
            `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
        ),
      ).toEqual([]);
      await page.keyboard.press("Escape");
      await page.locator(SEL.more).click();
      await expect(page.getByRole("menu")).toBeVisible();
      const menu = await new AxeBuilder({ page })
        .disableRules(PAGE_RULES)
        .analyze();
      expect(
        menu.violations.map(
          (v) =>
            `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
        ),
      ).toEqual([]);
    }
  });

  test("layering [viewport]: the drawer and the More menu paint above a sticky toolbar", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1200, height: 900 });
    await page.goto(
      `/?${new URLSearchParams({ c: SLUG, s: "live-sticky", theme: "light", w: "1000", density: "comfortable", pointer: "fine" })}`,
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    const z = await page
      .locator(SEL.root)
      .evaluate((el) => Number(getComputedStyle(el).zIndex));
    expect(z).toBe(100);
    await page.locator(SEL.filters).click();
    const drawer = page.getByRole("dialog", { name: "Filters" });
    await expect(drawer).toBeVisible();
    const top = await drawer.evaluate((el) => {
      const b = el.getBoundingClientRect();
      const hit = document.elementFromPoint(b.left + 20, b.top + 20);
      return el.contains(hit);
    });
    expect(top).toBe(true);
    expect(
      Number(
        await drawer.evaluate(
          (el) =>
            getComputedStyle(el.closest("[style*='z-index']") ?? el).zIndex,
        ),
      ),
    ).toBeGreaterThan(z);
  });

  test("first load [visual]: status loading disables the controls with dashed edges", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    await live(page, { state: "live-loading", width: 1000 });
    const btn = page.locator(SEL.filters);
    await expect(btn).toBeDisabled();
    expect(await css(btn, "border-top-style")).toBe("dashed");
    await expect(page.locator(SEL.root)).toHaveAttribute("aria-busy", "true");
  });

  test("interaction [keyboard]: the Filters drawer applies a draft and Escape discards it in the browser", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1600, height: 900 });
    await live(page, { state: "live-empty", width: 600 });
    await page.locator(SEL.filters).click();
    const drawer = page.getByRole("dialog", { name: "Filters" });
    await drawer.getByRole("combobox", { name: "Verdict" }).click();
    await page.getByRole("option", { name: "Blocked" }).click();
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
    await expect(page.locator(SEL.filters)).toBeFocused();
    await expect(page.locator(SEL.applied)).toHaveCount(0);
    await page.locator(SEL.filters).click();
    await drawer.getByRole("combobox", { name: "Verdict" }).click();
    await page.getByRole("option", { name: "Blocked" }).click();
    await drawer.getByRole("button", { name: "Apply filters" }).click();
    await expect(page.locator(SEL.applied)).toContainText("Verdict: Blocked");
    await expect(page.locator(SEL.filters)).toContainText("1");
  });
});
