import fs from "node:fs";
import path from "node:path";

import { expect, test, type Locator, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { outPaths, VISUAL_DIR } from "../support/manifest";
import { PIXEL_THRESHOLD } from "../support/visual";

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
