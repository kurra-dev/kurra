import fs from "node:fs";

import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
  type Theme,
} from "../support/visual";

visualSuite("timeline");

const SLUG = "timeline";
// The harness cell shrinks to its content: pin it to the stage content box, as the specimen's grid does.
async function open(
  page: Page,
  stateId: string,
  opts: { width?: number; theme?: Theme; density?: string } = {},
) {
  await openState(page, { slug: SLUG, stateId, ...opts });
  await page.evaluate(
    (w) => {
      document.querySelector<HTMLElement>(".harness .state")!.style.width =
        `${w}px`;
    },
    (opts.width ?? 840) - 32,
  );
}
const stageFor = (container: number) => container + 32;

const box = async (loc: ReturnType<Page["locator"]>) => {
  const b = await loc.boundingBox();
  if (!b) throw new Error("no box");
  return b;
};
const slot = (page: Page, name: string) =>
  page.locator(`[data-slot="${name}"]`);

test.describe("timeline browser behavior", () => {
  test("P1 TML-07 [viewport]: the time sits right of the text from 720 and under it below, at 479, 480, 719 and 720", async ({
    page,
  }) => {
    for (const container of [479, 480, 719, 720]) {
      await open(page, "page-of-25", { width: stageFor(container) });
      const text = await box(slot(page, "timeline-text").first());
      const time = await box(slot(page, "timeline-time").first());
      const line = await box(slot(page, "timeline-line").first());
      if (container >= 720) {
        expect(time.y, `time on the first line at ${container}`).toBeLessThan(
          text.y + text.height,
        );
        expect(
          time.x + time.width,
          `time right-aligned at ${container}`,
        ).toBeCloseTo(line.x + line.width, 0);
      } else {
        expect(
          time.y,
          `time under the text at ${container}`,
        ).toBeGreaterThanOrEqual(text.y + text.height - 1);
        expect(time.x, `time left-aligned at ${container}`).toBeCloseTo(
          text.x,
          0,
        );
      }
    }
  });

  test("P1 TML-07 [viewport]: the details indent stays disc plus 12px (the specimen shows it at 360; the contract's under 480 drop is a spec conflict)", async ({
    page,
  }) => {
    for (const container of [328, 479, 480, 719, 720]) {
      await open(page, "default-expanded-new-focus", {
        width: stageFor(container),
      });
      const li = await box(slot(page, "timeline-event").nth(1));
      const panel = await box(slot(page, "timeline-details").first());
      expect(panel.x - li.x, `indent at ${container}`).toBe(36);
    }
  });

  test("P2 G-78 [viewport]: no horizontal scroll from 320x568 to 2560x1080", async ({
    page,
  }) => {
    for (const [w, h] of [
      [320, 568],
      [360, 640],
      [768, 1024],
      [1280, 800],
      [1920, 1080],
      [2560, 1080],
    ] as const) {
      await page.setViewportSize({ width: w, height: h });
      // The harness stage adds a 2px border around its width, so the stage is 2px narrower than the viewport.
      await open(page, "page-of-25", { width: w - 2 });
      const overflow = await page.evaluate(() => ({
        doc: document.documentElement.scrollWidth - window.innerWidth,
        root:
          document.querySelector<HTMLElement>('[data-slot="timeline"]')!
            .scrollWidth -
          document.querySelector<HTMLElement>('[data-slot="timeline"]')!
            .clientWidth,
      }));
      expect(overflow.doc, `document at ${w}`).toBeLessThanOrEqual(0);
      expect(overflow.root, `timeline at ${w}`).toBeLessThanOrEqual(0);
    }
  });

  test("P3 [visual]: the disc is 24px and a circle, in both densities, and events are at least 32px apart (G-85)", async ({
    page,
  }) => {
    for (const density of ["comfortable", "compact"]) {
      await open(page, "page-of-25", { density });
      const discs = slot(page, "timeline-glyph");
      const n = await discs.count();
      for (let i = 0; i < n; i++) {
        const b = await box(discs.nth(i));
        expect([b.width, b.height]).toEqual([24, 24]);
      }
      const radius = await discs
        .first()
        .evaluate((el) => parseFloat(getComputedStyle(el).borderTopLeftRadius));
      expect(radius).toBeGreaterThanOrEqual(12);
      const events = slot(page, "timeline-event");
      const tops: number[] = [];
      for (let i = 0; i < 6; i++) tops.push((await box(events.nth(i))).y);
      for (let i = 1; i < tops.length; i++)
        expect(
          tops[i]! - tops[i - 1]!,
          `${density} row ${i}`,
        ).toBeGreaterThanOrEqual(32);
    }
  });

  test("P4 G-08 [visual]: forced colors keep the rail in CanvasText and the glyph and verdict word visible", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "default-expanded-new-focus");
    const res = await page.evaluate(() => {
      const probe = document.createElement("i");
      probe.style.color = "CanvasText";
      document.body.append(probe);
      const canvasText = getComputedStyle(probe).color;
      probe.remove();
      const ev = document.querySelector('[data-slot="timeline-event"]')!;
      const rail = getComputedStyle(
        document.querySelectorAll('[data-slot="timeline-event"]')[1]!,
        "::before",
      ).backgroundColor;
      const glyph = ev.querySelector('[data-slot="timeline-glyph"] svg')!;
      const word = ev.querySelector('[data-slot="verdict-pill-label"]')!;
      const g = glyph.getBoundingClientRect();
      const w = word.getBoundingClientRect();
      return {
        canvasText,
        rail,
        glyph: [g.width, g.height],
        word: [w.width, w.height],
        text: word.textContent,
      };
    });
    expect(res.rail).toBe(res.canvasText);
    expect(res.glyph).toEqual([12, 12]);
    expect(res.word[0]).toBeGreaterThan(0);
    expect(res.text).toBe("Allowed");
  });

  test("P5 G-32 [visual]: a live insert flashes for 200ms, and not under reduced motion", async ({
    browser,
  }) => {
    for (const reduced of [false, true]) {
      const context = await browser.newContext({
        reducedMotion: reduced ? "reduce" : "no-preference",
        locale: "en-US",
        timezoneId: "UTC",
      });
      const page = await context.newPage();
      await open(page, "live-demo");
      expect(await page.locator("[data-flash]").count()).toBe(0);
      await page.getByRole("button", { name: "Add event" }).click();
      const flashed = page.locator(
        "[data-flash] > [data-slot='timeline-body']",
      );
      await expect(flashed).toHaveCount(reduced ? 0 : 1);
      if (!reduced) {
        const anim = await flashed.evaluate((el) => {
          const cs = getComputedStyle(el);
          return [cs.animationName, cs.animationDuration];
        });
        expect(anim).toEqual(["timeline-flash", "0.2s"]);
      } else {
        // Reduced motion: the attribute is never set, and --dur-flash is 0.
        const dur = await page.evaluate(() =>
          getComputedStyle(document.documentElement)
            .getPropertyValue("--dur-flash")
            .trim(),
        );
        expect(dur).toBe("0ms");
      }
      await context.close();
    }
  });

  test("P6 TML-06 [keyboard]: Tab visits time and disclosure in DOM order, each with a 2px brand ring", async ({
    page,
  }) => {
    await open(page, "default-expanded-new-focus");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const order: string[] = [];
    const rings: string[] = [];
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press("Tab");
      const info = await page.evaluate(() => {
        const el = document.activeElement!;
        const cs = getComputedStyle(el);
        return {
          tag: el.tagName,
          text: el.textContent ?? "",
          ring: `${cs.outlineStyle} ${cs.outlineWidth}`,
        };
      });
      order.push(info.tag === "TIME" ? "time" : info.text.trim());
      rings.push(info.ring);
    }
    expect(order.slice(0, 7)).toEqual([
      "time",
      "time",
      "Details",
      "time",
      "Details",
      "time",
      "Load more",
    ]);
    for (const r of rings.slice(0, 7)) expect(r).toBe("solid 2px");
  });

  test("P6 TML-02 [keyboard]: a page of 25 events adds 25 tab stops for the times", async ({
    page,
  }) => {
    await open(page, "page-of-25");
    const tabbable = await page.evaluate(
      () => document.querySelectorAll("time[tabindex='0']").length,
    );
    expect(tabbable).toBe(25);
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(page.locator("time").first()).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveText("2026-09-29 11:14:00Z");
  });

  test("P7 TML-06, G-21 [viewport]: the disclosure is 44px on a coarse pointer and 24px on a fine one", async ({
    browser,
  }) => {
    const size = async (touch: boolean) => {
      const context = await browser.newContext(touch ? { hasTouch: true } : {});
      const page = await context.newPage();
      await page.goto(
        `/?c=${SLUG}&s=default-expanded-new-focus&theme=light&w=840&density=comfortable${touch ? "&pointer=coarse" : ""}`,
      );
      await page.waitForFunction(() => window.__KURRA_READY__ === true);
      const b = await box(slot(page, "timeline-disclosure").first());
      await context.close();
      return b.height;
    };
    expect(await size(false)).toBe(24);
    expect(await size(true)).toBeGreaterThanOrEqual(44);
  });

  test("CC-42 [viewport]: the pending Load more button keeps its size", async ({
    page,
  }) => {
    await open(page, "load-more-pending");
    const btn = slot(page, "timeline-load-more").getByRole("button");
    const before = await box(btn);
    await btn.click();
    await expect(btn).toHaveAttribute("data-loading", "");
    const after = await box(btn);
    expect([after.width, after.height]).toEqual([before.width, before.height]);
  });

  test("P8 TML-01, TML-06 [axe]: no violations in both themes, collapsed, expanded and with a full page", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "page-of-25", { theme });
      await expectNoAxeViolations(page);
      await slot(page, "timeline-disclosure").first().click();
      await expectNoAxeViolations(page);
    }
  });

  test("P9 [contrast]: text, time, neutral glyph and verdict glyphs meet 4.5:1 (3:1 for the glyph)", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "page-of-25", { theme });
      const pairs = await page.evaluate(() => {
        const px = (color: string) => {
          const c = document.createElement("canvas");
          c.width = c.height = 1;
          const g = c.getContext("2d")!;
          g.fillStyle = color;
          g.fillRect(0, 0, 1, 1);
          return [...g.getImageData(0, 0, 1, 1).data.slice(0, 3)];
        };
        const lum = ([r, g, b]: number[]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (a: string, b: string) => {
          const [x, y] = [lum(px(a)), lum(px(b))];
          return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
        };
        const cs = (el: Element) => getComputedStyle(el);
        const probe = document.createElement("i");
        probe.style.background = "var(--bg-surface)";
        document.body.append(probe);
        const surface = cs(probe).backgroundColor;
        probe.remove();
        const events = [
          ...document.querySelectorAll('[data-slot="timeline-event"]'),
        ];
        const out: Record<string, number> = {};
        const text = events[0]!.querySelector('[data-slot="timeline-text"]')!;
        const time = events[0]!.querySelector("time")!;
        const glyphOf = (e: Element) =>
          e.querySelector('[data-slot="timeline-glyph"]')!;
        out.text = ratio(cs(text).color, surface);
        out.time = ratio(cs(time).color, surface);
        for (const [i, name] of [
          [0, "allowed"],
          [2, "quarantined"],
          [4, "blocked"],
          [1, "neutral"],
        ] as const) {
          const g = glyphOf(events[i]!);
          out[name] = ratio(cs(g).color, cs(g).backgroundColor);
        }
        return out;
      });
      expect(pairs.text, `${theme} text`).toBeGreaterThanOrEqual(4.5);
      expect(pairs.time, `${theme} time`).toBeGreaterThanOrEqual(4.5);
      for (const k of ["allowed", "quarantined", "blocked", "neutral"])
        expect(pairs[k], `${theme} ${k} glyph`).toBeGreaterThanOrEqual(4.5);
    }
  });

  test("P10 TML-01 [lint]: a verdict token appears only in the per-verdict map", async () => {
    const src = fs.readFileSync("src/components/timeline/timeline.tsx", "utf8");
    const uses = src
      .split("\n")
      .filter((l) => /verdict-(allow|quarantine|block|scan)/.test(l));
    // allowed, quarantined, blocked (the scanning verdict was removed).
    expect(uses).toHaveLength(3);
    const map = src.slice(
      src.indexOf("const verdictColor"),
      src.indexOf("};", src.indexOf("const verdictColor")),
    );
    for (const l of uses) expect(map).toContain(l);
    expect(src).toContain("verdict && verdictColor[verdict]");
  });
});
