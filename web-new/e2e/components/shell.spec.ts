import fs from "node:fs";
import http from "node:http";
import type { AddressInfo } from "node:net";
import path from "node:path";

import { expect, test, type Browser, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { readManifest, VISUAL_DIR } from "../support/manifest";
import {
  knownCeiling,
  NOISE_FLOOR_PIXELS,
  PIXEL_THRESHOLD,
  visualSuite,
} from "../support/visual";

visualSuite("shell");

// The specimen frame (`.x-shell-frame`) has no `.state` cell, so the standard capture has nothing to join to. This spec
// captures the frame from the built specimen itself, with the specimen's own controls closing the drawer or the flyout.
const SLUG = "shell";
const SPECIMEN = path.join(VISUAL_DIR, "ds", "dist", "component-spec.html");
type Theme = "light" | "dark";
const THEMES: Theme[] = ["light", "dark"];
// The specimen reflows at container widths 735 and 1247 (its stage is narrower than the viewport by padding and border);
// the shell keys off its own width (768, 1280), so the wide frame is compared at 1360 where both are the full menu.
const FAMILIES = [
  { id: "frame-wide", width: 1360, setup: "" },
  { id: "frame-mid", width: 840, setup: "no-flyout" },
  { id: "frame-mid-flyout", width: 840, setup: "" },
  { id: "frame-narrow", width: 360, setup: "closed" },
  { id: "frame-narrow-drawer", width: 360, setup: "" },
] as const;
type Family = (typeof FAMILIES)[number];

const FONTS = [
  ["geist", ["400", "500", "600"]],
  ["geist-mono", ["400", "500"]],
] as const;
function fontCss(): string {
  let css = "";
  for (const [pkg, weights] of FONTS)
    for (const w of weights)
      css +=
        fs
          .readFileSync(
            path.resolve("node_modules", "@fontsource", pkg, `${w}.css`),
            "utf8",
          )
          .replaceAll("url(./files/", `url(/__fonts__/${pkg}/files/`) + "\n";
  return css;
}
function serve(): Promise<{ url: string; close: () => void }> {
  const server = http.createServer((req, res) => {
    const url = decodeURIComponent((req.url ?? "/").split("?")[0] ?? "/");
    let file: string | null = url === "/component-spec.html" ? SPECIMEN : null;
    const m = /^\/__fonts__\/([^/]+)\/files\/([^/]+)$/.exec(url);
    if (m?.[1] && m[2])
      file = path.resolve("node_modules", "@fontsource", m[1], "files", m[2]);
    if (!file || !fs.existsSync(file)) return void res.writeHead(404).end();
    res.writeHead(200, {
      "content-type": file.endsWith(".html")
        ? "text/html; charset=utf-8"
        : "font/woff2",
      "cache-control": "no-store",
    });
    fs.createReadStream(file).pipe(res);
  });
  return new Promise((resolve) =>
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address() as AddressInfo;
      resolve({ url: `http://127.0.0.1:${port}`, close: () => server.close() });
    }),
  );
}

const refDir = path.join(VISUAL_DIR, "reference", SLUG);
const ref = (id: string, theme: Theme) => path.join(refDir, `${id}.${theme}`);

const SETUP_CSS = `
.hero,.ctl,.layout{display:none!important}
#ref-root{margin:0;padding:0;width:max-content}
#ref-root>article{display:none;margin:0}
#ref-root>article.ref-current{display:grid}
#ref-root .cmp{padding:0!important;border:0!important;gap:0!important}
#ref-root .cmp-h,#ref-root .viol,#ref-root .top-rules,#ref-root .state-grid{display:none!important}
#ref-root .stage-wrap{max-width:none!important;flex:none}
`;

async function captureSpecimen(browser: Browser, theme: Theme): Promise<void> {
  const stale = (f: Family) => {
    const png = `${ref(f.id, theme)}.png`;
    return (
      !fs.existsSync(png) ||
      fs.statSync(png).mtimeMs < fs.statSync(SPECIMEN).mtimeMs
    );
  };
  if (!FAMILIES.some(stale)) return;
  const server = await serve();
  const context = await browser.newContext({
    ...CONTEXT_OPTIONS,
    viewport: { width: 1700, height: 1000 },
  });
  try {
    await context.route(/fonts\.(googleapis|gstatic)\.com/, (r) => r.abort());
    fs.mkdirSync(refDir, { recursive: true });
    for (const f of FAMILIES) {
      const page = await context.newPage();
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
        { w: f.width },
      );
      await page.goto(`${server.url}/component-spec.html`, {
        waitUntil: "load",
      });
      await page.addStyleTag({ content: fontCss() });
      await page.evaluate(
        ({ css, w, t, setup }) => {
          const st = document.createElement("style");
          st.textContent = css;
          document.head.appendChild(st);
          const root = document.createElement("div");
          root.id = "ref-root";
          document.body.appendChild(root);
          const art = document.getElementById("c-shell")!;
          root.appendChild(art);
          art.classList.add("ref-current");
          art.querySelectorAll<HTMLElement>(".stage-wrap").forEach((wrap) => {
            wrap.style.width = `${w + 2}px`;
          });
          window.dispatchEvent(new Event("resize"));
          document.documentElement.setAttribute("data-theme", t);
          document.body.setAttribute("data-density", "comfortable");
          const frame = art.querySelector<HTMLElement>(".x-shell-frame")!;
          if (setup === "closed") frame.classList.add("is-closed");
          if (setup === "no-flyout")
            frame.querySelector(".x-shell-flyout")?.classList.add("is-gone");
        },
        { css: SETUP_CSS, w: f.width, t: theme, setup: f.setup },
      );
      await page.evaluate(async () => {
        await Promise.all(
          [...document.fonts].map((x) => x.load().catch(() => undefined)),
        );
        await document.fonts.ready;
        await new Promise<void>((r) =>
          requestAnimationFrame(() => requestAnimationFrame(() => r())),
        );
      });
      const meta = await page.evaluate(() => {
        const el = document.querySelector<HTMLElement>(".x-shell-frame")!;
        el.setAttribute("data-ref-target", "");
        el.scrollIntoView({ block: "center", inline: "center" });
        const wrap = el.closest<HTMLElement>(".stage-wrap")!;
        wrap.style.position = "relative";
        const r0 = el.getBoundingClientRect();
        wrap.style.left = `${Math.round(r0.left) - r0.left}px`;
        wrap.style.top = `${Math.round(r0.top) - r0.top}px`;
        return {
          cellWidth: Number(el.getBoundingClientRect().width.toFixed(3)),
        };
      });
      await page
        .locator("[data-ref-target]")
        .screenshot({ path: `${ref(f.id, theme)}.png`, ...SCREENSHOT_OPTIONS });
      fs.writeFileSync(
        `${ref(f.id, theme)}.json`,
        JSON.stringify({ ...f, theme, ...meta }, null, 2),
      );
      await page.close();
    }
  } finally {
    await context.close();
    server.close();
  }
}

type Box = { x: number; y: number; w: number; h: number };
function paint(img: PNG, boxes: Box[]) {
  for (const m of boxes) {
    const x0 = Math.max(0, Math.floor(m.x));
    const y0 = Math.max(0, Math.floor(m.y));
    const x1 = Math.min(img.width, Math.ceil(m.x + m.w));
    const y1 = Math.min(img.height, Math.ceil(m.y + m.h));
    for (let y = y0; y < y1; y++)
      for (let x = x0; x < x1; x++) {
        const i = (y * img.width + x) * 4;
        img.data[i] = 255;
        img.data[i + 1] = 0;
        img.data[i + 2] = 255;
        img.data[i + 3] = 255;
      }
  }
}
function crop(img: PNG, b: Box): PNG {
  const x0 = Math.max(0, Math.floor(b.x));
  const y0 = Math.max(0, Math.floor(b.y));
  const w = Math.max(0, Math.min(img.width, Math.ceil(b.x + b.w)) - x0);
  const h = Math.max(0, Math.min(img.height, Math.ceil(b.y + b.h)) - y0);
  const out = new PNG({ width: w, height: h });
  if (w > 0 && h > 0) PNG.bitblt(img, out, x0, y0, w, h, 0, 0);
  return out;
}
const count = (a: PNG, b: PNG) =>
  a.width === 0 || a.height === 0
    ? 0
    : pixelmatch(a.data, b.data, undefined, a.width, a.height, {
        threshold: PIXEL_THRESHOLD,
        includeAA: true,
      });

type Measured = {
  total: number;
  masked: number;
  bands: Record<string, number>;
  size: [number, number];
  reference: [number, number];
};

async function measure(page: Page, f: Family, theme: Theme): Promise<Measured> {
  const base = ref(f.id, theme);
  const meta = JSON.parse(fs.readFileSync(`${base}.json`, "utf8")) as {
    cellWidth: number;
  };
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: f.id, theme, w: String(f.width), density: "comfortable", pointer: "fine", cw: String(meta.cellWidth) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(async () => {
    await document.fonts.ready;
  });
  // The anchored overlays settle their presentation over two frames and remount their children once.
  await page.waitForTimeout(400);
  const frame = page.locator('[data-frame="stage"]');
  const info = await page.evaluate(() => {
    const el = document.querySelector('[data-frame="stage"]')!;
    const box = el.getBoundingClientRect();
    const rel = (e: Element) => {
      const r = e.getBoundingClientRect();
      return {
        x: r.left - box.left,
        y: r.top - box.top,
        w: r.width,
        h: r.height,
      };
    };
    const masks = [...el.querySelectorAll("svg.lucide")].map(rel);
    const bands: {
      name: string;
      x: number;
      y: number;
      w: number;
      h: number;
    }[] = [];
    const push = (name: string, e: Element | null) => {
      if (e) bands.push({ name, ...rel(e) });
    };
    push("top-bar", el.querySelector('[data-slot="shell-top-bar"]'));
    // The panel's own chrome: a 16px ring inside its edge (its content is the consumer's page).
    const panel = el.querySelector('[data-slot="shell-panel"]');
    if (panel) {
      const r = rel(panel);
      const t = 16;
      bands.push(
        { name: "panel-edge", x: r.x, y: r.y, w: r.w, h: t },
        { name: "panel-edge", x: r.x, y: r.y + r.h - t, w: r.w, h: t },
        { name: "panel-edge", x: r.x, y: r.y + t, w: t, h: r.h - 2 * t },
        {
          name: "panel-edge",
          x: r.x + r.w - t,
          y: r.y + t,
          w: t,
          h: r.h - 2 * t,
        },
      );
    }
    for (const n of ["shell-menu", "shell-rail", "shell-drawer"]) {
      const e = [...el.querySelectorAll(`[data-slot="${n}"]`)].find(
        (x) => x.getBoundingClientRect().width > 0,
      );
      push(n.replace("shell-", ""), e ?? null);
    }
    return { masks, bands };
  });
  const actualBuf = await frame.screenshot(SCREENSHOT_OPTIONS);
  const out = path.join(VISUAL_DIR, "out", SLUG);
  fs.mkdirSync(out, { recursive: true });
  const stem = path.join(out, `${f.id}.${theme}.${f.width}`);
  fs.writeFileSync(`${stem}.actual.png`, actualBuf);
  fs.copyFileSync(`${base}.png`, `${stem}.reference.png`);
  let actual: PNG = PNG.sync.read(actualBuf);
  let reference: PNG = PNG.sync.read(fs.readFileSync(`${base}.png`));
  const size: [number, number] = [actual.width, actual.height];
  const refSize: [number, number] = [reference.width, reference.height];
  const w = Math.min(actual.width, reference.width);
  const h = Math.min(actual.height, reference.height);
  actual = crop(actual, { x: 0, y: 0, w, h });
  reference = crop(reference, { x: 0, y: 0, w, h });
  paint(actual, info.masks);
  paint(reference, info.masks);
  const diff = new PNG({ width: w, height: h });
  const total = pixelmatch(reference.data, actual.data, diff.data, w, h, {
    threshold: PIXEL_THRESHOLD,
    includeAA: true,
  });
  fs.writeFileSync(`${stem}.diff.png`, PNG.sync.write(diff));
  const bands: Record<string, number> = {};
  for (const b of info.bands)
    bands[b.name] =
      (bands[b.name] ?? 0) + count(crop(reference, b), crop(actual, b));
  const masked = info.masks.reduce(
    (n, m) => n + Math.ceil(m.w) * Math.ceil(m.h),
    0,
  );
  const measured = { total, masked, bands, size, reference: refSize };
  fs.writeFileSync(`${stem}.json`, JSON.stringify(measured, null, 2));
  return measured;
}

// Ceilings live on the frame states' knownSpecDefect (shell.states.tsx) so `npm run visual:debt` lists them.
const defectOf = (id: string) =>
  readManifest()[SLUG]?.find((s) => s.id === id)?.knownSpecDefect ?? null;
// Regions that must match the specimen exactly (at most the noise floor).
const EXACT: Record<string, string[]> = {
  "frame-wide": ["menu", "panel-edge"],
  "frame-mid": ["rail", "panel-edge"],
  "frame-mid-flyout": [],
  "frame-narrow": ["panel-edge"],
  "frame-narrow-drawer": [],
};

test.describe("shell visual (specimen frame)", () => {
  for (const f of FAMILIES) {
    for (const theme of THEMES) {
      test(`${f.id} [${theme}, ${f.width}px]`, async ({
        browser,
      }, testInfo) => {
        await captureSpecimen(browser, theme);
        const context = await browser.newContext({
          ...testInfo.project.use,
          viewport: { width: f.width + 64, height: 900 },
        });
        const page = await context.newPage();
        try {
          const m = await measure(page, f, theme);
          const known = defectOf(f.id);
          const ceiling = known
            ? knownCeiling(known, theme, f.width)
            : NOISE_FLOOR_PIXELS;
          const line = `${f.id} ${theme} ${f.width}: ${m.total} px differ (ceiling ${ceiling}), masked ${m.masked}, bands ${JSON.stringify(m.bands)}, size ${m.size.join("x")} vs ${m.reference.join("x")}`;
          testInfo.annotations.push({ type: "visual", description: line });
          console.log(`VISUAL ${line}`);
          expect(m.size, "size").toEqual(m.reference);
          expect(m.total, line).toBeLessThanOrEqual(ceiling);
          for (const band of EXACT[f.id] ?? []) {
            // The menu Search chip is the real kbd (see the state's known spec defect): at most 72 px.
            const allowed = band === "menu" ? 72 : NOISE_FLOOR_PIXELS;
            expect(
              m.bands[band] ?? 0,
              `${f.id} ${theme}: ${band} must match the specimen (${line})`,
            ).toBeLessThanOrEqual(allowed);
          }
        } finally {
          await context.close();
        }
      });
    }
  }
});
