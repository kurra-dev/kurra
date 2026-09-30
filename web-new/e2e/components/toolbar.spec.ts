import { expect, test, type Page } from "@playwright/test";

import fs from "node:fs";
import path from "node:path";

import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { outPaths, readManifest, VISUAL_DIR } from "../support/manifest";
import {
  knownCeiling,
  NOISE_FLOOR_PIXELS,
  padToSize,
  PIXEL_THRESHOLD,
  visualSuite,
} from "../support/visual";

const SLUG = "toolbar";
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
