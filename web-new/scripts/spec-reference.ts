// Captures reference screenshots of every component state from the design-system specimen page.
//
//   npm run spec:reference                 all components, only what is missing or stale
//   npm run spec:reference -- icon kbd     only these components
//   npm run spec:reference -- --force      recapture even if cached
//   npm run spec:reference -- --rebuild    rebuild the specimen page first
//   npm run spec:reference -- --check      capture nothing; exit 1 if any reference is missing
//
// Reads the spec repo, never writes to it: the specimen builder runs from a copy under
// .visual/ds (spec/ is symlinked read-only). See CONTRIBUTING.md, "Reference capture".
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import type { AddressInfo } from "node:net";
import path from "node:path";

import { chromium, type Page } from "@playwright/test";

import {
  CHROMIUM_ARGS,
  COARSE_CONTEXT_OPTIONS,
  CONTEXT_OPTIONS,
  SCREENSHOT_OPTIONS,
} from "../e2e/support/chromium";
import {
  referencePaths,
  VISUAL_DIR,
  type ManifestState,
} from "../e2e/support/manifest";
import { buildManifest } from "./lib/load-states";

const args = process.argv.slice(2);
const flags = new Set(args.filter((a) => a.startsWith("--")));
const slugs = args.filter((a) => !a.startsWith("--"));
const FORCE = flags.has("--force");
const REBUILD = flags.has("--rebuild");
const CHECK = flags.has("--check");

const DS_DIR = path.resolve(
  process.cwd(),
  process.env.KURRA_DS_DIR ?? "../../kurra-design-system/design-system",
);
const DS_WORK = path.join(VISUAL_DIR, "ds");
const SPECIMEN = path.join(DS_WORK, "dist", "component-spec.html");
const FONTS = [
  ["geist", ["400", "500", "600"]],
  ["geist-mono", ["400", "500"]],
] as const;

const log = (m: string) => console.log(`spec:reference ${m}`);
const die = (m: string): never => {
  console.error(`spec:reference ERROR ${m}`);
  process.exit(1);
};

// ---------- 0. inputs ----------
if (!fs.existsSync(path.join(DS_DIR, "spec", "tokens.css"))) {
  die(
    `design-system spec not found at ${DS_DIR}. Set KURRA_DS_DIR to the design-system directory.`,
  );
}
{
  const upstream = fs.readFileSync(
    path.join(DS_DIR, "spec", "tokens.css"),
    "utf8",
  );
  const local = fs.readFileSync(path.resolve("src/styles/tokens.css"), "utf8");
  if (upstream !== local) {
    die(
      "src/styles/tokens.css differs from the spec's tokens.css. The spec branch is upstream: copy it over and rerun.",
    );
  }
}

// ---------- 1. specimen build (from a copy; the spec repo stays untouched) ----------
function newestMtime(dir: string): number {
  let newest = 0;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.name === "briefs") continue;
    const p = path.join(dir, entry.name);
    newest = Math.max(
      newest,
      entry.isDirectory() ? newestMtime(p) : fs.statSync(p).mtimeMs,
    );
  }
  return newest;
}

function buildSpecimen() {
  const stale =
    !fs.existsSync(SPECIMEN) ||
    fs.statSync(SPECIMEN).mtimeMs <
      Math.max(
        newestMtime(path.join(DS_DIR, "spec")),
        fs.statSync(path.join(DS_DIR, "build", "build.js")).mtimeMs,
      );
  if (!stale && !REBUILD) return;
  log("building the specimen page under .visual/ds (spec is read-only)");
  const build = path.join(DS_WORK, "build");
  fs.mkdirSync(build, { recursive: true });
  for (const f of ["build.js", "template.html", "package.json"])
    fs.copyFileSync(path.join(DS_DIR, "build", f), path.join(build, f));
  const specLink = path.join(DS_WORK, "spec");
  if (!fs.existsSync(specLink))
    fs.symlinkSync(path.join(DS_DIR, "spec"), specLink);
  if (!fs.existsSync(path.join(build, "node_modules"))) {
    const shared = path.join(DS_DIR, "build", "node_modules");
    if (fs.existsSync(shared))
      fs.symlinkSync(shared, path.join(build, "node_modules"));
    else
      execFileSync("npm", ["install", "--no-audit", "--no-fund", "--silent"], {
        cwd: build,
        stdio: "inherit",
      });
  }
  execFileSync("node", ["build.js"], {
    cwd: build,
    stdio: ["ignore", "ignore", "inherit"],
  });
}

// ---------- 2. fonts: the same fontsource files the harness uses ----------
function fontCss(): string {
  let css = "";
  for (const [pkg, weights] of FONTS) {
    for (const w of weights) {
      const file = path.resolve("node_modules", "@fontsource", pkg, `${w}.css`);
      css +=
        fs
          .readFileSync(file, "utf8")
          .replaceAll("url(./files/", `url(/__fonts__/${pkg}/files/`) + "\n";
    }
  }
  return css;
}

// ---------- 3. static server ----------
function serve(): Promise<{ url: string; close: () => void }> {
  const server = http.createServer((req, res) => {
    const url = decodeURIComponent((req.url ?? "/").split("?")[0] ?? "/");
    let file: string | null = null;
    if (url === "/component-spec.html") file = SPECIMEN;
    const m = /^\/__fonts__\/([^/]+)\/files\/([^/]+)$/.exec(url);
    if (m?.[1] && m[2])
      file = path.resolve("node_modules", "@fontsource", m[1], "files", m[2]);
    if (!file || !fs.existsSync(file)) {
      res.writeHead(404).end();
      return;
    }
    const type = file.endsWith(".woff2")
      ? "font/woff2"
      : file.endsWith(".woff")
        ? "font/woff"
        : "text/html; charset=utf-8";
    res.writeHead(200, { "content-type": type, "cache-control": "no-store" });
    fs.createReadStream(file).pipe(res);
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address() as AddressInfo;
      resolve({ url: `http://127.0.0.1:${port}`, close: () => server.close() });
    });
  });
}

// ---------- 4. jobs ----------
type Job = {
  slug: string;
  state: ManifestState;
  theme: "light" | "dark";
  width: number;
};

function pending(jobs: Job[]): Job[] {
  if (FORCE) return jobs;
  const specimenTime = fs.existsSync(SPECIMEN)
    ? fs.statSync(SPECIMEN).mtimeMs
    : Infinity;
  return jobs.filter(({ slug, state, theme, width }) => {
    const { png, json } = referencePaths(slug, state.id, theme, width);
    if (!fs.existsSync(png) || !fs.existsSync(json)) return true;
    const meta = JSON.parse(fs.readFileSync(json, "utf8")) as {
      label?: string;
    };
    return (
      fs.statSync(png).mtimeMs < specimenTime || meta.label !== state.label
    );
  });
}

// ---------- 5. in-page helpers (run inside the specimen page) ----------
const PAGE_SETUP_CSS = `
.hero,.ctl,.layout{display:none!important}
#ref-root{margin:0;padding:0;width:max-content}
#ref-root>article{display:none;margin:0}
#ref-root>article.ref-current{display:grid}
#ref-root .cmp{padding:0!important;border:0!important;gap:0!important}
#ref-root .cmp-h,#ref-root .viol,#ref-root .top-rules{display:none!important}
#ref-root .stage-wrap{max-width:none!important;flex:none}
`;

async function prepareArticle(
  page: Page,
  slug: string,
  width: number,
): Promise<boolean> {
  const ok = await page.evaluate(
    ({ slug: s, width: w, css }) => {
      if (!document.getElementById("ref-style")) {
        const st = document.createElement("style");
        st.id = "ref-style";
        st.textContent = css;
        document.head.appendChild(st);
      }
      let root = document.getElementById("ref-root");
      if (!root) {
        root = document.createElement("div");
        root.id = "ref-root";
        document.body.appendChild(root);
      }
      const art = document.getElementById(`c-${s}`);
      if (!art) return false;
      root
        .querySelectorAll(":scope > article.ref-current")
        .forEach((a) => a.classList.remove("ref-current"));
      root.appendChild(art);
      art.classList.add("ref-current");
      art.querySelectorAll<HTMLElement>(".stage-wrap").forEach((wrap) => {
        wrap.style.width = `${w + 2}px`;
      });
      window.dispatchEvent(new Event("resize"));
      return true;
    },
    { slug, width, css: PAGE_SETUP_CSS },
  );
  await settle(page);
  return ok;
}

async function settle(page: Page) {
  await page.evaluate(async () => {
    await Promise.all(
      [...document.fonts].map((f) => f.load().catch(() => undefined)),
    );
    await document.fonts.ready;
    await new Promise<void>((r) =>
      requestAnimationFrame(() => requestAnimationFrame(() => r())),
    );
  });
}

async function findState(
  page: Page,
  slug: string,
  label: string,
): Promise<number> {
  return page.evaluate(
    ({ slug: s, label: l }) => {
      document
        .querySelectorAll("[data-ref-target]")
        .forEach((n) => n.removeAttribute("data-ref-target"));
      const art = document.getElementById(`c-${s}`);
      if (!art) return 0;
      const hits = [...art.querySelectorAll<HTMLElement>(".state")].filter(
        (st) => {
          const lbl = [...st.children].find((c) => c.classList.contains("lbl"));
          return (
            !!lbl && (lbl.textContent ?? "").replace(/\s+/g, " ").trim() === l
          );
        },
      );
      if (hits.length === 1) hits[0]?.setAttribute("data-ref-target", "");
      return hits.length;
    },
    { slug, label },
  );
}

/** Snap the cell to whole pixels (harness cells sit on integers) and hide the label text, box kept. */
async function alignTarget(
  page: Page,
): Promise<{ width: number; height: number; shiftX: number; shiftY: number }> {
  return page.evaluate(() => {
    const el = document.querySelector<HTMLElement>("[data-ref-target]");
    if (!el) throw new Error("no target");
    el.scrollIntoView({ block: "center", inline: "center" });
    const wrap = el.closest<HTMLElement>(".stage-wrap");
    let shiftX = 0;
    let shiftY = 0;
    if (wrap) {
      wrap.style.position = "relative";
      wrap.style.left = "0px";
      wrap.style.top = "0px";
      const r0 = el.getBoundingClientRect();
      shiftX = Math.round(r0.left) - r0.left;
      shiftY = Math.round(r0.top) - r0.top;
      wrap.style.left = `${shiftX}px`;
      wrap.style.top = `${shiftY}px`;
    }
    const lbl = [...el.children].find((c) => c.classList.contains("lbl")) as
      HTMLElement | undefined;
    if (lbl) lbl.style.visibility = "hidden";
    // Neighbouring cells can bleed a shadow or overlay into the captured box; hide them (visibility keeps layout).
    document.querySelectorAll<HTMLElement>(".state").forEach((n) => {
      if (n !== el && !el.contains(n)) n.style.visibility = "hidden";
    });
    el.style.visibility = "visible";
    const r = el.getBoundingClientRect();
    // Record the true size (3 decimals; layout is in 1/64 px, the harness snaps to that). Snapping 807.984 to 808
    // left a 29 px diff on icon's empty-state, where centered text sits on the fractional track.
    const w = Number(r.width.toFixed(3));
    const h = Number(r.height.toFixed(3));
    return { width: w, height: h, shiftX, shiftY };
  });
}

async function restoreTarget(page: Page) {
  await page.evaluate(() => {
    const el = document.querySelector<HTMLElement>("[data-ref-target]");
    const lbl =
      el &&
      ([...el.children].find((c) => c.classList.contains("lbl")) as
        HTMLElement | undefined);
    if (lbl) lbl.style.visibility = "";
    document.querySelectorAll<HTMLElement>(".state").forEach((n) => {
      n.style.visibility = "";
    });
  });
}

// ---------- 6. main ----------
const manifest = await buildManifest(slugs);
const wanted = slugs.length ? slugs : Object.keys(manifest);
const all: Job[] = wanted.flatMap((slug) =>
  (manifest[slug] ?? [])
    .filter((s) => s.visual)
    .flatMap((state) =>
      state.themes.flatMap((theme) =>
        state.widths.map((width) => ({ slug, state, theme, width })),
      ),
    ),
);

buildSpecimen();
const todo = pending(all);
log(
  `${all.length} references wanted, ${todo.length} to capture${CHECK ? " (check only)" : ""}`,
);
if (CHECK) {
  if (todo.length) {
    for (const j of todo.slice(0, 20))
      console.error(`  missing: ${j.slug}/${j.state.id}.${j.theme}.${j.width}`);
    process.exit(1);
  }
  process.exit(0);
}
if (!todo.length) process.exit(0);

const server = await serve();
const browser = await chromium.launch({ args: CHROMIUM_ARGS });
const fontStyle = fontCss();
let failures = 0;
let captured = 0;

try {
  // One page per (pointer, width): the specimen's viewport simulator reads its width from storage at load.
  const groups = new Map<string, Job[]>();
  for (const j of todo) {
    const key = `${j.state.pointer}:${j.width}`;
    groups.set(key, [...(groups.get(key) ?? []), j]);
  }
  for (const [key, jobs] of groups) {
    const [pointer, w] = key.split(":");
    const width = Number(w);
    const context = await browser.newContext({
      ...CONTEXT_OPTIONS,
      viewport: { width: 1600, height: 1000 },
      ...(pointer === "coarse" ? COARSE_CONTEXT_OPTIONS : {}),
    });
    await context.route(/fonts\.(googleapis|gstatic)\.com/, (r) => r.abort());
    await context.addInitScript(
      ({ width: ww }) => {
        localStorage.setItem(
          "kurra-spec",
          JSON.stringify({
            theme: "light",
            contrast: "normal",
            density: "comfortable",
            vp: "custom",
            w: ww,
            h: 800,
            viol: false,
          }),
        );
      },
      { width },
    );
    const page = await context.newPage();
    page.on("pageerror", (e) =>
      console.error(`  (specimen page error) ${e.message}`),
    );
    await page.goto(`${server.url}/component-spec.html`, { waitUntil: "load" });
    await page.addStyleTag({ content: fontStyle });

    const bySlug = new Map<string, Job[]>();
    for (const j of jobs)
      bySlug.set(j.slug, [...(bySlug.get(j.slug) ?? []), j]);

    for (const [slug, slugJobs] of bySlug) {
      if (!(await prepareArticle(page, slug, width))) {
        console.error(`  no article#c-${slug} in the specimen page`);
        failures += slugJobs.length;
        continue;
      }
      // theme and density are attributes on <html> and <body>, exactly what the page's own controls write
      const combos = new Set(
        slugJobs.map((j) => `${j.theme}:${j.state.density}`),
      );
      for (const combo of combos) {
        const [theme, density] = combo.split(":") as ["light" | "dark", string];
        await page.evaluate(
          ({ t, d }) => {
            document.documentElement.setAttribute("data-theme", t);
            document.body.setAttribute("data-density", d);
          },
          { t: theme, d: density },
        );
        await settle(page);
        for (const job of slugJobs.filter(
          (j) => `${j.theme}:${j.state.density}` === combo,
        )) {
          const hits = await findState(page, slug, job.state.label);
          if (hits !== 1) {
            console.error(
              `  ${slug}/${job.state.id}: label "${job.state.label}" matched ${hits} specimen states (want exactly 1)`,
            );
            failures++;
            continue;
          }
          const box = await alignTarget(page);
          const { png, json } = referencePaths(
            slug,
            job.state.id,
            theme,
            width,
          );
          fs.mkdirSync(path.dirname(png), { recursive: true });
          await page
            .locator("[data-ref-target]")
            .screenshot({ path: png, ...SCREENSHOT_OPTIONS });
          fs.writeFileSync(
            json,
            JSON.stringify(
              {
                slug,
                id: job.state.id,
                label: job.state.label,
                theme,
                width,
                density,
                pointer,
                cellWidth: box.width,
                cellHeight: box.height,
                alignShift: [box.shiftX, box.shiftY],
                capturedAt: new Date().toISOString(),
              },
              null,
              2,
            ),
          );
          await restoreTarget(page);
          captured++;
        }
      }
    }
    await context.close();
  }
} finally {
  await browser.close();
  server.close();
}

log(`captured ${captured}, failed ${failures}`);
process.exit(failures ? 1 : 0);
