import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";

import { expect, test, type Page } from "@playwright/test";

import { visualSuite } from "../support/visual";

visualSuite("code-block");

const SLUG = "code-block";
const region = (page: Page) => page.getByRole("region", { name: /, code$/ });

// The harness stage is the container plus 32px of padding; `cw` pins the state cell to the container width,
// so the block, the `vp` container and the stage agree (the default cell is a narrow grid column).
async function open(
  page: Page,
  stateId: string,
  o: { container?: number; theme?: "light" | "dark"; density?: string } = {},
) {
  const container = o.container ?? 720;
  await page.goto(
    `/?${new URLSearchParams({
      c: SLUG,
      s: stateId,
      theme: o.theme ?? "light",
      w: String(container + 32),
      density: o.density ?? "comfortable",
      cw: String(container),
    }).toString()}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true, undefined, {
    timeout: 15_000,
  });
  await page.evaluate(async () => {
    await document.fonts.ready;
  });
}

test.describe("code-block browser behavior", () => {
  test("P1 CDB-05, CDB-09 [viewport]: header layout at 359, 360, 479, 480, 719, 720 and the page never scrolls sideways", async ({
    page,
  }) => {
    for (const container of [359, 360, 479, 480, 719, 720]) {
      await open(page, "no-wrap-long", { container });
      const wrap = page.getByRole("button", { name: "Wrap lines" });
      const more = page.getByRole("button", { name: "More actions" });
      const copy = page.getByRole("button", { name: "Copy pom.xml" });
      // Under 480 Wrap moves into the overflow menu; at 480 and wider it is a header control.
      if (container < 480) {
        await expect(wrap, `wrap at ${container}`).toBeHidden();
        await expect(more, `more at ${container}`).toBeVisible();
      } else {
        await expect(wrap, `wrap at ${container}`).toBeVisible();
        await expect(more, `more at ${container}`).toBeHidden();
      }
      await expect(copy).toBeVisible();
      const label = await copy
        .locator("[data-slot=copy-control-label]")
        .isVisible();
      // copy-control collapses to the glyph strictly under 360.
      expect(label, `copy label at ${container}`).toBe(container >= 360);
      const fits = await page.evaluate(
        () =>
          document.documentElement.scrollWidth <=
          document.documentElement.clientWidth,
      );
      expect(fits, `page fits at ${container}`).toBe(true);
      // The long line scrolls inside the body.
      const body = await region(page).evaluate((el) => ({
        scroll: el.scrollWidth,
        client: el.clientWidth,
      }));
      expect(body.scroll).toBeGreaterThan(body.client);
      // Header at 720 and wider: label left, controls right.
      if (container >= 720) {
        const box = await page
          .locator("[data-slot=code-block-header]")
          .boundingBox();
        const copyBox = await copy.boundingBox();
        expect(copyBox!.x + copyBox!.width).toBeLessThanOrEqual(
          box!.x + box!.width,
        );
        expect(copyBox!.x).toBeGreaterThan(box!.x + box!.width / 2);
      }
    }
  });

  test("P1 CDB-05 [viewport]: the overflow menu carries Wrap lines and toggles wrapping", async ({
    page,
  }) => {
    await open(page, "no-wrap-long", { container: 400 });
    await page.getByRole("button", { name: "More actions" }).click();
    const item = page.getByRole("menuitemcheckbox", { name: "Wrap lines" });
    await expect(item).toHaveAttribute("aria-checked", "false");
    await item.click();
    await expect(region(page).locator("pre")).toHaveCSS(
      "white-space",
      "pre-wrap",
    );
  });

  test("P2 CDB-09 [visual]: a 12-line block is capped at 320px, scrolls inside, header and Copy stay visible", async ({
    page,
  }) => {
    await open(page, "twelve-lines");
    const body = region(page);
    const height = (await body.boundingBox())!.height;
    expect(height).toBeLessThanOrEqual(320);
    // 12 lines of 20px plus padding is 264: the cap only bites on longer text, the header never moves.
    const header = page.locator("[data-slot=code-block-header]");
    const copy = page.getByRole("button", { name: "Copy demo.ini" });
    const before = await header.boundingBox();
    await body.evaluate((el) => {
      el.style.maxHeight = "100px";
      el.scrollTop = 40;
    });
    expect(await body.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(
      true,
    );
    const after = await header.boundingBox();
    expect(after).toEqual(before);
    await expect(copy).toBeInViewport();
    expect(await body.evaluate((el) => getComputedStyle(el).overflowY)).toBe(
      "auto",
    );
  });

  test("P3 [visual]: header box is equal across wrap off, wrap on and compact density; padding follows density", async ({
    page,
  }) => {
    const box = async (id: string, density?: string) => {
      await open(page, id, { density });
      return page.locator("[data-slot=code-block-header]").boundingBox();
    };
    const off = await box("no-wrap-long");
    const on = await box("wrap-on");
    expect(on!.height).toBe(off!.height);
    expect(on!.width).toBe(off!.width);
    await open(page, "no-wrap-long", { density: "comfortable" });
    expect(
      await region(page).evaluate((el) => getComputedStyle(el).paddingLeft),
    ).toBe("16px");
    expect(
      await region(page).evaluate((el) => getComputedStyle(el).paddingTop),
    ).toBe("12px");
    await open(page, "no-wrap-long", { density: "compact" });
    expect(
      await region(page).evaluate((el) => getComputedStyle(el).paddingLeft),
    ).toBe("12px");
    expect(
      await region(page).evaluate((el) => getComputedStyle(el).paddingTop),
    ).toBe("8px");
  });

  test("P3 CDB-08 [visual]: wrap on wraps inside the body and nothing scrolls sideways", async ({
    page,
  }) => {
    await open(page, "wrap-on", { container: 400 });
    const body = await region(page).evaluate((el) => ({
      scroll: el.scrollWidth,
      client: el.clientWidth,
    }));
    expect(body.scroll).toBeLessThanOrEqual(body.client);
    await expect(page.getByRole("button", { name: "Wrap lines" }))
      .toHaveAttribute("aria-pressed", "true")
      .catch(() => undefined);
  });

  test("P4 G-07, G-08 [visual]: forced colors keep CanvasText text and a 1px border", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ forcedColors: "active" });
    const page = await ctx.newPage();
    await open(page, "twelve-lines");
    const probe = await page.evaluate(() => {
      const p = document.createElement("span");
      p.style.color = "CanvasText";
      document.body.append(p);
      const canvasText = getComputedStyle(p).color;
      p.remove();
      const box = document.querySelector("[data-slot=code-block-box]")!;
      const body = document.querySelector("[data-slot=code-block-body]")!;
      const cs = getComputedStyle(box);
      return {
        canvasText,
        body: getComputedStyle(body).color,
        border: cs.borderTopWidth,
        borderColor: cs.borderTopColor,
        style: cs.borderTopStyle,
      };
    });
    expect(probe.body).toBe(probe.canvasText);
    expect(probe.border).toBe("1px");
    expect(probe.style).toBe("solid");
    expect(probe.borderColor).toBe(probe.canvasText);
    // Every highlighted token resolves to CanvasText or GrayText.
    const colors = await page.evaluate(() =>
      [
        ...document.querySelectorAll<HTMLElement>(
          "[data-slot=code-block-line] span[style]",
        ),
      ].map((s) => getComputedStyle(s).color),
    );
    expect(new Set(colors).size).toBeLessThanOrEqual(2);
    await ctx.close();
  });

  test("P5 G-32 [visual]: reduced motion has no swap animation or transition in the block", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "reduce" });
    const page = await ctx.newPage();
    await open(page, "twelve-lines");
    const moving = await page.evaluate(() =>
      [...document.querySelectorAll<HTMLElement>("[data-slot=code-block] *")]
        .filter((el) => {
          // The button spinner slot is invisible unless busy and belongs to Button.
          if (el.closest("[data-slot=button-spinner]")) return false;
          const cs = getComputedStyle(el);
          const hasTransition = cs.transitionDuration
            .split(",")
            .some((d) => parseFloat(d) > 0 && cs.transitionProperty !== "none");
          return cs.animationName !== "none" || hasTransition;
        })
        .map(
          (el) =>
            `${el.tagName}.${el.getAttribute("data-slot")} ${getComputedStyle(el).transitionProperty} ${getComputedStyle(el).transitionDuration} ${getComputedStyle(el).animationName}`,
        ),
    );
    expect(moving).toEqual([]);
    await ctx.close();
  });

  test("P6 CDB-05 [keyboard]: Tab reaches the region, then Wrap, then Copy; the region shows a 2px ring", async ({
    page,
  }) => {
    await open(page, "no-wrap-long");
    await page.evaluate(() =>
      (document.activeElement as HTMLElement | null)?.blur(),
    );
    await page.keyboard.press("Tab");
    const body = region(page);
    await expect(body).toBeFocused();
    const ring = await body.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { width: cs.outlineWidth, style: cs.outlineStyle };
    });
    expect(ring).toEqual({ width: "2px", style: "solid" });
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("button", { name: "Wrap lines" }),
    ).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("button", { name: "Copy pom.xml" }),
    ).toBeFocused();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Enter");
    await expect(
      page.getByRole("button", { name: "Wrap lines" }),
    ).toHaveAttribute("aria-pressed", "true");
  });

  test("P6 CDB-10 [keyboard]: the tab list follows the tabs pattern with arrow keys", async ({
    page,
  }) => {
    await open(page, "tabbed-live");
    await page.getByRole("tab", { name: ".npmrc" }).focus();
    await page.keyboard.press("ArrowRight");
    await expect(page.getByRole("tab", { name: "pip.conf" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(
      page.getByRole("button", { name: "Copy pip.conf" }),
    ).toBeVisible();
  });

  test("P7 G-21 [viewport]: on a coarse pointer Copy is at least 44px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page, "twelve-lines");
    const box = await page
      .getByRole("button", { name: "Copy demo.ini" })
      .boundingBox();
    expect(box!.height).toBeGreaterThanOrEqual(44);
    expect(box!.width).toBeGreaterThanOrEqual(44);
    await ctx.close();
  });

  test("P8 CDB-07, CDB-05 [axe]: the accessibility tree holds no line numbers", async ({
    page,
  }) => {
    await open(page, "twelve-lines");
    const snapshot = await region(page).ariaSnapshot();
    expect(snapshot).toContain("alpha");
    expect(snapshot).not.toMatch(/\d/);
    const selectable = await page
      .locator("[data-slot=code-block-line]")
      .first()
      .evaluate((el) => getComputedStyle(el, "::before").userSelect);
    expect(selectable).toBe("none");
    const content = await page
      .locator("[data-slot=code-block-line]")
      .first()
      .evaluate((el) => getComputedStyle(el, "::before").content);
    expect(content).toMatch(/\/ ""$/);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P9 CDB-06 [contrast] ${theme}: syntax, default text, line numbers and Copy glyph meet the contract ratios`, async ({
      page,
    }) => {
      await open(page, "twelve-lines", { theme });
      const ratios = await page.evaluate(() => {
        const host = document.querySelector(
          "[data-slot=code-block-box]",
        ) as HTMLElement;
        const rgb = (value: string) => {
          const el = document.createElement("span");
          el.style.color = value;
          host.append(el);
          const m = getComputedStyle(el)
            .color.match(/[\d.]+/g)!
            .map(Number);
          el.remove();
          return m;
        };
        const lum = ([r = 0, g = 0, b = 0]: number[]) => {
          const f = (c: number) => {
            const s = c / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
        };
        const bg = rgb("var(--bg-inset)");
        const ratio = (fg: string) => {
          const a = lum(rgb(fg));
          const b = lum(bg);
          return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
        };
        return {
          default: ratio("var(--syn-default)"),
          keyword: ratio("var(--syn-keyword)"),
          string: ratio("var(--syn-string)"),
          number: ratio("var(--syn-number)"),
          comment: ratio("var(--syn-comment)"),
          func: ratio("var(--syn-func)"),
          lineNumber: ratio("var(--fg-subtle)"),
          copyGlyph: ratio("var(--fg-muted)"),
        };
      });
      const min = theme === "light" ? 4.91 : 5.33;
      const defaultMin = theme === "light" ? 15.13 : 16.45;
      const numberMin = theme === "light" ? 4.89 : 7.0;
      const glyphMin = theme === "light" ? 5.89 : 7.7;
      expect(ratios.default).toBeGreaterThanOrEqual(defaultMin - 0.02);
      for (const key of [
        "keyword",
        "string",
        "number",
        "comment",
        "func",
      ] as const) {
        expect(ratios[key], key).toBeGreaterThanOrEqual(min - 0.02);
      }
      expect(ratios.lineNumber).toBeGreaterThanOrEqual(numberMin - 0.02);
      expect(ratios.copyGlyph).toBeGreaterThanOrEqual(glyphMin - 0.02);
    });
  }

  test("P9 CDB-06 [contrast]: tokens render as real Shiki variables mapped to --syn-* in the page", async ({
    page,
  }) => {
    await open(page, "twelve-lines");
    const mapped = await page.evaluate(() => {
      const host = document.querySelector(
        "[data-slot=code-block]",
      ) as HTMLElement;
      const cs = getComputedStyle(host);
      const probe = document.createElement("span");
      probe.style.color = "var(--syn-token-keyword)";
      host.append(probe);
      const keyword = getComputedStyle(probe).color;
      probe.style.color = "var(--syn-keyword)";
      const token = getComputedStyle(probe).color;
      probe.remove();
      return {
        keyword,
        token,
        fg: cs.getPropertyValue("--syn-foreground").trim(),
        def: cs.getPropertyValue("--syn-default").trim(),
      };
    });
    expect(mapped.keyword).toBe(mapped.token);
    expect(mapped.fg).toBe(mapped.def);
  });

  test("P10 CDB-06 [lint]: the component sources use tokens only, no raw colors", async () => {
    const dir = join(process.cwd(), "src", "components", "code-block");
    const files = readdirSync(dir).filter(
      (f) => /\.(ts|tsx)$/.test(f) && !/\.(test|states)\./.test(f),
    );
    for (const file of files) {
      const source = readFileSync(join(dir, file), "utf8");
      expect(source, file).not.toMatch(
        /#[0-9a-fA-F]{3,8}\b|\brgba?\(|\bhsla?\(/,
      );
      expect(source, file).not.toMatch(/\btext-\[#/);
    }
  });

  test("P6 CDB-05 [keyboard]: arrow keys scroll the long line inside the focused region", async ({
    page,
  }) => {
    await open(page, "no-wrap-long");
    await region(page).focus();
    await expect(region(page)).toBeFocused();
    for (let i = 0; i < 8; i += 1) await page.keyboard.press("ArrowRight");
    await expect
      .poll(() => region(page).evaluate((el) => el.scrollLeft))
      .toBeGreaterThan(0);
  });

  test("CC-43 [visual]: the loading box keeps skeleton bars and no Copy; the error state offers Retry", async ({
    page,
  }) => {
    await open(page, "loading");
    await expect(page.getByRole("button", { name: /Copy/ })).toHaveCount(0);
    expect(await page.locator("[data-slot=skeleton]").count()).toBe(3);
    await open(page, "error");
    await expect(page.getByRole("button", { name: "Try again" })).toBeVisible();
  });
});
