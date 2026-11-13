import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("copy-control");

const DIGEST =
  "sha256:9f2c41e8a0b7d3c55a1f6e2b9d40c7718ab3e5f2d6c09b4a17e83f0c2d95e41a";
const probe = (name: string) => `[data-probe="${name}"]`;
const open = (page: Page, stateId = "live-demo", extra = {}) =>
  openState(page, { slug: "copy-control", stateId, ...extra });
const box = async (page: Page, sel: string) =>
  (await page.locator(sel).first().boundingBox())!;
const stateOf = (page: Page, sel: string) =>
  page.locator(sel).first().getAttribute("data-state");

// Host stage width for a wanted `vp` content width (the stage adds 2 x 16px of padding).
const stage = (vp: number) => vp + 32;

const denyClipboard = (page: Page) =>
  page.evaluate(() => {
    Object.defineProperty(navigator.clipboard, "writeText", {
      configurable: true,
      value: () => Promise.reject(new Error("denied")),
    });
    document.execCommand = () => false;
  });

const luminance = (rgb: string) => {
  const [r, g, b] = rgb
    .match(/[\d.]+/g)!
    .slice(0, 3)
    .map((v) => {
      const s = Number(v) / 255;
      return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const ratio = (a: string, b: string) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [
    number,
    number,
  ];
  return (hi + 0.05) / (lo + 0.05);
};
const tokenColor = (page: Page, token: string) =>
  page.evaluate((t) => {
    const el = document.createElement("span");
    el.style.color = `var(${t})`;
    document.body.append(el);
    const c = getComputedStyle(el).color;
    el.remove();
    return c;
  }, token);
const colorOf = (page: Page, sel: string) =>
  page
    .locator(sel)
    .first()
    .evaluate((el) => getComputedStyle(el).color);

test.describe("copy-control browser behavior", () => {
  test("P1 CPY-09 [viewport]: 24 x 24 comfortable and compact, 8px to the value, host row 32px", async ({
    page,
  }) => {
    for (const density of ["comfortable", "compact"]) {
      await open(page, "live-demo", { density });
      const b = await box(page, probe("inline"));
      expect(b.width, `${density} w`).toBe(24);
      expect(b.height, `${density} h`).toBe(24);
      const v = await box(page, probe("value"));
      expect(b.x - (v.x + v.width), `${density} gap`).toBe(8);
      const row = await box(page, probe("inline-row"));
      expect(row.height).toBeGreaterThanOrEqual(32);
    }
  });

  test("P1 CPY-09 [viewport]: 44 x 44 and 52px rows with a coarse pointer, 8px between neighbours", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page);
    const b = await box(page, probe("inline"));
    expect(b.width).toBe(44);
    expect(b.height).toBe(44);
    const row = await box(page, probe("inline-row"));
    expect(row.height).toBe(52);
    const v = await box(page, probe("value"));
    expect(b.x - (v.x + v.width)).toBe(8);
    const a = await box(page, probe("labelled"));
    const s = await box(page, probe("standalone"));
    expect(s.x - (a.x + a.width)).toBe(8);
    expect(s.width).toBe(44);
    await ctx.close();
  });

  test("P2 CPY-11 [viewport]: visible at rest, no hover, at every threshold width", async ({
    page,
  }) => {
    for (const vp of [359, 360, 479, 480, 719, 720, 959, 960]) {
      await open(page, "live-demo", { width: stage(vp) });
      for (const name of ["inline", "labelled", "standalone"]) {
        const el = page.locator(probe(name));
        await expect(el, `${name} at ${vp}`).toBeVisible();
        expect(await el.evaluate((n) => getComputedStyle(n).opacity)).toBe("1");
      }
    }
  });

  test("P3 CPY-10 [visual]: the outer box is identical in Copy, Copied and failed", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      permissions: ["clipboard-read", "clipboard-write"],
    });
    const page = await ctx.newPage();
    await open(page);
    for (const name of ["inline", "labelled", "standalone"]) {
      const sel = probe(name);
      const idle = await box(page, sel);
      await page.locator(sel).click();
      await expect(page.locator(sel)).toHaveAttribute("data-state", "copied");
      expect(await box(page, sel), `${name} copied`).toEqual(idle);
    }
    await denyClipboard(page);
    for (const name of ["inline", "labelled", "standalone"]) {
      const sel = probe(name);
      await page.waitForTimeout(1700);
      const idle = await box(page, sel);
      await page.locator(sel).click();
      await expect(page.locator(sel), `${name} failed`).toHaveAttribute(
        "data-state",
        "failed",
      );
      const failed = await box(page, sel);
      expect(failed.width, `${name} failed w`).toBe(idle.width);
      expect(failed.height, `${name} failed h`).toBe(idle.height);
      // Blur ends the failed state and removes the adjacent message before the next click.
      await page.mouse.click(1, 1);
      await expect(page.locator(sel)).toHaveAttribute("data-state", "idle");
    }
    await ctx.close();
  });

  test("P3 CPY-10 [visual]: the failure message sits outside the control box and leaves it unmoved", async ({
    page,
  }) => {
    await open(page);
    await denyClipboard(page);
    const before = await box(page, probe("inline"));
    await page.locator(probe("inline")).click();
    const message = page.locator('[data-slot="copy-control-message"]');
    await expect(message).toBeVisible();
    const m = (await message.boundingBox())!;
    const after = await box(page, probe("inline"));
    expect(after).toEqual(before);
    expect(m.x).toBeGreaterThanOrEqual(after.x + after.width);
  });

  test("P5 G-07, G-08 [visual]: forced colors keep the glyph and the words; the ring is 3px in high contrast", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page);
    await page.locator(probe("labelled")).click();
    const label = page.locator(
      `${probe("labelled")} [data-slot="copy-control-label"] span:not(.invisible)`,
    );
    await expect(label).toHaveAttribute("data-text", "Copied");
    const glyph = page.locator(`${probe("labelled")} svg`).nth(1);
    expect(
      await glyph.evaluate((el) => {
        const cs = getComputedStyle(el);
        return cs.stroke === cs.color || cs.stroke === "currentcolor";
      }),
    ).toBe(true);

    await page.emulateMedia({ forcedColors: "none" });
    await page.evaluate(() =>
      document.documentElement.setAttribute("data-contrast", "more"),
    );
    await page.keyboard.press("Tab");
    await page.locator(probe("inline")).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    const width = await page
      .locator(":focus-visible")
      .first()
      .evaluate((el) => getComputedStyle(el).outlineWidth);
    expect(width).toBe("3px");
  });

  test("P6 CPY-14, G-27 [keyboard]: real Tab order, a 2px ring at 2px offset", async ({
    page,
  }) => {
    await open(page);
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    const inline = page.locator(probe("inline"));
    await expect(inline).toBeFocused();
    const ring = await inline.evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.outlineWidth, cs.outlineOffset, cs.outlineStyle];
    });
    expect(ring).toEqual(["2px", "2px", "solid"]);
    await page.keyboard.press("Tab");
    await expect(page.locator(probe("labelled"))).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.locator(probe("standalone"))).toBeFocused();
  });

  test("P6 CPY-14 [keyboard]: Enter and Space copy and keep focus on the control", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      permissions: ["clipboard-read", "clipboard-write"],
    });
    const page = await ctx.newPage();
    await open(page);
    await page.locator(probe("inline")).focus();
    await page.keyboard.press("Enter");
    await expect(page.locator(probe("inline"))).toHaveAttribute(
      "data-state",
      "copied",
    );
    await expect(page.locator(probe("inline"))).toBeFocused();
    expect(
      await page.evaluate(() => navigator.clipboard.readText()),
    ).toHaveLength(71);
    await ctx.close();
  });

  test("P7 CPY-03 [unit]: the real clipboard receives all 71 characters; a denied write falls back, then fails", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      permissions: ["clipboard-read", "clipboard-write"],
    });
    const page = await ctx.newPage();
    await open(page);
    await page.locator(probe("inline")).click();
    const text = await page.evaluate(() => navigator.clipboard.readText());
    expect(text).toBe(DIGEST);
    expect(text).toHaveLength(71);
    await page.waitForTimeout(1700);
    // A rejected async write falls back to the selection copy, which a real click permits.
    await page.evaluate(() => {
      Object.defineProperty(navigator.clipboard, "writeText", {
        configurable: true,
        value: () => Promise.reject(new Error("denied")),
      });
    });
    await page.locator(probe("labelled")).click();
    await expect(page.locator(probe("labelled"))).toHaveAttribute(
      "data-state",
      "copied",
    );
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
      "npm config set registry https://kurra.example/npm/",
    );
    await page.waitForTimeout(1700);
    // Both routes refused: the failed state, the value selected, focus kept.
    await page.evaluate(() => {
      document.execCommand = () => false;
    });
    await page.locator(probe("inline")).click();
    await expect(page.locator(probe("inline"))).toHaveAttribute(
      "data-state",
      "failed",
    );
    expect(await page.evaluate(() => window.getSelection()?.toString())).toBe(
      "sha256:9f2c41…e41a",
    );
    await expect(page.locator(probe("inline"))).toBeFocused();
    await ctx.close();
  });

  test("P7 CPY-04 [unit]: the real Copied state lasts 1600 ms", async ({
    page,
  }) => {
    await open(page);
    await page.locator(probe("standalone")).click();
    const sel = probe("standalone");
    await expect(page.locator(sel)).toHaveAttribute("data-state", "copied");
    await page.waitForTimeout(1400);
    expect(await stateOf(page, sel)).toBe("copied");
    await expect(page.locator(sel)).toHaveAttribute("data-state", "idle", {
      timeout: 600,
    });
  });

  test("P8 CPY part 11 [viewport]: the labelled form keeps its label at 360 and collapses to the icon at 359", async ({
    page,
  }) => {
    await open(page, "live-demo", { width: stage(360) });
    const wide = await box(page, probe("labelled"));
    expect(wide.width).toBeGreaterThan(64);
    await expect(
      page.locator(`${probe("labelled")} [data-slot="copy-control-label"]`),
    ).toBeVisible();
    await open(page, "live-demo", { width: stage(359) });
    const narrow = await box(page, probe("labelled"));
    expect(narrow.width).toBe(32);
    expect(narrow.height).toBe(32);
    await expect(
      page.locator(`${probe("labelled")} [data-slot="copy-control-label"]`),
    ).toBeHidden();
    await expect(page.locator(probe("labelled"))).toHaveAttribute(
      "aria-label",
      "Copy command",
    );
    await page.locator(probe("labelled")).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    await expect(page.getByRole("tooltip")).toHaveText("Copy command");
  });

  test("P9 G-32 [visual]: reduced motion swaps the glyph instantly and keeps the 1600 ms", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page);
    const dur = await page
      .locator(`${probe("inline")} [data-slot="copy-control-glyph"] > span`)
      .first()
      .evaluate((el) => getComputedStyle(el).transitionProperty);
    expect(dur).toBe("none");
    await page.locator(probe("inline")).click();
    await expect(page.locator(probe("inline"))).toHaveAttribute(
      "data-state",
      "copied",
    );
    await page.waitForTimeout(1400);
    expect(await stateOf(page, probe("inline"))).toBe("copied");
    await expect(page.locator(probe("inline"))).toHaveAttribute(
      "data-state",
      "idle",
      { timeout: 600 },
    );
  });

  test("P9 G-32 [visual]: with motion allowed the glyphs crossfade over --dur-fast", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await open(page);
    const prop = await page
      .locator(`${probe("inline")} [data-slot="copy-control-glyph"] > span`)
      .first()
      .evaluate((el) => getComputedStyle(el).transitionProperty);
    expect(prop).toBe("opacity");
  });

  test("P10 CPY-08, CPY-13 [axe]: zero violations in every live state, both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "live-demo", { theme });
      await expectNoAxeViolations(page);
      await page.locator(probe("inline")).click();
      await page.locator(probe("labelled")).click();
      await expectNoAxeViolations(page);
      await page.waitForTimeout(1700);
      await denyClipboard(page);
      await page.locator(probe("inline")).click();
      await page.locator(probe("labelled")).click();
      await expectNoAxeViolations(page);
    }
  });

  test("P11 [contrast]: the pairs of 5.3 meet 4.5:1 (3:1 for the ring), both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "live-demo", { theme });
      const surface = await tokenColor(page, "--bg-surface");
      const inline = probe("inline");
      expect(
        ratio(await colorOf(page, inline), surface),
        `${theme} fg-muted on surface`,
      ).toBeGreaterThanOrEqual(4.5);
      await page.locator(inline).hover();
      const subtle = await tokenColor(page, "--bg-subtle");
      expect(
        ratio(await colorOf(page, inline), subtle),
        `${theme} hover fg-default on subtle`,
      ).toBeGreaterThanOrEqual(4.5);
      await page.locator(inline).click();
      await page.waitForTimeout(400);
      // Copied colour also wins while the pointer is still over the control.
      expect(await colorOf(page, inline)).toBe(
        await tokenColor(page, "--verdict-allow"),
      );
      expect(
        ratio(await colorOf(page, inline), subtle),
        `${theme} allow on subtle`,
      ).toBeGreaterThanOrEqual(4.5);
      expect(
        ratio(await tokenColor(page, "--verdict-allow"), surface),
        `${theme} allow on surface`,
      ).toBeGreaterThanOrEqual(4.5);
      await page.waitForTimeout(1700);
      await denyClipboard(page);
      await page.locator(inline).click();
      await page.waitForTimeout(400);
      expect(await colorOf(page, inline)).toBe(
        await tokenColor(page, "--verdict-block"),
      );
      expect(
        ratio(await tokenColor(page, "--verdict-block"), surface),
        `${theme} block on surface`,
      ).toBeGreaterThanOrEqual(4.5);
      expect(
        ratio(await tokenColor(page, "--brand"), surface),
        `${theme} ring on surface`,
      ).toBeGreaterThanOrEqual(3);
    }
  });

  test("P4 CPY-01 [visual]: the same control renders in every host without layout shift", async ({
    page,
  }) => {
    for (const stateId of [
      "description-list",
      "code-block-header",
      "table-digest-cell",
      "creation-dialog",
    ]) {
      await open(page, stateId);
      const btn = page.locator('[data-slot="copy-control"]').first();
      const before = await btn.boundingBox();
      await btn.click();
      await expect(btn).toHaveAttribute("data-state", "copied");
      expect(await btn.boundingBox(), stateId).toEqual(before);
    }
  });
});
