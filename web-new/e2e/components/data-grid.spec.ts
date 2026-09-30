import fs from "node:fs";
import path from "node:path";

import { expect, test, type Browser } from "@playwright/test";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { DEFECTS } from "../../src/components/data-grid/data-grid.defects";
import { referencePaths } from "../support/manifest";
import { expectMatchesSpec, visualSuite, type Theme } from "../support/visual";

visualSuite("data-grid");

// The specimen draws its grids in ~400px cells. GRD-07 makes anything under 720 the table form, so the grid form is
// compared against the same specimen HTML recaptured in a single full-width column (`.x-data1-cols` set to 1fr).
const SPECIMEN = path.resolve(".visual/ds/dist/component-spec.html");
const HOST = "http://specimen.test";
const WIDTHS = [840, 1280];
const THEMES: Theme[] = ["light", "dark"];

type Wide = {
  id: string;
  label: string;
  interaction?: "active";
  /** Specimen selectors removed before the capture (the state renders only the matching part). */
  hide?: string;
};
const WIDE: Wide[] = [
  {
    id: "matrix-grid-wide",
    label: "matrix grid: arrow keys move, Space toggles (script-driven)",
  },
  {
    id: "selection-grid-wide",
    label: "selection grid: range, resize, chooser",
    interaction: "active",
  },
  {
    id: "selection-grid-only-wide",
    label: "selection grid: range, resize, chooser",
    interaction: "active",
    hide: ".x-data1-pop",
  },
  {
    id: "chooser-wide",
    label: "selection grid: range, resize, chooser",
    hide: ".x-data1-grid, .x-data1-gstat",
  },
  { id: "editing-cell-wide", label: "editing cell" },
];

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
          .replaceAll("url(./files/", `url(${HOST}/__fonts__/${pkg}/files/`) +
        "\n";
  return css;
}

async function captureWide(
  browser: Browser,
  spec: Wide,
  theme: Theme,
  width: number,
) {
  const context = await browser.newContext({
    ...CONTEXT_OPTIONS,
    viewport: { width: 1600, height: 1000 },
  });
  await context.route(`${HOST}/**`, async (route) => {
    const url = new URL(route.request().url());
    const font = /^\/__fonts__\/([^/]+)\/files\/([^/]+)$/.exec(url.pathname);
    if (url.pathname === "/component-spec.html")
      return route.fulfill({ path: SPECIMEN, contentType: "text/html" });
    if (font?.[1] && font[2])
      return route.fulfill({
        path: path.resolve(
          "node_modules",
          "@fontsource",
          font[1],
          "files",
          font[2],
        ),
      });
    return route.abort();
  });
  await context.route(/fonts\.(googleapis|gstatic)\.com/, (r) => r.abort());
  await context.addInitScript(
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
  const page = await context.newPage();
  await page.goto(`${HOST}/component-spec.html`, { waitUntil: "load" });
  await page.addStyleTag({ content: fontCss() });
  await page.evaluate(
    ({ label, theme: t, w, hide }) => {
      const st = document.createElement("style");
      st.textContent = `.hero,.ctl,.layout{display:none!important}
#ref-root{margin:0;padding:0;width:max-content}
#ref-root>article{display:none;margin:0}
#ref-root>article.ref-current{display:grid}
#ref-root .cmp{padding:0!important;border:0!important;gap:0!important}
#ref-root .cmp-h,#ref-root .viol,#ref-root .top-rules{display:none!important}
#ref-root .stage-wrap{max-width:none!important;flex:none}
#ref-root .x-data1-cols{grid-template-columns:1fr!important}${
        hide
          ? `\n#ref-root ${hide
              .split(",")
              .map((h) => h.trim())
              .join(", #ref-root ")}{display:none!important}`
          : ""
      }`;
      document.head.appendChild(st);
      const root = document.createElement("div");
      root.id = "ref-root";
      document.body.appendChild(root);
      const art = document.getElementById("c-data-grid");
      if (!art) throw new Error("no article#c-data-grid");
      root.appendChild(art);
      art.classList.add("ref-current");
      art.querySelectorAll<HTMLElement>(".stage-wrap").forEach((wrap) => {
        wrap.style.width = `${w + 2}px`;
      });
      window.dispatchEvent(new Event("resize"));
      document.documentElement.setAttribute("data-theme", t);
      document.body.setAttribute("data-density", "comfortable");
      const target = [...art.querySelectorAll<HTMLElement>(".state")].find(
        (s) =>
          [...s.children].some(
            (c) =>
              c.classList.contains("lbl") &&
              (c.textContent ?? "").replace(/\s+/g, " ").trim() === label,
          ),
      );
      if (!target) throw new Error(`no state ${label}`);
      target.setAttribute("data-ref-target", "");
      const lbl = [...target.children].find((c) =>
        c.classList.contains("lbl"),
      ) as HTMLElement;
      lbl.style.visibility = "hidden";
      document.querySelectorAll<HTMLElement>(".state").forEach((n) => {
        if (n !== target && !target.contains(n)) n.style.visibility = "hidden";
      });
    },
    { label: spec.label, theme, w: width, hide: spec.hide },
  );
  await page.evaluate(async () => {
    await document.fonts.ready;
    await new Promise<void>((r) =>
      requestAnimationFrame(() => requestAnimationFrame(() => r())),
    );
  });
  const box = await page.evaluate(() => {
    const r = document
      .querySelector("[data-ref-target]")
      ?.getBoundingClientRect();
    if (!r) throw new Error("no target");
    return {
      width: Number(r.width.toFixed(3)),
      height: Number(r.height.toFixed(3)),
    };
  });
  const ref = referencePaths("data-grid", spec.id, theme, width);
  fs.mkdirSync(path.dirname(ref.png), { recursive: true });
  await page
    .locator("[data-ref-target]")
    .screenshot({ path: ref.png, ...SCREENSHOT_OPTIONS });
  fs.writeFileSync(
    ref.json,
    JSON.stringify({
      slug: "data-grid",
      id: spec.id,
      label: spec.label,
      theme,
      width,
      cellWidth: box.width,
      cellHeight: box.height,
    }),
  );
  await context.close();
}

test.describe("data-grid grid form against the specimen in one column", () => {
  for (const spec of WIDE)
    for (const theme of THEMES)
      for (const width of WIDTHS)
        test(`${spec.id} ${theme} ${width}`, async ({ browser }, testInfo) => {
          await captureWide(browser, spec, theme, width);
          const context = await browser.newContext({
            ...testInfo.project.use,
            viewport: { width: width + 64, height: 900 },
          });
          const page = await context.newPage();
          try {
            const metrics = await expectMatchesSpec(page, testInfo, {
              slug: "data-grid",
              stateId: spec.id,
              theme,
              width,
              interaction: spec.interaction ?? null,
              mask: ["svg.lucide"],
              knownSpecDefect: DEFECTS[spec.id],
            });
            expect(metrics.width).toBeGreaterThan(700);
          } finally {
            await context.close();
          }
        });
});
