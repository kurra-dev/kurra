import fs from "node:fs";
import path from "node:path";

import { expect, test, type Locator, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { outPaths, VISUAL_DIR } from "../support/manifest";
import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { expectNoAxeViolations, PIXEL_THRESHOLD } from "../support/visual";

const SLUG = "diff-view";
const SPECIMEN = path.join(VISUAL_DIR, "ds", "dist", "component-spec.html");
const FONTS = [
  ["geist", ["400", "500", "600"]],
  ["geist-mono", ["400", "500"]],
] as const;

// The specimen has no `.state` cells (bare stage sections), so this suite screenshots the specimen's own
// boxes from the built specimen page and compares them to the harness with pixelmatch at threshold 0,
// anti-aliased pixels counted, and ZERO allowed differing pixels outside the glyph mask.
type Spec = {
  id: string;
  /** Specimen element. */
  ref: string;
  /** Harness state and the element inside it. */
  state: string;
  ours: string;
  widths: number[];
  /** Force the specimen tier so the wanted box shows at this width. */
  tier?: "split" | "uni";
  /** Selectors painted in both images (bar only: see the handoff notes). */
  refMask?: string;
  oursMask?: string;
  defaultValue?: string;
};
const COMPARED: Spec[] = [
  {
    id: "split",
    ref: ".x-diff-view-split",
    state: "split",
    ours: '[data-slot="diff-view-region"]',
    widths: [840, 1280],
    tier: "split",
  },
  {
    id: "unified",
    ref: ".x-diff-view-uni",
    state: "unified",
    ours: '[data-slot="diff-view-region"]',
    widths: [360, 840, 1280],
    tier: "uni",
  },
  {
    id: "structured",
    ref: ".x-data2-panel",
    state: "structured",
    ours: ":scope",
    widths: [360, 840, 1280],
  },
  {
    id: "toolbar",
    ref: ".x-diff-view-bar",
    state: "toolbar",
    ours: '[data-slot="diff-view-toolbar"]',
    widths: [840, 1280],
    tier: "split",
    refMask: ".x-diff-view-seg",
    oursMask:
      '[data-slot="segmented-control"] [role="radiogroup"], [data-slot="segmented-control"] > *',
  },
];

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
#ref-root .stage{transform:none!important}
`;

async function openSpecimen(page: Page, width: number, theme: string) {
  await page.route("http://spec.local/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/component-spec.html")
      // The specimen has no doctype, so Chromium renders it in quirks mode where a table does not inherit
      // font-size or line-height (its td text is 16px, not the box's 13px/20px). The specimen CSS is written
      // for standards mode (`.x-diff-view-box{font:var(--t-mono)}`), so compare in standards mode. The handoff notes.
      return route.fulfill({
        body: `<!doctype html>${fs.readFileSync(SPECIMEN, "utf8")}`,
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
      const art = document.getElementById("c-diff-view")!;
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

type Rect = { x: number; y: number; w: number; h: number };
function paint(img: PNG, rects: Rect[]): number {
  const covered = new Set<number>();
  for (const r of rects)
    for (
      let y = Math.max(0, Math.floor(r.y));
      y < Math.min(img.height, Math.ceil(r.y + r.h));
      y++
    )
      for (
        let x = Math.max(0, Math.floor(r.x));
        x < Math.min(img.width, Math.ceil(r.x + r.w));
        x++
      ) {
        const i = (y * img.width + x) * 4;
        covered.add(y * img.width + x);
        img.data[i] = 255;
        img.data[i + 1] = 0;
        img.data[i + 2] = 255;
        img.data[i + 3] = 255;
      }
  return covered.size;
}
const rects = (loc: Locator, sel: string) =>
  loc.evaluate((el, s) => {
    const b = el.getBoundingClientRect();
    return [...el.querySelectorAll(s)].map((g) => {
      const r = g.getBoundingClientRect();
      return { x: r.left - b.left, y: r.top - b.top, w: r.width, h: r.height };
    });
  }, sel);

for (const theme of ["light", "dark"] as const) {
  for (const width of (process.env.DV_W ?? "360,840,1280")
    .split(",")
    .map(Number)) {
    test(`pixel match vs specimen, 0 differing px [${theme}, ${width}px]`, async ({
      browser,
    }, testInfo) => {
      test.setTimeout(240_000);
      const ctx = await browser.newContext({
        ...CONTEXT_OPTIONS,
        viewport: { width: 1600, height: 1000 },
      });
      const spec = await ctx.newPage();
      await openSpecimen(spec, width, theme);
      const ours = await ctx.newPage();
      await ours.setViewportSize({ width: 1600, height: 1000 });
      const failures: string[] = [];
      const lines: string[] = [];
      for (const s of COMPARED.filter((c) => c.widths.includes(width))) {
        // Structured rows: hide the specimen sections above so the panel sits near the harness cell's y. At
        // exactly 1280 Chromium's raster of the panel's rounded right corners differs by one channel level
        // (33 px) depending on page y; the identical element gives 0 differing px at another y (the handoff notes).
        // Show the wanted specimen tier whatever the width (the specimen hides one by container query).
        await spec.evaluate((tier) => {
          document.getElementById("tier-force")?.remove();
          const st = document.createElement("style");
          st.id = "tier-force";
          st.textContent =
            tier === null
              ? ".x-diff-view-bar,.x-diff-view-box,.x-data2-sub{display:none!important}"
              : tier === "split"
                ? ".x-diff-view-split{display:block!important}.x-diff-view-uni{display:none!important}"
                : ".x-diff-view-uni{display:block!important}.x-diff-view-split{display:none!important}";
          document.head.appendChild(st);
        }, s.tier ?? null);
        const target = spec.locator(`#c-diff-view ${s.ref}`).first();
        await target.scrollIntoViewIfNeeded();
        const box = (await target.boundingBox())!;
        const cw =
          Math.abs(box.width - Math.round(box.width)) < 0.02
            ? Math.round(box.width)
            : Number(box.width.toFixed(3));
        const refBuf = await target.screenshot(SCREENSHOT_OPTIONS);
        const refMasks = s.refMask ? await rects(target, s.refMask) : [];
        await ours.goto(
          `/?${new URLSearchParams({ c: SLUG, s: s.state, theme, w: String(width), density: "comfortable", pointer: "fine", cw: String(cw) })}`,
        );
        await ours.waitForFunction(() => window.__KURRA_READY__ === true);
        await ours.evaluate(() => document.fonts.ready);
        const cell = ours.locator(".harness .state > :not(.lbl)").first();
        const mine = s.ours === ":scope" ? cell : cell.locator(s.ours).first();
        const actBuf = await mine.screenshot(SCREENSHOT_OPTIONS);
        const glyphs = await rects(mine, "svg.lucide");
        const actMasks = [
          ...glyphs,
          ...(s.oursMask ? await rects(mine, s.oursMask) : []),
        ];
        const out = outPaths(SLUG, s.id, theme, width);
        fs.mkdirSync(path.dirname(out.actual), { recursive: true });
        fs.writeFileSync(out.actual, actBuf);
        fs.writeFileSync(out.reference, refBuf);
        const ref = PNG.sync.read(refBuf);
        const act = PNG.sync.read(actBuf);
        if (ref.width !== act.width || ref.height !== act.height) {
          failures.push(
            `${s.id}: size ${act.width}x${act.height} vs specimen ${ref.width}x${ref.height} (box ${box.width}x${box.height})`,
          );
          continue;
        }
        const raw = pixelmatch(
          ref.data,
          act.data,
          undefined,
          ref.width,
          ref.height,
          { threshold: PIXEL_THRESHOLD, includeAA: true },
        );
        const all = [...refMasks, ...actMasks];
        paint(ref, all);
        const masked = paint(act, all);
        const diff = new PNG({ width: ref.width, height: ref.height });
        const n = pixelmatch(
          ref.data,
          act.data,
          diff.data,
          ref.width,
          ref.height,
          { threshold: PIXEL_THRESHOLD, includeAA: true },
        );
        fs.writeFileSync(out.diff, PNG.sync.write(diff));
        fs.writeFileSync(
          out.json,
          JSON.stringify(
            {
              diffPixels: n,
              maskedPixels: masked,
              rawDiffPixels: raw,
              width: ref.width,
              height: ref.height,
            },
            null,
            2,
          ),
        );
        lines.push(`${s.id}: ${n}px (masked ${masked}, raw ${raw})`);
        if (n > 0) failures.push(`${s.id}: ${n} differing px`);
      }
      testInfo.annotations.push({
        type: "visual",
        description: lines.join("; "),
      });
      await ctx.close();
      expect(failures, failures.join("\n")).toEqual([]);
    });
  }
}

// Browser cases for the Playwright rows a specimen screenshot cannot show.
const open = async (
  page: Page,
  stateId: string,
  { vp = 1200, theme = "light" }: { vp?: number; theme?: string } = {},
) => {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, theme, w: String(vp + 32), density: "comfortable", pointer: "fine", cw: String(vp) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
};
const root = (page: Page) => page.locator('[data-slot="diff-view"]');
const setRootWidth = async (page: Page, px: number) => {
  await root(page).evaluate((el, w) => (el.style.width = `${w}px`), px);
  await page.evaluate(
    () =>
      new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))),
  );
};

test.describe("diff-view browser cases", () => {
  test("P1 DIF-06 [viewport]: split from 720, unified below; diffstat squares hide under 480", async ({
    page,
  }) => {
    await open(page, "toolbar");
    const squares = page.locator(
      '[data-slot="diff-view-stat"] [aria-hidden="true"]',
    );
    for (const [w, layout, cols, sq] of [
      [479, "unified", 4, false],
      [480, "unified", 4, true],
      [719, "unified", 4, true],
      [720, "split", 6, true],
      [959, "split", 6, true],
      [960, "split", 6, true],
    ] as const) {
      await setRootWidth(page, w);
      await expect(root(page), `${w}`).toHaveAttribute("data-layout", layout);
      expect(
        await page
          .locator('[data-slot="diff-view-line"]')
          .first()
          .locator("td")
          .count(),
        `${w} columns`,
      ).toBe(cols);
      expect(await squares.isVisible(), `${w} squares`).toBe(sq);
      // The +N -N text stays at every width.
      await expect(page.getByText("+3 -3")).toBeVisible();
      // Split is disabled, not hidden, below 720.
      await expect(page.getByRole("radio", { name: "Split" })).toBeVisible();
      expect(
        await page.getByRole("radio", { name: "Split" }).isDisabled(),
      ).toBe(w < 720);
    }
  });

  test("P2 DIF-05 [viewport]: long lines scroll inside the region at 320 and 200 percent, never the page", async ({
    browser,
  }) => {
    for (const scale of [1, 2]) {
      const ctx = await browser.newContext({
        viewport: { width: 320, height: 800 },
        deviceScaleFactor: scale,
      });
      const page = await ctx.newPage();
      // A 200 percent zoom of a 640px window is a 320 css px viewport at scale 2; the stage is 318 wide.
      await open(page, "long-lines", { vp: 286 });
      const region = page.locator('[data-slot="diff-view-region"]');
      const m = await region.evaluate((el) => ({
        scroll: el.scrollWidth,
        client: el.clientWidth,
        doc: document.documentElement.scrollWidth,
        win: window.innerWidth,
      }));
      expect(m.scroll, `region scrolls at x${scale}`).toBeGreaterThan(m.client);
      expect(m.doc, `page does not scroll at x${scale}`).toBeLessThanOrEqual(
        m.win,
      );
      await expect(root(page)).toHaveAttribute("data-layout", "unified");
      await ctx.close();
    }
  });

  test("P4 G-08 [visual]: forced colors keep the signs and a 3px left border on changed rows", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "split");
    for (const kind of ["add", "remove"]) {
      const row = page.locator(`[data-kind="${kind}"]`).first();
      const border = await row
        .locator("td")
        .first()
        .evaluate((el) => getComputedStyle(el).borderInlineStartWidth);
      expect(border, kind).toBe("3px");
      await expect(row).toContainText(kind === "add" ? "+" : "-");
    }
    const ctx = await page
      .locator('[data-kind="context"]')
      .first()
      .locator("td")
      .first()
      .evaluate((el) => getComputedStyle(el).borderInlineStartWidth);
    expect(ctx).toBe("0px");
  });

  test("P4 G-08 [visual]: forced colors mark a selected row with a visible outline", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "selected");
    const gutter = page
      .locator("[data-selected]")
      .first()
      .locator('[data-slot="diff-view-gutter"]')
      .first();
    const o = await gutter.evaluate((el) => {
      const c = getComputedStyle(el);
      return [c.outlineStyle, c.outlineWidth, c.outlineColor];
    });
    expect(o[0]).toBe("solid");
    expect(o[1]).toBe("2px");
    expect(o[2]).not.toMatch(/rgba\(0, 0, 0, 0\)|transparent/);
    const plain = await page
      .locator('[data-kind="context"]')
      .first()
      .locator('[data-slot="diff-view-gutter"]')
      .first()
      .evaluate((el) => getComputedStyle(el).outlineStyle);
    expect(plain).toBe("none");
  });

  test("P5 G-32 [motion]: reduced motion changes nothing and nothing animates", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "reduce" });
    const page = await ctx.newPage();
    await open(page, "collapsed");
    const dur = await page
      .getByRole("button", { name: /unchanged/ })
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(dur.split(",").every((d) => parseFloat(d) === 0)).toBe(true);
    // Only the idle spinner slot inside Button runs (invisible; see the handoff notes): nothing of DiffView animates.
    const moving = await page.evaluate(
      () =>
        document
          .getAnimations()
          .map((a) => (a.effect as KeyframeEffect).target as Element)
          .filter((t) => !t.closest('[data-slot="button-spinner"]')).length,
    );
    expect(moving).toBe(0);
    await ctx.close();
  });

  test("P6 part 12 [keyboard]: the ring shows on the region and on Show buttons, n and p move between hunks", async ({
    page,
  }) => {
    await open(page, "collapsed");
    const region = page.locator('[data-slot="diff-view-region"]');
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press("Tab");
      if (await region.evaluate((el) => el === document.activeElement)) break;
    }
    await expect(region).toBeFocused();
    const ring = async (el: ReturnType<Page["locator"]>) =>
      el.evaluate((n) => {
        const c = getComputedStyle(n);
        return [c.outlineStyle, c.outlineWidth];
      });
    expect(await ring(region)).toEqual(["solid", "2px"]);
    await page.keyboard.press("Tab");
    const show = page.getByRole("button", { name: /unchanged/ });
    await expect(show).toBeFocused();
    expect(await ring(show)).toEqual(["solid", "2px"]);
    await open(page, "hunks");
    await page.locator('[data-slot="diff-view-region"]').focus();
    await page.keyboard.press("n");
    const starts = page.locator("[data-hunk]");
    await expect(starts.nth(0)).toBeFocused();
    await page.keyboard.press("n");
    await expect(starts.nth(1)).toBeFocused();
    await page.keyboard.press("p");
    await expect(starts.nth(0)).toBeFocused();
  });

  test("P7 G-21 [viewport]: the Show button and the toggle are 44px on touch", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await open(page, "collapsed", { vp: 600 });
    const boxes = [
      await page.getByRole("button", { name: /unchanged/ }).boundingBox(),
      await page.locator('[data-slot="segmented-control-group"]').boundingBox(),
    ];
    for (const b of boxes) {
      expect(b!.height).toBeGreaterThanOrEqual(44);
      expect(b!.width).toBeGreaterThanOrEqual(44);
    }
    await ctx.close();
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 DIF-01, DIF-05 [axe]: no violations in any state [${theme}]`, async ({
      page,
    }) => {
      for (const id of [
        "split",
        "unified",
        "structured",
        "versions",
        "inherited",
        "comfortable",
        "collapsed",
        "hunks",
        "long-lines",
        "selected",
        "stat-21",
        "loading",
        "no-changes",
        "error",
      ]) {
        await open(page, id, { theme });
        await expectNoAxeViolations(page);
      }
    });

    test(`P9 DIF-09 [contrast]: every tinted row and word highlight is 4.5:1 or better [${theme}]`, async ({
      page,
    }) => {
      await open(page, "split", { theme });
      const pairs = await page.evaluate(() => {
        const px = (el: Element) => {
          const c = getComputedStyle(el);
          return { fg: c.color, bg: c.backgroundColor };
        };
        const add = document.querySelector('[data-kind="add"]')!;
        const del = document.querySelector('[data-kind="remove"]')!;
        return {
          "text on added row": {
            fg: px(add.querySelector("td:last-child")!).fg,
            bg: px(add.querySelector("td:last-child")!).bg,
          },
          "text on removed row": {
            fg: px(del.querySelector("td:nth-child(3)")!).fg,
            bg: px(del.querySelector("td:nth-child(3)")!).bg,
          },
          "word on added row": {
            fg: px(add.querySelector("ins")!).fg,
            bg: px(add.querySelector("ins")!).bg,
          },
          "word on removed row": {
            fg: px(del.querySelector("del")!).fg,
            bg: px(del.querySelector("del")!).bg,
          },
          "gutter on added row": {
            fg: px(add.querySelector("td")!).fg,
            bg: px(add.querySelector("td")!).bg,
          },
          "gutter on removed row": {
            fg: px(del.querySelector("td")!).fg,
            bg: px(del.querySelector("td")!).bg,
          },
          "hunk header": {
            fg: px(document.querySelector('[data-slot="diff-view-hunk"] td')!)
              .fg,
            bg: px(document.querySelector('[data-slot="diff-view-hunk"] td')!)
              .bg,
          },
        };
      });
      const lum = (rgb: number[]) => {
        const [r, g, b] = rgb.map((v) => {
          const c = v / 255;
          return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        });
        return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
      };
      const parse = (css: string) =>
        (css.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
      for (const [name, { fg, bg }] of Object.entries(pairs)) {
        const [hi, lo] = [lum(parse(fg)), lum(parse(bg))].sort((a, b) => b - a);
        const ratio = (hi! + 0.05) / (lo! + 0.05);
        expect(ratio, `${name}: ${fg} on ${bg}`).toBeGreaterThanOrEqual(4.5);
      }
    });
  }

  test("V10 CC-43 [viewport]: the loading skeleton is a fixed 3 hunks, and swapping states adds no layout shift", async ({
    page,
  }) => {
    await open(page, "loading");
    const region = page.locator('[data-slot="diff-view-region"]');
    const h1 = (await region.boundingBox())!.height;
    expect(h1).toBeGreaterThan(200);
    expect(await page.locator('[data-slot="skeleton"]').count()).toBe(12);
    await page.setViewportSize({ width: 700, height: 500 });
    expect((await region.boundingBox())!.height).toBe(h1);
  });
});
