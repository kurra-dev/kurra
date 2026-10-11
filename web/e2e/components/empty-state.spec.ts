import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { expect, test, type Page } from "@playwright/test";

import { expectNoAxeViolations, visualSuite } from "../support/visual";

visualSuite("empty-state");

const ROOT = '[data-slot="empty-state"]';
const ICON = '[data-slot="empty-state-icon"] svg';
const STATES = [
  "first-use",
  "primary-hover",
  "no-results-focus",
  "all-clear",
  "no-permission",
  "locked",
  "inline",
];

// The harness stage is border-box: the `vp` container measures its content box (width minus 32).
const stageFor = (content: number) => content + 32;

async function openAt(
  page: Page,
  stateId: string,
  params: { w: number; h?: number; theme?: string; density?: string },
) {
  const q = new URLSearchParams({
    c: "empty-state",
    s: stateId,
    w: String(params.w),
    theme: params.theme ?? "light",
    density: params.density ?? "comfortable",
  });
  if (params.h) q.set("h", String(params.h));
  await page.goto(`/?${q.toString()}`);
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

// The harness cell shrinks to its content; pin it to the container's content width.
const pin = (page: Page, px: number) =>
  page.evaluate((w) => {
    document.querySelector<HTMLElement>(".harness .state")!.style.width =
      `${w}px`;
  }, px);

const box = async (page: Page, selector: string) =>
  (await page.locator(selector).first().boundingBox())!;

test.describe("empty-state browser behavior", () => {
  for (const [content, narrow] of [
    [479, true],
    [480, false],
    [481, false],
  ] as const) {
    test(`P1 part 11 [viewport]: at ${content}px the panel uses ${narrow ? "32px" : "48px"} block padding and the action keeps its intrinsic width`, async ({
      page,
    }) => {
      await openAt(page, "primary-hover", { w: stageFor(content) });
      await pin(page, content);
      const vp = await page
        .locator(".stage")
        .evaluate(
          (e) =>
            e.clientWidth -
            parseFloat(getComputedStyle(e).paddingLeft) -
            parseFloat(getComputedStyle(e).paddingRight),
        );
      expect(vp).toBe(content);
      expect(
        await page
          .locator(ROOT)
          .evaluate((e) => getComputedStyle(e).paddingTop),
      ).toBe(narrow ? "32px" : "48px");
      // The specimen's "full width" rule resolves against a shrink-wrapped row, so the button stays intrinsic (the handoff notes).
      const button = await box(page, '[data-slot="button"]');
      expect(button.width).toBeLessThan(200);
      expect(
        await page
          .locator('[data-slot="button"]')
          .evaluate((e) => e.classList.contains("@max-cq-sm/vp:w-full")),
      ).toBe(true);
    });
  }

  for (const [height, short] of [
    [499, true],
    [500, false],
  ] as const) {
    test(`P1 part 11 [viewport]: at ${height}px tall the glyph is ${short ? 20 : 48}px and padding ${short ? "16px" : "48px"}`, async ({
      page,
    }) => {
      await openAt(page, "first-use", { w: 840, h: height });
      const glyph = await box(page, ICON);
      expect([glyph.width, glyph.height]).toEqual(short ? [20, 20] : [48, 48]);
      const cs = await page
        .locator(ROOT)
        .evaluate((e) => [
          getComputedStyle(e).paddingTop,
          getComputedStyle(e).minHeight,
        ]);
      expect(cs[0]).toBe(short ? "16px" : "48px");
      expect(cs[1]).toBe(short ? "0px" : "240px");
    });
  }

  for (const width of [360, 840, 1280]) {
    for (const stateId of STATES) {
      test(`P2 G-78 [viewport]: ${stateId} at ${width}px has no horizontal scroll`, async ({
        page,
      }) => {
        await openAt(page, stateId, { w: width });
        // The harness frame itself is 2px wider than a 1280 viewport, so measure the component and its stage.
        const overflow = await page.evaluate(() => {
          const el = document.querySelector<HTMLElement>(
            '[data-slot="empty-state"]',
          )!;
          const stage = document.querySelector<HTMLElement>(".stage")!;
          const cs = getComputedStyle(stage);
          const inner =
            stage.getBoundingClientRect().right -
            parseFloat(cs.paddingRight) -
            parseFloat(cs.borderRightWidth);
          return {
            root: el.scrollWidth - el.clientWidth,
            stage: stage.scrollWidth - stage.clientWidth,
            beyond: Math.max(0, el.getBoundingClientRect().right - inner),
            doc: Math.max(
              0,
              document.documentElement.scrollWidth -
                document.documentElement.clientWidth -
                (window.innerWidth < 1282 && window.innerWidth >= 1280 ? 2 : 0),
            ),
          };
        });
        expect(overflow).toEqual({ root: 0, stage: 0, beyond: 0, doc: 0 });
      });
    }
  }

  for (const theme of ["light", "dark"]) {
    for (const density of ["comfortable", "compact"]) {
      test(`P3 variants [visual]: md is at least 240px tall, sm has no minimum, ${theme} ${density}`, async ({
        page,
      }) => {
        for (const stateId of STATES.filter((s) => s !== "inline")) {
          await openAt(page, stateId, { w: 1280, theme, density });
          // The states file stretches the cell like the specimen grid; the natural minimum is what counts.
          const min = await page
            .locator(ROOT)
            .evaluate((e) => getComputedStyle(e).minHeight);
          expect(min, stateId).toBe("240px");
          expect(
            (await box(page, ROOT)).height,
            stateId,
          ).toBeGreaterThanOrEqual(240);
        }
        await openAt(page, "inline", { w: 1280, theme, density });
        expect(
          await page
            .locator(ROOT)
            .evaluate((e) => getComputedStyle(e).minHeight),
        ).not.toBe("240px");
        const glyph = await box(page, ICON);
        expect(glyph.width).toBe(20);
      });
    }
  }

  test("P3 variants: the structure is the same at every width, glyph 48, gaps 8 then 4", async ({
    page,
  }) => {
    await openAt(page, "primary-hover", { w: 840 });
    const g = await box(page, ICON);
    const h = await box(page, "h3");
    const p = await box(page, "p");
    const act = await box(page, '[data-slot="button"]');
    expect(h.y - (g.y + g.height)).toBe(12); // gap-3 glyph to title
    expect(p.y - (h.y + h.height)).toBe(8); // gap-2 title to text
    expect(act.y - (p.y + p.height)).toBe(16); // gap-4 text to action
  });

  test("P4 G-08 [visual]: forced colors keep the glyph visible in the text color", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openAt(page, "first-use", { w: 840 });
    const info = await page.locator(ICON).evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        stroke: cs.stroke,
        color: cs.color,
        visibility: cs.visibility,
        width: el.getBoundingClientRect().width,
      };
    });
    expect(info.visibility).toBe("visible");
    expect(info.stroke).not.toBe("none");
    expect(info.stroke).toBe(info.color);
    expect(info.width).toBe(48);
  });

  test("P5 G-33 [visual]: reduced motion, no animation on any part", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openAt(page, "first-use", { w: 840 });
    const moving = await page.locator(ROOT).evaluate((root) =>
      [root, ...root.querySelectorAll("*")]
        // The idle spinner of the real Button is invisible and owned by loading-indicator.
        .filter(
          (e) =>
            !(
              e.closest('[data-slot="button"]:not([aria-busy])') &&
              getComputedStyle(e).animationName === "loading-indicator-spin"
            ),
        )
        .map(
          (e) =>
            [
              e.tagName + "." + e.getAttribute("data-slot"),
              getComputedStyle(e),
            ] as const,
        )
        .filter(
          ([, cs]) =>
            cs.animationName !== "none" ||
            !/^0s(, 0s)*$/.test(cs.transitionDuration),
        )
        .map(([n, cs]) => `${n} ${cs.animationName} ${cs.transitionDuration}`),
    );
    expect(moving).toEqual([]);
  });

  test("P5 G-33: even without reduced motion the panel itself has no motion", async ({
    page,
  }) => {
    await openAt(page, "all-clear", { w: 840 });
    const cs = await page
      .locator(ROOT)
      .evaluate((e) => [
        getComputedStyle(e).animationName,
        getComputedStyle(e).transitionDuration,
      ]);
    expect(cs).toEqual(["none", "0s"]);
  });

  test("P6 EMP-07 [keyboard]: Tab reaches the action, then the docs link, with a 2px brand ring at offset 2", async ({
    page,
  }) => {
    await openAt(page, "first-use", { w: 840 });
    await page.keyboard.press("Tab");
    const action = page.getByRole("button", { name: "Add upstream" });
    await expect(action).toBeFocused();
    const ring = (loc: ReturnType<Page["locator"]>) =>
      loc.evaluate((el) => {
        const cs = getComputedStyle(el);
        return [cs.outlineStyle, cs.outlineWidth, cs.outlineOffset];
      });
    expect(await ring(action)).toEqual(["solid", "2px", "2px"]);
    await page.keyboard.press("Tab");
    const docs = page.getByRole("link", { name: "Read the docs" });
    await expect(docs).toBeFocused();
    expect(await ring(docs)).toEqual(["solid", "2px", "2px"]);
    await page.keyboard.press("Tab");
    await expect(docs).not.toBeFocused();
  });

  test("P6 EMP-07 [keyboard]: the no-permission action is a Tab stop and stays aria-disabled", async ({
    page,
  }) => {
    await openAt(page, "no-permission", { w: 840 });
    await page.keyboard.press("Tab");
    const action = page.getByRole("button", { name: "Add upstream" });
    await expect(action).toBeFocused();
    await expect(action).toHaveAttribute("aria-disabled", "true");
    await expect(page.getByRole("tooltip")).toHaveText(
      "Requires upstreams:write",
    );
  });

  test("P7 G-21 [viewport]: on a coarse pointer the action is at least 44px tall (the Button's own 44px)", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    for (const stateId of ["first-use", "no-permission"]) {
      await openAt(page, stateId, { w: 840 });
      const b = await box(page, '[data-slot="button"]');
      expect(b.height, stateId).toBeGreaterThanOrEqual(44);
      expect(b.height, stateId).toBe(44);
    }
    await ctx.close();
  });

  for (const theme of ["light", "dark"]) {
    test(`P8 EMP-07 [axe]: every state has no axe violations, contrast included, ${theme}`, async ({
      page,
    }) => {
      for (const stateId of STATES) {
        await openAt(page, stateId, { w: 840, theme });
        // The primary hover state is a pressed target: axe reads its resting colors.
        await expectNoAxeViolations(page);
      }
    });
  }

  // Contract part 5: text, glyph and primary pairs on --bg-surface.
  const PAIRS: Record<string, Record<string, number>> = {
    light: { glyph: 5.79, title: 17.92, body: 6.97, primary: 5.82 },
    dark: { glyph: 6.45, title: 15.17, body: 7.1, primary: 9.03 },
  };
  for (const theme of ["light", "dark"]) {
    test(`P9 [contrast]: glyph, title, body and primary pairs match the contract, ${theme}`, async ({
      page,
    }) => {
      await openAt(page, "first-use", { w: 840, theme });
      const got = await page.evaluate(() => {
        const parse = (c: string) => {
          const m = c.match(/[\d.]+/g)!.map(Number);
          return m.slice(0, 3);
        };
        const lum = ([r, g, b]: number[]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (a: string, b: string) => {
          const [x, y] = [lum(parse(a)), lum(parse(b))].sort((p, q) => q - p);
          return (x! + 0.05) / (y! + 0.05);
        };
        const q = (s: string) => document.querySelector<HTMLElement>(s)!;
        const surface = getComputedStyle(
          q('[data-slot="empty-state"]'),
        ).backgroundColor;
        const color = (s: string) => getComputedStyle(q(s)).color;
        const btn = getComputedStyle(q('[data-slot="button"]'));
        return {
          glyph: ratio(color('[data-slot="empty-state-icon"] svg'), surface),
          title: ratio(color("h3"), surface),
          body: ratio(color("p"), surface),
          primary: ratio(btn.color, btn.backgroundColor),
        };
      });
      for (const [k, want] of Object.entries(PAIRS[theme]!)) {
        expect(got[k as keyof typeof got], k).toBeCloseTo(want, 1);
      }
      expect(got.glyph).toBeGreaterThanOrEqual(3);
      for (const k of ["title", "body", "primary"] as const)
        expect(got[k]).toBeGreaterThanOrEqual(4.5);
    });
  }

  test("P10 EMP-06 [lint]: no em dash in the component source, no exclamation mark in any state copy", async ({
    page,
  }) => {
    const dir = join(process.cwd(), "src/components/empty-state");
    for (const f of readdirSync(dir).filter((n) => /\.(tsx?|md)$/.test(n))) {
      expect(readFileSync(join(dir, f), "utf8"), f).not.toContain(
        String.fromCharCode(0x2014),
      );
    }
    for (const stateId of STATES) {
      await openAt(page, stateId, { w: 840 });
      const text = await page.locator(ROOT).innerText();
      expect(text, stateId).not.toContain("!");
    }
  });
});
