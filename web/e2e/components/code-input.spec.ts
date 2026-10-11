import { expect, test, type Page } from "@playwright/test";

import { expectNoAxeViolations, visualSuite } from "../support/visual";

visualSuite("code-input");

const box = (page: Page) => page.locator('[data-slot="text-input"]').first();
const input = (page: Page) =>
  page.locator('[data-slot="text-input-control"]').first();
const area = (page: Page) =>
  page.locator('[data-slot="textarea-control"]').first();

// `cw` sets the harness cell to a container content width; `pointer` picks fine or coarse.
async function open(
  page: Page,
  stateId: string,
  {
    theme = "light",
    width = 840,
    cw,
    pointer = "fine",
  }: { theme?: string; width?: number; cw?: number; pointer?: string } = {},
) {
  const params = new URLSearchParams({
    c: "code-input",
    s: stateId,
    theme,
    w: String(width),
    density: "comfortable",
    pointer,
  });
  if (cw !== undefined) params.set("cw", String(cw));
  await page.goto(`/?${params.toString()}`);
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
}

const tokenRgb = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);

const luminance = (rgb: string) => {
  const [r, g, b] = (rgb.match(/[\d.]+/g) ?? []).slice(0, 3).map((v) => {
    const c = Number(v) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a: string, b: string) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [
    number,
    number,
  ];
  return (hi + 0.05) / (lo + 0.05);
};

test.describe("code-input browser behavior", () => {
  test("P1 COD-03 [visual]: a 300-character URL scrolls horizontally at container 320 and 640, never wraps, no page scroll", async ({
    page,
  }) => {
    for (const cw of [320, 640]) {
      await open(page, "long-url", { width: cw + 32, cw });
      const b = await box(page).boundingBox();
      expect(b?.width, `box ${cw}`).toBeCloseTo(cw, 0);
      expect(b?.height, `height ${cw}`).toBe(32);
      const m = await input(page).evaluate((el) => ({
        scroll: el.scrollWidth,
        client: el.clientWidth,
        overflowX: getComputedStyle(el).overflowX,
        ws: getComputedStyle(el).whiteSpace,
        page: document.documentElement.scrollWidth,
        view: document.documentElement.clientWidth,
      }));
      expect(m.scroll, `scrolls at ${cw}`).toBeGreaterThan(m.client);
      expect(m.page, `no page scroll at ${cw}`).toBeLessThanOrEqual(m.view);
    }
  });

  test("P2 COD-03 G-41 [visual]: a read-only long digest is middle-truncated when idle and full on hover and on focus", async ({
    page,
  }) => {
    await open(page, "read-only-digest");
    const twin = page.locator('[data-slot="code-input-shown"]');
    const full =
      "sha256:9f2c41d0b77a1e6c3d2f5a8b9c0e1d4f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0e41a";
    await expect(input(page)).toHaveValue(full);
    await page.mouse.move(2, 2);
    await expect(twin).toHaveValue("sha256:9f2c41…e41a");
    expect(await twin.evaluate((el) => getComputedStyle(el).display)).not.toBe(
      "none",
    );
    expect(
      await input(page).evaluate((el) => getComputedStyle(el).color),
    ).toMatch(/rgba\(0, 0, 0, 0\)|transparent/);
    await box(page).hover();
    expect(await twin.evaluate((el) => getComputedStyle(el).display)).toBe(
      "none",
    );
    expect(
      await input(page).evaluate((el) => getComputedStyle(el).color),
    ).not.toMatch(/rgba\(0, 0, 0, 0\)/);
    await page.mouse.move(2, 2);
    await input(page).focus();
    expect(await twin.evaluate((el) => getComputedStyle(el).display)).toBe(
      "none",
    );
    expect(
      await input(page).evaluate((el) => getComputedStyle(el).color),
    ).not.toMatch(/rgba\(0, 0, 0, 0\)/);
  });

  test("P3 COD-01 COD-02 [visual][contrast]: mono, ligatures off, --bg-surface, and the 5.3 pairs pass in both themes and variants", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      const surface = await (async () => {
        await open(page, "single-default", { theme });
        return tokenRgb(page, "--bg-surface");
      })();
      const cases: [string, () => ReturnType<typeof box>][] = [
        ["single-default", () => box(page)],
        ["multi-default", () => area(page)],
      ];
      for (const [id, target] of cases) {
        await open(page, id, { theme });
        const el = target();
        const m = await el.evaluate((node) => {
          const s = getComputedStyle(node);
          return {
            family: s.fontFamily,
            lig: s.fontVariantLigatures,
            bg: s.backgroundColor,
            edge: s.borderTopColor,
          };
        });
        const inner =
          id === "single-default"
            ? await input(page).evaluate((node) => {
                const s = getComputedStyle(node);
                return {
                  family: s.fontFamily,
                  lig: s.fontVariantLigatures,
                  color: s.color,
                };
              })
            : await area(page).evaluate((node) => {
                const s = getComputedStyle(node);
                return {
                  family: s.fontFamily,
                  lig: s.fontVariantLigatures,
                  color: s.color,
                };
              });
        expect(inner.family, id).toContain("Geist Mono");
        expect(inner.lig, id).toBe("none");
        expect(m.bg, id).toBe(surface);
        expect(m.edge, id).toBe(await tokenRgb(page, "--border-strong"));
        expect(
          contrast(m.edge, surface),
          `${id} edge ${theme}`,
        ).toBeGreaterThanOrEqual(3);
        expect(inner.color, id).toBe(await tokenRgb(page, "--fg-default"));
        expect(
          contrast(inner.color, surface),
          `${id} text ${theme}`,
        ).toBeGreaterThanOrEqual(4.5);
      }
      // Read-only: --fg-default on --bg-subtle with the --border-default edge.
      await open(page, "read-only-digest", { theme });
      const ro = await box(page).evaluate((el) => {
        const s = getComputedStyle(el);
        return { bg: s.backgroundColor, edge: s.borderTopColor };
      });
      expect(ro.bg).toBe(await tokenRgb(page, "--bg-subtle"));
      expect(ro.edge).toBe(await tokenRgb(page, "--border-default"));
      expect(
        contrast(await tokenRgb(page, "--fg-default"), ro.bg),
      ).toBeGreaterThanOrEqual(4.5);
      // Result line colors on the page background.
      const canvas = await tokenRgb(page, "--bg-canvas");
      for (const [id, token] of [
        ["reachable-check", "--verdict-allow"],
        ["url-error", "--verdict-block"],
      ] as const) {
        await open(page, id, { theme });
        const color = await page
          .locator('[data-slot="inline-validation"]')
          .evaluate((el) => getComputedStyle(el).color);
        expect(color, id).toBe(await tokenRgb(page, token));
        expect(
          contrast(color, canvas),
          `${id} ${theme}`,
        ).toBeGreaterThanOrEqual(4.5);
      }
    }
  });

  test("P4 COD section 11 [viewport]: the Format button sits under the field at container 479 and 480", async ({
    page,
  }) => {
    for (const cw of [479, 480]) {
      await open(page, "multi-default", { width: cw + 32, cw });
      const a = await area(page).boundingBox();
      const f = await page
        .getByRole("button", { name: "Format JSON" })
        .boundingBox();
      expect(f!.y, `cw ${cw}`).toBeGreaterThanOrEqual(a!.y + a!.height);
      expect(f!.x, `cw ${cw}`).toBeCloseTo(a!.x, 0);
    }
  });

  test("P4 COD section 11 [viewport]: multi rows are 6 under 640px of height and 8 to 20 otherwise", async ({
    page,
  }) => {
    const rows = (h: number) => (h - 18) / 20;
    for (const [w, h, min, max] of [
      [320, 568, 6, 6],
      [844, 390, 6, 6],
      [1366, 600, 6, 6],
      [1366, 800, 8, 20],
    ] as const) {
      await page.setViewportSize({ width: w, height: h });
      await open(page, "multi-default", { width: w });
      const empty = await area(page).boundingBox();
      expect(rows(empty!.height), `${w}x${h} min`).toBe(min);
      await open(page, "multi-long", { width: w });
      const long = await area(page).boundingBox();
      expect(rows(long!.height), `${w}x${h} max`).toBe(max);
    }
  });

  test("P5 G-21 [viewport]: on a coarse pointer the single line is 44px tall with 16px text, and so is the multi text", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 800 },
    });
    const page = await ctx.newPage();
    await open(page, "single-default", { width: 390, pointer: "coarse" });
    expect((await box(page).boundingBox())?.height).toBe(44);
    expect(
      await input(page).evaluate((el) => getComputedStyle(el).fontSize),
    ).toBe("16px");
    await open(page, "multi-default", { width: 390, pointer: "coarse" });
    expect(
      await area(page).evaluate((el) => getComputedStyle(el).fontSize),
    ).toBe("16px");
    await ctx.close();
  });

  test("P6 G-07 G-08 [visual]: forced colors keep the result glyph and text; contrast more keeps them; reduced motion stops the edge transition", async ({
    page,
  }) => {
    for (const media of [
      { forcedColors: "active" as const },
      { forcedColors: "none" as const, contrast: "more" as const },
    ]) {
      await page.emulateMedia(media);
      await open(page, "url-error");
      const result = page.locator('[data-slot="code-input-result"]');
      await expect(result.locator("svg")).toBeVisible();
      await expect(result).toContainText(
        "Enter a URL that starts with https://, for example https://registry.npmjs.org.",
      );
      const b = await result.locator("svg").boundingBox();
      expect(b?.width).toBeGreaterThan(0);
    }
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "single-default");
    await page.keyboard.press("Tab");
    expect(
      await box(page).evaluate((el) => getComputedStyle(el).outlineStyle),
    ).toBe("solid");
    await page.emulateMedia({ forcedColors: "none", reducedMotion: "reduce" });
    await open(page, "single-default");
    expect(
      await box(page).evaluate((el) => getComputedStyle(el).transitionDuration),
    ).toBe("0s");
  });

  test("COD-07 [keyboard]: Tab leaves a multi-line field and inserts no indentation", async ({
    page,
  }) => {
    await open(page, "multi-default");
    await area(page).click();
    await page.keyboard.type("a");
    await page.keyboard.press("Tab");
    await expect(area(page)).not.toBeFocused();
    await expect(area(page)).toHaveValue("a");
    await expect(
      page.getByRole("button", { name: "Format JSON" }),
    ).toBeFocused();
  });

  test("V4 COD-05 [keyboard]: a real browser blur reports the JSON position and keeps the text", async ({
    page,
  }) => {
    await open(page, "multi-default");
    await area(page).fill('{\n  "a": 1\n  "b": 2\n}');
    await page.keyboard.press("Tab");
    await expect(page.locator('[data-slot="code-input-result"]')).toHaveText(
      "Line 3, column 3: expected a comma.",
    );
    await expect(area(page)).toHaveValue('{\n  "a": 1\n  "b": 2\n}');
  });

  test("P7 COD-07 [axe]: zero violations in both themes, both variants, every result", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"]) {
      for (const id of [
        "single-default",
        "reachable-check",
        "url-error",
        "multi-json-error",
        "multi-default",
        "read-only-digest",
        "disabled",
      ]) {
        await open(page, id, { theme });
        await expectNoAxeViolations(page);
      }
    }
  });
});
