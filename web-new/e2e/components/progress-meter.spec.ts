import fs from "node:fs";
import path from "node:path";

import { expect, test, type Locator, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { outPaths, VISUAL_DIR } from "../support/manifest";
import {
  expectNoAxeViolations,
  MAX_DIFF_PIXELS,
  MAX_DIFF_RATIO,
  openState,
  PIXEL_THRESHOLD,
} from "../support/visual";

const SLUG = "progress-meter";
const SPECIMEN = path.join(VISUAL_DIR, "ds", "dist", "component-spec.html");
const FONTS = [
  ["geist", ["400", "500", "600"]],
  ["geist-mono", ["400", "500"]],
] as const;

// The specimen has no `.state` cells for this component (bare sections in a grid), so the shared reference
// capture cannot be used. This suite screenshots the specimen's own meters from the built specimen page and
// compares them to the harness with the same pixelmatch settings and tolerance. The specimen grid is forced to
// one column so a meter is as wide as the stage (its own container queries key on the stage, ours on the meter).
type Spec = { id: string; sec?: string; panel?: string; meter?: string };
const COMPARED: Spec[] = [
  { id: "quota-below-80", sec: "quota, below 80%" },
  { id: "quota-warn", sec: "quota, 80 to 99%" },
  { id: "quota-reached", sec: "quota, reached (100%)" },
  { id: "quota-over", sec: "quota, over (true figure)" },
  { id: "unlimited", sec: "unlimited" },
  { id: "loading", sec: "loading (skeleton, not 0%)" },
  { id: "job-failed", sec: "job, failed" },
  { id: "live-job", panel: "live: job progress bar" },
  { id: "live-quota", panel: "live: quota meter" },
  { id: "indeterminate", panel: "indeterminate (total unknown)" },
];
const WIDTHS = [360, 560, 840, 1280];
// Glyph interiors: the specimen sprite is a stand-in for lucide (sanctioned mask). The octagon is exact.
const MASK = "svg.lucide";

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
#ref-root .x-progress-meter-grid{grid-template-columns:minmax(0,1fr)!important}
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
      const art = document.getElementById("c-progress-meter")!;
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

function specimenMeter(page: Page, s: Spec): Locator {
  const art = page.locator("#c-progress-meter");
  if (s.sec)
    return art
      .locator(`.x-progress-meter-sec:has(> h4:text-is("${s.sec}"))`)
      .locator(".x-progress-meter")
      .first();
  return art
    .locator(
      `.x-progress-meter-live:has(.x-progress-meter-sec > h4:text-is("${s.panel}"))`,
    )
    .locator("> .x-progress-meter")
    .first();
}

type Rect = { x: number; y: number; w: number; h: number };
function paint(img: PNG, rects: Rect[]): number {
  let n = 0;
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
        img.data[i] = 255;
        img.data[i + 1] = 0;
        img.data[i + 2] = 255;
        img.data[i + 3] = 255;
        n++;
      }
  return n;
}
const maskRects = (loc: Locator) =>
  loc.evaluate((el, sel) => {
    const b = el.getBoundingClientRect();
    return [...el.querySelectorAll(sel)].map((g) => {
      const r = g.getBoundingClientRect();
      return { x: r.left - b.left, y: r.top - b.top, w: r.width, h: r.height };
    });
  }, MASK);

for (const theme of ["light", "dark"] as const) {
  for (const width of WIDTHS) {
    test(`pixel match vs specimen [${theme}, ${width}px]`, async ({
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
      await ours.setViewportSize({ width: width + 64, height: 900 });
      const failures: string[] = [];
      const lines: string[] = [];
      for (const s of COMPARED) {
        const meter = specimenMeter(spec, s);
        await meter.scrollIntoViewIfNeeded();
        const box = (await meter.boundingBox())!;
        const cw =
          Math.abs(box.width - Math.round(box.width)) < 0.02
            ? Math.round(box.width)
            : Number(box.width.toFixed(3));
        const refBuf = await meter.screenshot(SCREENSHOT_OPTIONS);
        const refMasks = await maskRects(meter);
        await ours.goto(
          `/?${new URLSearchParams({ c: SLUG, s: s.id, theme, w: String(width), density: "comfortable", pointer: "fine", cw: String(cw) })}`,
        );
        await ours.waitForFunction(() => window.__KURRA_READY__ === true);
        await ours.evaluate(() => document.fonts.ready);
        const mine = ours.locator(".harness .state > :not(.lbl)").first();
        const actBuf = await mine.screenshot(SCREENSHOT_OPTIONS);
        const actMasks = await maskRects(mine);
        const out = outPaths(SLUG, s.id, theme, width);
        fs.mkdirSync(path.dirname(out.actual), { recursive: true });
        fs.writeFileSync(out.actual, actBuf);
        fs.writeFileSync(out.reference, refBuf);
        const ref = PNG.sync.read(refBuf);
        const act = PNG.sync.read(actBuf);
        if (ref.width !== act.width || ref.height !== act.height) {
          failures.push(
            `${s.id}: size ${act.width}x${act.height} vs specimen ${ref.width}x${ref.height}`,
          );
          continue;
        }
        const raw = pixelmatch(
          ref.data,
          act.data,
          undefined,
          ref.width,
          ref.height,
          { threshold: PIXEL_THRESHOLD },
        );
        paint(ref, [...refMasks, ...actMasks]);
        const masked = paint(act, [...refMasks, ...actMasks]);
        const diff = new PNG({ width: ref.width, height: ref.height });
        const n = pixelmatch(
          ref.data,
          act.data,
          diff.data,
          ref.width,
          ref.height,
          { threshold: PIXEL_THRESHOLD },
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
        if (
          n > MAX_DIFF_PIXELS ||
          n / (ref.width * ref.height) > MAX_DIFF_RATIO
        )
          failures.push(
            `${s.id}: ${n} differing px of ${ref.width * ref.height}`,
          );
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

// P8 axe: every state, both themes.
for (const theme of ["light", "dark"] as const) {
  test(`P8 PRG-02 [axe]: no violations in any state [${theme}]`, async ({
    page,
  }) => {
    for (const id of [
      ...COMPARED.map((s) => s.id),
      "job-running",
      "job-done",
    ]) {
      await openState(page, { slug: SLUG, stateId: id, theme, width: 840 });
      await expectNoAxeViolations(page);
    }
  });
}

// Browser cases for the Playwright rows a specimen screenshot cannot show. They mount a small probe
// (src/components/progress-meter/progress-meter.probe.tsx, imported through Vite) into the harness stage, so the
// container `vp`, tokens, density and pointer are the real ones.
type Probe = {
  setUsed: (n: number) => void;
  setStatus: (s: "ready" | "loading") => void;
};
declare global {
  interface Window {
    __prgProbe: Probe;
    __prgCls: number;
  }
}

async function mount(page: Page, width = 840, vp?: number) {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: "probe", w: String(width), ...(vp ? { cw: String(vp) } : {}) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => {
    window.__prgCls = 0;
    new PerformanceObserver((list) => {
      for (const e of list.getEntries() as unknown as {
        value: number;
        hadRecentInput: boolean;
      }[])
        if (!e.hadRecentInput) window.__prgCls += e.value;
    }).observe({ type: "layout-shift", buffered: false });
  });
  await page.locator('[data-probe="quota"]').waitFor();
}

/** Open a state with the meter exactly `vp` wide (the harness `cw`), like a stage of vp + 32. */
async function openAt(page: Page, stateId: string, vp: number, extra = {}) {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, w: String(vp + 32), cw: String(vp), ...extra })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

const setUsed = (page: Page, n: number) =>
  page.evaluate((v) => window.__prgProbe.setUsed(v), n);

const q = '[data-probe="quota"]';

test.describe("progress-meter browser behavior", () => {
  // P1 part 11. `vp` (the stage content box) is stage width minus 32; the meter fills it.
  for (const [vp, column] of [
    [479, true],
    [480, false],
    [719, false],
    [720, false],
  ] as const) {
    test(`P1 part 11 [viewport]: container ${vp}px, ${column ? "value under the label" : "one row"}, no horizontal scroll`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1200, height: 900 });
      await openAt(page, "quota-warn", vp);
      const m = await page.evaluate(() => {
        const root = document.querySelector<HTMLElement>(
          '[data-slot="quota-meter"]',
        )!;
        const row = root.querySelector<HTMLElement>(
          '[data-slot="progress-row"]',
        )!;
        const label = row.querySelector<HTMLElement>(
          '[data-slot="progress-label"]',
        )!;
        const value = row.querySelector<HTMLElement>(
          '[data-slot="progress-value"]',
        )!;
        return {
          width: root.getBoundingClientRect().width,
          dir: getComputedStyle(row).flexDirection,
          sameLine:
            Math.abs(
              label.getBoundingClientRect().top -
                value.getBoundingClientRect().top,
            ) < 8,
          scroll:
            document.documentElement.scrollWidth >
            document.documentElement.clientWidth,
        };
      });
      expect(m.width).toBe(vp);
      expect(m.dir).toBe(column ? "column" : "row");
      expect(m.sameLine).toBe(!column);
      expect(m.scroll).toBe(false);
    });
  }

  test("P1 part 11 [viewport]: between 480 and 719 the row wraps only when it does not fit", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1200, height: 900 });
    await openAt(page, "job-failed", 500);
    const wrapped = await page.evaluate(() => {
      const label = document.querySelector('[data-slot="progress-label"]')!;
      const value = document.querySelector('[data-slot="progress-value"]')!;
      return (
        value.getBoundingClientRect().top >
        label.getBoundingClientRect().bottom - 1
      );
    });
    expect(wrapped).toBe(false);
    await openAt(page, "job-failed", 480);
    await page.evaluate(() => {
      document.querySelector<HTMLElement>(
        '[data-slot="progress-label"]',
      )!.textContent =
        "Syncing the pypi-org index for the platform-team tenant and its mirrors";
    });
    const wrapsNow = await page.evaluate(() => {
      const label = document.querySelector('[data-slot="progress-label"]')!;
      const value = document.querySelector('[data-slot="progress-value"]')!;
      return (
        value.getBoundingClientRect().top >=
        label.getBoundingClientRect().bottom - 1
      );
    });
    expect(wrapsNow).toBe(true);
  });

  test("P1 part 11 [viewport]: 320px and a 160px container stay usable (min width 160, no scroll)", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 800 });
    await openState(page, {
      slug: SLUG,
      stateId: "quota-warn",
      width: 320 - 34,
    });
    const scroll = await page.evaluate(
      () =>
        document.documentElement.scrollWidth >
        document.documentElement.clientWidth,
    );
    expect(scroll).toBe(false);
    await page.setViewportSize({ width: 1200, height: 900 });
    await page.goto(`/?c=${SLUG}&s=quota-warn&w=400&cw=100`);
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    const w = await page.evaluate(
      () =>
        document
          .querySelector('[data-slot="quota-meter"]')!
          .getBoundingClientRect().width,
    );
    expect(w).toBe(160);
  });

  // P2 PRG-05 track geometry.
  test("P2 PRG-05 [visual]: 6px fill area, 1px edge outside (8px outer), at least 160px, fill same height", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "quota-warn" });
    const g = await page.evaluate(() => {
      const t = document.querySelector<HTMLElement>(
        '[data-slot="progress-track"]',
      )!;
      const f = document.querySelector<HTMLElement>(
        '[data-slot="progress-fill"]',
      )!;
      const cs = getComputedStyle(t);
      const tokens = getComputedStyle(document.documentElement);
      return {
        content: parseFloat(cs.height),
        outer: t.getBoundingClientRect().height,
        border: parseFloat(cs.borderTopWidth),
        boxSizing: cs.boxSizing,
        fill: f.getBoundingClientRect().height,
        width: t.getBoundingClientRect().width,
        meter: tokens.getPropertyValue("--meter-h").trim(),
        radius: cs.borderTopLeftRadius,
        pill: tokens.getPropertyValue("--radius-pill").trim(),
      };
    });
    expect(g.meter).toBe("6px");
    expect(g.content).toBe(6);
    expect(g.border).toBe(1);
    expect(g.outer).toBe(8);
    expect(g.fill).toBe(6);
    expect(g.width).toBeGreaterThanOrEqual(160);
    expect(parseFloat(g.radius)).toBeGreaterThan(3);
  });

  // P3 PRG-14 loading. Conflict recorded in the handoff notes: the specimen draws the loading bars at meter height.
  test("P3 PRG-14 [viewport]: loading height is stable and independent of the value; no fill, no 0%", async ({
    page,
  }) => {
    await openAt(page, "loading", 500);
    const h = await page.evaluate(
      () =>
        document
          .querySelector('[data-slot="quota-meter"]')!
          .getBoundingClientRect().height,
    );
    expect(h).toBe(44);
    expect(await page.locator('[data-slot="progress-fill"]').count()).toBe(0);
    expect(
      await page.locator('[data-slot="quota-meter"]').getByText(/\d+%/).count(),
    ).toBe(0);
    await mount(page, 532, 500);
    const before = await page.locator(q).boundingBox();
    await page.evaluate(() => window.__prgProbe.setStatus("loading"));
    const during = await page.locator(q).boundingBox();
    await page.evaluate(() => window.__prgProbe.setStatus("ready"));
    const after = await page.locator(q).boundingBox();
    expect(during!.height).toBe(44);
    expect(after!.height).toBe(before!.height);
  });

  test("P3 PRG-14 [viewport]: CLS stays under 0.1 and the height is constant when usage crosses 80 and 100 (status row is reserved)", async ({
    page,
  }) => {
    await mount(page, 532, 500);
    await setUsed(page, 79);
    const h0 = (await page.locator(q).boundingBox())!.height;
    await page.evaluate(() => (window.__prgCls = 0));
    for (const n of [80, 99, 100, 130, 40]) {
      await setUsed(page, n);
      await page.waitForTimeout(250);
      expect((await page.locator(q).boundingBox())!.height).toBe(h0);
    }
    expect(await page.evaluate(() => window.__prgCls)).toBeLessThanOrEqual(0.1);
  });

  // PRG-11: transform only, after mount only.
  test("PRG-11 [visual]: the fill transitions transform only, over --dur-slow, after mount", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "no-preference" });
    const page = await ctx.newPage();
    await mount(page);
    await setUsed(page, 20);
    await page.waitForTimeout(400);
    const t = await page.evaluate(() => {
      const f = document.querySelector<HTMLElement>(
        '[data-probe="quota"] [data-slot="progress-fill"]',
      )!;
      const cs = getComputedStyle(f);
      return { prop: cs.transitionProperty, dur: cs.transitionDuration };
    });
    expect(t.prop).toMatch(/^transform(, (translate|scale|rotate))*$/);
    expect(t.dur).toBe("0.18s");
    await page.evaluate(() => window.__prgProbe.setUsed(60));
    const running = await page.evaluate(() =>
      document
        .querySelector('[data-probe="quota"] [data-slot="progress-fill"]')!
        .getAnimations()
        .map((a) => (a as CSSTransition).transitionProperty),
    );
    expect(running).toEqual(["transform"]);
    await ctx.close();
  });

  test("PRG-11 [visual]: reduced motion sets the fill transition to 0ms", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "quota-warn" });
    const dur = await page.evaluate(
      () =>
        getComputedStyle(document.querySelector('[data-slot="progress-fill"]')!)
          .transitionDuration,
    );
    expect(dur).toBe("0s");
  });

  // P4 forced colors.
  test("P4 G-08 [visual]: forced colors, Highlight fill and ButtonBorder track", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "quota-warn" });
    const r = await page.evaluate(() => {
      const probe = (css: string) => {
        const el = document.createElement("i");
        el.style.cssText = css;
        document.body.appendChild(el);
        const v = getComputedStyle(el);
        const out = { bg: v.backgroundColor, border: v.borderTopColor };
        el.remove();
        return out;
      };
      const hl = probe("background:Highlight");
      const bb = probe("border:1px solid ButtonBorder");
      const fill = getComputedStyle(
        document.querySelector('[data-slot="progress-fill"]')!,
      );
      const track = getComputedStyle(
        document.querySelector('[data-slot="progress-track"]')!,
      );
      return {
        fill: fill.backgroundColor,
        hl: hl.bg,
        edge: track.borderTopColor,
        bb: bb.border,
        glyph: !!document.querySelector('[data-slot="progress-status"] svg'),
        text: document.querySelector('[data-slot="progress-status"]')!
          .textContent,
      };
    });
    expect(r.fill).toBe(r.hl);
    expect(r.edge).toBe(r.bb);
    expect(r.glyph).toBe(true);
    expect(r.text).toBe("Approaching limit");
  });

  // P5 PRG-12 reduced motion: static stripes, same box.
  test("P5 PRG-12 [visual]: reduced motion, the indeterminate fill is static stripes and the box is unchanged", async ({
    browser,
  }) => {
    const measure = async (reduced: boolean) => {
      const ctx = await browser.newContext({
        reducedMotion: reduced ? "reduce" : "no-preference",
      });
      const page = await ctx.newPage();
      await openState(page, { slug: SLUG, stateId: "indeterminate" });
      const r = await page.evaluate(() => {
        const root = document.querySelector('[data-slot="progress-bar"]')!;
        const f = document.querySelector<HTMLElement>(
          '[data-slot="progress-fill"]',
        )!;
        const cs = getComputedStyle(f);
        const b = root.getBoundingClientRect();
        return {
          box: [b.width, b.height],
          anim: cs.animationName,
          image: cs.backgroundImage,
          transform: cs.transform,
          width: f.getBoundingClientRect().width,
          track: document
            .querySelector('[data-slot="progress-track"]')!
            .getBoundingClientRect().width,
          hint: root.textContent,
        };
      });
      await ctx.close();
      return r;
    };
    const still = await measure(true);
    const moving = await measure(false);
    expect(still.anim).toBe("none");
    expect(still.image).toContain("repeating-linear-gradient");
    expect(still.transform).toBe("none");
    expect(still.width).toBe(still.track - 2);
    expect(moving.anim).toBe("progress-meter-slide");
    expect(moving.width).toBeLessThan(moving.track);
    expect(still.box).toEqual(moving.box);
    expect(still.hint).toContain("Find it in Activity when done.");
  });

  test("P5 PRG-11 [visual]: the keyframes define both from and to and use transform only", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "indeterminate" });
    const k = await page.evaluate(() => {
      for (const sheet of document.styleSheets)
        for (const rule of sheet.cssRules)
          if (
            rule instanceof CSSKeyframesRule &&
            rule.name === "progress-meter-slide"
          )
            return [...rule.cssRules].map((r) => {
              const f = r as CSSKeyframeRule;
              return [f.keyText, [...f.style].join(",")];
            });
      return null;
    });
    expect(k).toEqual([
      ["0%", "transform"],
      ["100%", "transform"],
    ]);
  });

  // P6 part 12: not in the tab order.
  test("P6 part 12 [keyboard]: the meter is not a tab stop; a Retry link is the only stop", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "quota-warn" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    expect(
      await page.evaluate(() => document.activeElement === document.body),
    ).toBe(true);
    await openState(page, { slug: SLUG, stateId: "job-failed" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(page.getByRole("button", { name: "Retry" })).toBeFocused();
    await page.keyboard.press("Tab");
    expect(
      await page.evaluate(() => document.activeElement === document.body),
    ).toBe(true);
    expect(await page.locator('[role="progressbar"][tabindex]').count()).toBe(
      0,
    );
  });

  // P7 G-21 coarse pointer: unchanged.
  test("P7 G-21 [viewport]: a coarse pointer changes nothing", async ({
    browser,
  }) => {
    const size = async (touch: boolean) => {
      const ctx = await browser.newContext({ hasTouch: touch });
      const page = await ctx.newPage();
      await openState(page, { slug: SLUG, stateId: "quota-warn" });
      const r = await page.evaluate(() => {
        const root = document.querySelector('[data-slot="quota-meter"]')!;
        const b = root.getBoundingClientRect();
        return [b.width, b.height, getComputedStyle(root).rowGap];
      });
      await ctx.close();
      return r;
    };
    expect(await size(true)).toEqual(await size(false));
  });

  // Density: compact tightens the gaps and the row type (part 5).
  test("part 5 [visual]: compact density uses gap-1 and the small type style", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "quota-warn",
      density: "compact",
    });
    const r = await page.evaluate(() => {
      const root = document.querySelector('[data-slot="quota-meter"]')!;
      const row = root.querySelector('[data-slot="progress-row"]')!;
      return [getComputedStyle(root).rowGap, getComputedStyle(row).fontSize];
    });
    expect(r).toEqual(["4px", "12px"]);
  });

  // PRG-06: announcements land in the polite role=status region, never aria-live on the bar.
  test("PRG-06 [axe]: a crossing is spoken in the shared role=status region, the bar has no aria-live", async ({
    page,
  }) => {
    await mount(page, 532, 500);
    await setUsed(page, 79);
    await setUsed(page, 83);
    await expect(
      page
        .locator('[data-probe="stack"] ~ * , [data-slot="live-region-polite"]')
        .first(),
    ).toBeAttached();
    await expect
      .poll(async () =>
        page.evaluate(() =>
          [...document.querySelectorAll('[role="status"]')]
            .map((n) => n.textContent)
            .join("|"),
        ),
      )
      .toContain("Requests at 83 percent of quota");
    expect(
      await page
        .locator("[aria-live]")
        .evaluateAll((els) =>
          els.some((e) => e.closest('[data-slot="quota-meter"]')),
        ),
    ).toBe(false);
  });

  // P9 PRG-05 contrast, from the resolved tokens.
  test("P9 PRG-05 [contrast]: fills on --bg-inset 3:1 and status text on the surface 4.5:1, both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await openState(page, { slug: SLUG, stateId: "quota-warn", theme });
      const r = await page.evaluate(() => {
        const cs = getComputedStyle(document.documentElement);
        const resolve = (name: string) => {
          const el = document.createElement("i");
          el.style.color = `var(${name})`;
          document.body.appendChild(el);
          const c = getComputedStyle(el).color;
          el.remove();
          return c;
        };
        void cs;
        const lum = (c: string) => {
          const [r, g, b] = (c.match(/[\d.]+/g) ?? [])
            .slice(0, 3)
            .map(Number)
            .map((v) => {
              const s = (v ?? 0) / 255;
              return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
            }) as [number, number, number];
          return 0.2126 * r + 0.7152 * g + 0.0722 * b;
        };
        const ratio = (a: string, b: string) => {
          const [x, y] = [lum(resolve(a)), lum(resolve(b))].sort(
            (p, q) => q - p,
          ) as [number, number];
          return (x + 0.05) / (y + 0.05);
        };
        return {
          brand: ratio("--brand", "--bg-inset"),
          warn: ratio("--verdict-quarantine", "--bg-inset"),
          block: ratio("--verdict-block", "--bg-inset"),
          warnText: ratio("--verdict-quarantine", "--bg-surface"),
          blockText: ratio("--verdict-block", "--bg-surface"),
          value: ratio("--fg-default", "--bg-surface"),
        };
      });
      for (const k of ["brand", "warn", "block"] as const)
        expect(r[k], `${theme} fill ${k}`).toBeGreaterThanOrEqual(3);
      for (const k of ["warnText", "blockText", "value"] as const)
        expect(r[k], `${theme} ${k}`).toBeGreaterThanOrEqual(4.5);
    }
  });

  // P10 PRG-05: no width or height animation anywhere in the component's stylesheet or classes.
  test("P10 PRG-05 [lint]: no width or height transition on the fill or track", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "quota-warn" });
    const props = await page.evaluate(() =>
      ["progress-fill", "progress-track"].map(
        (s) =>
          getComputedStyle(document.querySelector(`[data-slot="${s}"]`)!)
            .transitionProperty,
      ),
    );
    expect(props[0]).toMatch(/^transform(, (translate|scale|rotate))*$/);
    expect(props[1]).toMatch(/^(all|none)$/);
    expect(
      await page.evaluate(
        () =>
          getComputedStyle(
            document.querySelector('[data-slot="progress-track"]')!,
          ).transitionDuration,
      ),
    ).toBe("0s");
  });
});
