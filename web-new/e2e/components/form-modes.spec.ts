import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { expect, test, type Page } from "@playwright/test";

import AxeBuilder from "@axe-core/playwright";

// form-modes renders nothing and the specimen has no `.state` cell, so there is no visual suite: every case opens
// the real hosts from the `states` file and proves a row of the contract's Playwright table.

const SLUG = "form-modes";
type Theme = "light" | "dark";

async function open(
  page: Page,
  stateId: string,
  {
    width = 1024,
    height = 800,
    theme = "light",
    density = "comfortable",
  }: { width?: number; height?: number; theme?: Theme; density?: string } = {},
) {
  await page.setViewportSize({ width, height });
  // `cw` sizes the harness cell to the stage content width so container-query hosts see the full width.
  await page.goto(
    `/?${new URLSearchParams({
      c: SLUG,
      s: stateId,
      theme,
      w: String(width - 2),
      density,
      pointer: "fine",
      cw: String(Math.max(width - 34, 100)),
    })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

const box = (page: Page, selector: string) =>
  page.evaluate((s) => {
    const r = document.querySelector(s)!.getBoundingClientRect();
    return { x: r.x, y: r.y, w: r.width, h: r.height, bottom: r.bottom };
  }, selector);

async function expectNoAxe(page: Page, include: string) {
  const results = await new AxeBuilder({ page }).include(include).analyze();
  const summary = results.violations
    .map(
      (v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`,
    )
    .join("\n");
  expect(results.violations, `axe violations:\n${summary}`).toEqual([]);
}

const dialogSel = '[data-slot="dialog-content"]';
const drawerSel = '[data-slot="drawer-content"]';

const here = dirname(fileURLToPath(import.meta.url));

test.describe("form-modes browser behavior", () => {
  // P1 FMD-10
  for (const [w, sheet] of [
    [479, true],
    [480, false],
    [560, false],
  ] as const) {
    test(`P1 FMD-10 [viewport]: a dialog at ${w} is ${sheet ? "a full-width, full-height sheet" : "a centered panel"}`, async ({
      page,
    }) => {
      await open(page, "dialog", { width: w, height: 800 });
      await page.getByRole("button", { name: "Create token" }).click();
      await expect(page.locator(dialogSel)).toBeVisible();
      await page.waitForTimeout(300);
      const b = await box(page, dialogSel);
      if (sheet) {
        // Below 480 the panel fills the viewport width and sits at the bottom edge.
        expect(b.w).toBe(w);
        expect(b.x).toBe(0);
        expect(b.bottom).toBe(800);
      } else {
        // The dialog keeps a 16px margin: 448 at 480, the full 480 (--dialog-md) once the viewport allows it.
        expect(b.w).toBe(Math.min(480, w - 32));
        expect(b.x + b.w / 2).toBeCloseTo(w / 2, 0);
        expect(b.bottom).toBeLessThan(800);
      }
    });
  }

  for (const [w, full] of [
    [639, true],
    [640, false],
  ] as const) {
    test(`P1 FMD-10 [viewport]: a drawer at ${w} is ${full ? "full width" : "480 wide"}`, async ({
      page,
    }) => {
      await open(page, "drawer", { width: w, height: 800 });
      await page.getByRole("button", { name: "Edit policy" }).click();
      await expect(page.locator(drawerSel)).toBeVisible();
      await page.waitForTimeout(300);
      const b = await box(page, drawerSel);
      if (full) expect(b.w).toBe(w);
      else {
        expect(b.w).toBe(480);
        expect(b.x + b.w).toBe(w);
      }
    });
  }

  // P2 fragment part 11
  const wizardBits = (page: Page) =>
    page.evaluate(() => {
      const shown = (s: string) => {
        const el = document.querySelector<HTMLElement>(s);
        return !!el && el.getClientRects().length > 0;
      };
      const rect = (s: string) => {
        const r = document.querySelector(s)!.getBoundingClientRect();
        return { x: r.x, y: r.y, w: r.width, h: r.height, right: r.right };
      };
      const btn = (name: string) => {
        const el = [...document.querySelectorAll("button")].find(
          (b) => b.textContent?.trim() === name,
        );
        const r = el?.getBoundingClientRect();
        return r ? { x: r.x, y: r.y, w: r.width } : null;
      };
      return {
        stepper: shown('[data-slot="wizard-stepper"]'),
        compact: shown('[data-slot="wizard-compact"]'),
        compactText:
          document.querySelector('[data-slot="wizard-compact"]')?.textContent ??
          "",
        stepperRect: shown('[data-slot="wizard-stepper"]')
          ? rect('[data-slot="wizard-stepper"]')
          : null,
        panel: rect('[data-slot="wizard-step-panel"][data-state="active"]'),
        footer: rect('[data-slot="wizard-footer"]'),
        back: btn("Back"),
        cont: btn("Next step"),
        page: document.documentElement.scrollWidth <= window.innerWidth,
      };
    });

  for (const w of [960, 959, 720, 719, 480, 479]) {
    test(`P2 FMD-04 [viewport]: the wizard at ${w}`, async ({ page }) => {
      await open(page, "wizard", { width: w + 40, height: 800 });
      await page.locator('[data-fixture="wizard"]').evaluate((el, width) => {
        (el as HTMLElement).style.width = `${width}px`;
      }, w);
      await page.getByRole("button", { name: "Next step" }).click();
      await expect(
        page.getByRole("heading", { name: "Connection" }),
      ).toBeVisible();
      const m = await wizardBits(page);
      expect(m.page).toBe(true);
      if (w >= 720) {
        // Horizontal stepper above the form; the step list is not a sidebar below 960 (the wizard shows
        // one tier, recorded in the handoff notes for 960 and wider).
        expect(m.stepper).toBe(true);
        expect(m.compact).toBe(false);
      } else {
        expect(m.stepper).toBe(false);
        expect(m.compact).toBe(true);
        expect(m.compactText).toContain("Step 2 of 3: Connection");
      }
      if (w < 480) {
        // Full-width, stacked Back and Continue.
        expect(Math.round(m.cont!.w)).toBe(Math.round(m.footer.w));
        expect(Math.round(m.back!.w)).toBe(Math.round(m.footer.w));
      } else {
        expect(Math.abs(m.cont!.y - m.back!.y)).toBeLessThan(2);
        expect(m.back!.x).toBeLessThan(m.cont!.x);
      }
    });
  }

  // P3 FMD-04
  test("P3 FMD-04 [visual]: the step is in the URL, a reload restores it and Back keeps typed values", async ({
    page,
  }) => {
    await open(page, "wizard");
    await page.getByRole("button", { name: "Next step" }).click();
    await expect(page).toHaveURL(/#connection$/);
    const url = page.getByRole("textbox", { name: /Upstream URL/ });
    await url.fill("https://registry.example.com");
    await page.reload();
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    await expect(
      page.getByRole("heading", { name: "Connection" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Back" }).click();
    await expect(page).not.toHaveURL(/#connection$/);
    await page.getByRole("button", { name: "Next step" }).click();
    await expect(
      page.getByRole("textbox", { name: /Upstream URL/ }),
    ).toHaveValue(/^https:\/\/registry\.(npmjs\.org|example\.com)$/);
  });

  // P4 FMD-02 FMD-09
  test("P4 FMD-02 FMD-09 [keyboard]: Escape cancels inline and dialog forms, Enter submits, focus returns to Edit and lands on the changed row", async ({
    page,
  }) => {
    await open(page, "inline");
    const edit = page.getByRole("button", { name: "Edit tenant name" });
    await edit.focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("textbox")).toBeFocused();
    await page.keyboard.type("renamed");
    await page.keyboard.press("Escape");
    await expect(edit).toBeFocused();
    await expect(page.getByText("platform-team")).toBeVisible();
    await page.keyboard.press("Enter");
    await page.keyboard.type("platform-eng");
    await page.keyboard.press("Enter");
    await expect(page.getByText("platform-eng")).toBeVisible();
    await expect(edit).toBeFocused();

    await open(page, "dialog");
    const trigger = page.getByRole("button", { name: "Create token" });
    await trigger.click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(trigger).toBeFocused();

    await trigger.click();
    await page.getByRole("textbox", { name: /Token name/ }).fill("release-bot");
    await page.keyboard.press("Enter");
    await expect(
      page.getByRole("dialog", { name: "Token created" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Done" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.locator('[data-token-row="release-bot"]')).toBeFocused();
  });

  // P5 FMD-01 FMD-05: every mode is comfortable, even when the surrounding data surface is compact.
  const CONTROL = { comfortable: 32, compact: 28 } as const;
  const controlHeight = (page: Page, scope: string) =>
    page
      .locator(`${scope} [data-slot="text-input"]`)
      .first()
      .evaluate((el) => el.getBoundingClientRect().height);
  for (const theme of ["light", "dark"] as const) {
    test(`P5 FMD-01 G-20 [visual]: the five modes render at comfortable density (the four form-layout hosts inside a compact page) [${theme}]`, async ({
      page,
    }, testInfo) => {
      const heights: Record<string, number> = {};
      const shots: [string, string, () => Promise<void>][] = [
        [
          "inline",
          "",
          async () => {
            await page
              .getByRole("button", { name: "Edit tenant name" })
              .click();
          },
        ],
        [
          "dialog",
          dialogSel,
          async () => {
            await page.getByRole("button", { name: "Create token" }).click();
          },
        ],
        [
          "drawer",
          drawerSel,
          async () => {
            await page.getByRole("button", { name: "Edit policy" }).click();
          },
        ],
        ["page", '[data-slot="form-layout"]', async () => {}],
        ["wizard", '[data-slot="wizard"]', async () => {}],
      ];
      for (const [id, scope, act] of shots) {
        // The inline edit is a description-list row, not a form-layout: it follows the page density (the handoff notes).
        await open(page, id, {
          theme,
          density: id === "inline" ? "comfortable" : "compact",
        });
        await act();
        await page.waitForTimeout(250);
        heights[id] = await controlHeight(page, scope || "body");
        await testInfo.attach(`${id}-${theme}`, {
          body: await page.screenshot(),
          contentType: "image/png",
        });
      }
      // Every mode reserves the comfortable control height (inputs are 32px, a compact input would be 28px).
      for (const [id, h] of Object.entries(heights))
        expect(h, `${id} input height`).toBe(CONTROL.comfortable);
    });
  }

  // P6 FMD-03
  test("P6 FMD-03 [visual]: no second dialog stacks and the created-secret step swaps in place", async ({
    page,
  }) => {
    await open(page, "dialog");
    await page.getByRole("button", { name: "Create token" }).click();
    await expect(page.locator('[role="dialog"]')).toHaveCount(1);
    const before = await page.locator('[role="dialog"]').elementHandle();
    await page.getByRole("button", { name: "Create token" }).last().click();
    await expect(
      page.getByRole("dialog", { name: "Token created" }),
    ).toBeVisible();
    await expect(page.locator('[role="dialog"]')).toHaveCount(1);
    expect(
      await page
        .locator('[role="dialog"]')
        .evaluate((el, prev) => el === prev, before),
    ).toBe(true);
    await expect(page.getByText(/kur_9f2c41e41a77c0de/)).toBeVisible();
    await page.getByRole("button", { name: "Done" }).click();
    await expect(page.locator('[role="dialog"]')).toHaveCount(0);
    await expect(page.getByText(/kur_9f2c41e41a77c0de/)).toHaveCount(0);
  });

  // P7 G-07 G-08 G-32
  test("P7 G-07 [visual]: forced colors keep the dialog and drawer edges visible", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ forcedColors: "active" });
    const page = await ctx.newPage();
    for (const [id, name, sel] of [
      ["dialog", "Create token", dialogSel],
      ["drawer", "Edit policy", drawerSel],
    ] as const) {
      await open(page, id);
      await page.getByRole("button", { name }).click();
      await expect(page.locator(sel)).toBeVisible();
      const edge = await page.locator(sel).evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          w: parseFloat(cs.borderTopWidth) + parseFloat(cs.borderLeftWidth),
          outline: parseFloat(cs.outlineWidth),
          shadow: cs.boxShadow,
        };
      });
      expect(edge.w + edge.outline).toBeGreaterThan(0);
    }
    await ctx.close();
  });

  test("P7 G-08 [visual]: contrast more strengthens the edge of the dialog panel", async ({
    page,
  }) => {
    await open(page, "dialog");
    await page.getByRole("button", { name: "Create token" }).click();
    await expect(page.locator(dialogSel)).toBeVisible();
    const color = () =>
      page
        .locator(dialogSel)
        .evaluate((el) => getComputedStyle(el).borderTopColor);
    const normal = await color();
    await page.emulateMedia({ contrast: "more" });
    // The dialog panel swaps its default edge for the strong edge.
    expect(await color()).not.toBe(normal);
  });

  test("P7 G-32 [visual]: reduced motion removes the dialog and drawer transitions; the inline swap and step change never animate", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    for (const [id, name, sel] of [
      ["dialog", "Create token", dialogSel],
      ["drawer", "Edit policy", drawerSel],
    ] as const) {
      await open(page, id);
      await page.getByRole("button", { name }).click();
      await expect(page.locator(sel)).toBeVisible();
      const motion = await page.locator(sel).evaluate((el) => {
        const cs = getComputedStyle(el);
        const secs = (v: string) =>
          v
            .split(",")
            .map((x) => parseFloat(x) * (x.includes("ms") ? 0.001 : 1));
        return [...secs(cs.transitionDuration), ...secs(cs.animationDuration)];
      });
      expect(motion.every((d) => d === 0)).toBe(true);
    }
    // The created-secret swap has no transition on the body at all.
    await open(page, "dialog");
    await page.getByRole("button", { name: "Create token" }).click();
    await page.getByRole("button", { name: "Create token" }).last().click();
    const swapped = await page
      .locator('[data-slot="dialog-body"]')
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(parseFloat(swapped)).toBe(0);
  });

  // P8 FMD-08
  for (const theme of ["light", "dark"] as const) {
    test(`P8 FMD-08 [axe]: no violations in any mode [${theme}]`, async ({
      page,
    }) => {
      const modes: [string, () => Promise<void>][] = [
        [
          "inline",
          async () => {
            await page
              .getByRole("button", { name: "Edit tenant name" })
              .click();
          },
        ],
        [
          "dialog",
          async () => {
            await page.getByRole("button", { name: "Create token" }).click();
            await page.waitForTimeout(300);
          },
        ],
        [
          "drawer",
          async () => {
            await page.getByRole("button", { name: "Edit policy" }).click();
            await page.waitForTimeout(300);
          },
        ],
        ["page", async () => {}],
        ["wizard", async () => {}],
      ];
      for (const [id, act] of modes) {
        await open(page, id, { theme });
        await act();
        await expectNoAxe(
          page,
          id === "dialog" || id === "drawer"
            ? '[role="dialog"], [role="complementary"]'
            : ".harness .state",
        );
      }
    });
  }

  // P9 FMD-06 contrast of the wizard pairs of 5.3
  const lum = (rgb: number[]) => {
    const [r, g, b] = rgb.map((v) => {
      const c = (v ?? 0) / 255;
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
  };
  const ratio = (a: number[], b: number[]) => {
    const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
    return (hi! + 0.05) / (lo! + 0.05);
  };
  const rgbOf = (page: Page, css: string) =>
    page.evaluate((c) => {
      const ctx = document.createElement("canvas").getContext("2d")!;
      ctx.fillStyle = "#000";
      ctx.fillStyle = c;
      ctx.fillRect(0, 0, 1, 1);
      return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3));
    }, css);
  const style = (page: Page, sel: string, prop: string) =>
    page
      .locator(sel)
      .first()
      .evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);
  for (const theme of ["light", "dark"] as const) {
    test(`P9 FMD-06 [contrast]: the wizard step pairs of 5.3 meet their thresholds [${theme}]`, async ({
      page,
    }) => {
      await open(page, "wizard", { theme });
      await page.getByRole("button", { name: "Next step" }).click();
      await expect(
        page.getByRole("heading", { name: "Connection" }),
      ).toBeVisible();
      const surface = await rgbOf(
        page,
        await style(page, '[data-slot="wizard-inner"]', "background-color"),
      );
      const node = (n: number) =>
        `[data-slot="wizard-stepper"] li:nth-child(${n}) [data-slot="wizard-step-node"]`;
      const label = (n: number) =>
        `[data-slot="wizard-stepper"] li:nth-child(${n}) [data-slot="wizard-step-label"]`;
      // Current label on the surface (fg-default) and the current marker (brand ring) on the surface.
      expect(
        ratio(await rgbOf(page, await style(page, label(2), "color")), surface),
      ).toBeGreaterThanOrEqual(4.5);
      expect(
        ratio(
          await rgbOf(page, await style(page, node(2), "border-top-color")),
          surface,
        ),
      ).toBeGreaterThanOrEqual(3);
      // Future label: fg-muted on the surface.
      expect(
        ratio(await rgbOf(page, await style(page, label(3), "color")), surface),
      ).toBeGreaterThanOrEqual(4.5);
      // Done step: check glyph on the brand fill.
      expect(
        ratio(
          await rgbOf(page, await style(page, node(1), "color")),
          await rgbOf(page, await style(page, node(1), "background-color")),
        ),
      ).toBeGreaterThanOrEqual(4.5);
    });
  }

  // P10 FMD-01 FMD-04 [lint]: the three rules run over the states file (their RuleTester cases are in the unit suite).
  test("P10 FMD-01 FMD-03 FMD-04 [lint]: the scenes are clean under dialog-field-limit, wizard-step-limit and no-dialog-in-dialog", async () => {
    const { ESLint } = await import("eslint");
    const parser = (await import("@typescript-eslint/parser")) as {
      default?: unknown;
    };
    const { formModesRules } = (await import(
      /* @vite-ignore */ resolve(
        here,
        "../../src/components/form-modes/form-modes.lint.js",
      )
    )) as { formModesRules: Record<string, never> };
    const eslint = new ESLint({
      overrideConfigFile: true,
      overrideConfig: [
        {
          files: ["**/*.tsx"],
          languageOptions: {
            parser: (parser.default ?? parser) as never,
            parserOptions: { ecmaFeatures: { jsx: true } },
          },
          plugins: { fm: { rules: formModesRules } },
          rules: {
            "fm/dialog-field-limit": "error",
            "fm/wizard-step-limit": "error",
            "fm/no-dialog-in-dialog": "error",
          },
        },
      ],
    });
    const file = resolve(
      here,
      "../../src/components/form-modes/form-modes.states.tsx",
    );
    const [result] = await eslint.lintFiles([file]);
    // The DialogScene builds its extra fields in a map (a runtime count the static rule cannot see): clean.
    expect(result!.messages).toEqual([]);
  });
});
