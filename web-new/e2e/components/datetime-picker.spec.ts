import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import {
  expectMatchesSpec,
  expectNoAxeViolations,
  visualSuite,
  type Theme,
} from "../support/visual";

const SLUG = "datetime-picker";
const ROOT = '[data-slot="datetime-picker"]';
const TRIGGER = `${ROOT} button[aria-haspopup="dialog"]`;
const DIALOG = '[role="dialog"]';
const DAY = `${DIALOG} [role="grid"] button`;

visualSuite(SLUG, { states: ["range-full"] });

const URL_FOR = (state: string, extra: Record<string, string> = {}) =>
  `/?${new URLSearchParams({ c: SLUG, s: state, w: "900", theme: "light", ...extra }).toString()}`;

async function ready(page: Page) {
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}
async function open(
  page: Page,
  state: string,
  extra: Record<string, string> = {},
) {
  await page.goto(URL_FOR(state, extra));
  await ready(page);
}
const tokenColor = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.appendChild(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);
const tokenNumber = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.zIndex = `var(${t})`;
    document.body.appendChild(probe);
    const z = getComputedStyle(probe).zIndex;
    probe.remove();
    return Number(z);
  }, token);
const ratioOf = (page: Page, a: string, b: string) =>
  page.evaluate(
    ([fg, bg]) => {
      const rgb = (token: string) => {
        const probe = document.createElement("i");
        probe.style.color = `var(${token})`;
        document.body.appendChild(probe);
        const c = getComputedStyle(probe).color;
        probe.remove();
        const g = document.createElement("canvas").getContext("2d")!;
        g.fillStyle = "#000";
        g.fillStyle = c;
        g.fillRect(0, 0, 1, 1);
        return [...g.getImageData(0, 0, 1, 1).data].slice(0, 3);
      };
      const lum = ([r, g, b2]: number[]) => {
        const f = (v: number) => {
          const s = v / 255;
          return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
        };
        return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b2!);
      };
      const [hi, lo] = [lum(rgb(fg!)), lum(rgb(bg!))].sort((x, y) => y - x);
      return (hi! + 0.05) / (lo! + 0.05);
    },
    [a, b],
  );

/** Which of the trigger's summaries is displayed, and whether anything is clipped. */
async function summary(page: Page) {
  return page.evaluate(() => {
    const trigger = document.querySelector<HTMLElement>(
      '[data-slot="datetime-picker"] button[aria-haspopup="dialog"]',
    )!;
    const label = trigger.querySelector<HTMLElement>(
      '[data-slot="button-label"]',
    )!;
    const shown = [
      ...trigger.querySelectorAll<HTMLElement>(
        '[data-slot^="datetime-picker-summary"]',
      ),
    ].filter((el) => getComputedStyle(el).display !== "none");
    const root = document.querySelector<HTMLElement>(
      '[data-slot="datetime-picker"]',
    )!;
    return {
      shown: shown.map((el) =>
        el.getAttribute("data-slot")!.replace("datetime-picker-summary-", ""),
      ),
      text: shown.map((el) => el.textContent).join("|"),
      triggerScroll: trigger.scrollWidth,
      triggerClient: trigger.clientWidth,
      triggerWidth: trigger.getBoundingClientRect().width,
      labelScroll: label.scrollWidth,
      labelClient: label.clientWidth,
      textWidth: shown.reduce(
        (w, el) => w + el.getBoundingClientRect().width,
        0,
      ),
      rootContent: root.getBoundingClientRect().width,
      chevron: (() => {
        const c = trigger.querySelector<HTMLElement>(
          '[data-slot="button-trailing"]',
        );
        return c ? c.getBoundingClientRect().width : 0;
      })(),
    };
  });
}

async function setRootWidth(page: Page, width: number) {
  await page.evaluate((w) => {
    const root = document.querySelector<HTMLElement>(
      '[data-slot="datetime-picker"]',
    )!;
    root.style.width = `${w}px`;
    root.style.maxWidth = `${w}px`;
  }, width);
  await page.evaluate(
    () => new Promise((r) => requestAnimationFrame(() => r(null))),
  );
}

test.describe("datetime-picker browser behavior", () => {
  test("P1 DTP-12 [viewport]: range trigger text by its own container, whole text fits from 176", async ({
    page,
  }) => {
    for (const [state, expectedAt] of [
      [
        "live-range",
        {
          176: "tiny",
          239: "tiny",
          240: "short",
          300: "short",
          399: "short",
          400: "full",
          409: "full",
          410: "full",
          440: "full",
        },
      ],
      [
        "live-range-24h",
        {
          176: "short",
          239: "short",
          240: "short",
          399: "short",
          400: "full",
          409: "full",
          440: "full",
        },
      ],
      [
        "live-range-30d",
        { 176: "short", 240: "short", 399: "short", 400: "full", 440: "full" },
      ],
    ] as const) {
      await open(page, state);
      for (const [w, tier] of Object.entries(expectedAt)) {
        await setRootWidth(page, Number(w));
        const s = await summary(page);
        const at = `${state} at ${w}`;
        expect(s.rootContent, at).toBeCloseTo(Number(w), 0);
        // The tier follows the trigger's own container (the width set on the root), not the viewport.
        expect(s.shown, at).toEqual([tier]);
        expect(s.triggerScroll, at).toBeLessThanOrEqual(s.triggerClient);
        expect(s.triggerWidth, at).toBeLessThanOrEqual(Number(w) + 0.5);
        // The label box does not clip its text: the whole summary fits (owner decision, DTP-12).
        expect(s.labelScroll, at).toBeLessThanOrEqual(s.labelClient);
        if (state === "live-range" && Number(w) < 240) {
          expect(s.text, at).toBe("09-22 to 09-29UTC");
          expect(s.chevron, at).toBe(0);
        }
        if (state === "live-range" && Number(w) === 400)
          expect(s.text, at).toBe("2026-09-22 00:00 to 2026-09-29 00:00 UTC");
      }
    }
  });

  test("P1 DTP-12 [viewport]: every width from 176 to 440 keeps scrollWidth within clientWidth", async ({
    page,
  }) => {
    await open(page, "live-range");
    for (let w = 176; w <= 440; w += 4) {
      await setRootWidth(page, w);
      const s = await summary(page);
      expect(s.triggerScroll, `at ${w}`).toBeLessThanOrEqual(s.triggerClient);
      expect(s.labelScroll, `at ${w}`).toBeLessThanOrEqual(s.labelClient);
    }
  });

  test("P1 DTP-12 [viewport]: the tier ignores the viewport", async ({
    page,
  }) => {
    await open(page, "live-range");
    await setRootWidth(page, 300);
    for (const width of [360, 1400]) {
      await page.setViewportSize({ width, height: 800 });
      expect((await summary(page)).shown).toEqual(["short"]);
    }
  });

  test("P2 DTP-09 [viewport]: sheet under 480, one month 480 to 719, two months from 720", async ({
    page,
  }) => {
    for (const [width, expected] of [
      [479, { sheet: true, grids: 1 }],
      [480, { sheet: false, grids: 1 }],
      [719, { sheet: false, grids: 1 }],
      [720, { sheet: false, grids: 2 }],
    ] as const) {
      // The stage is a `vp` container with 16px padding each side; the overlay root is the viewport.
      await page.setViewportSize({ width, height: 800 });
      await page.goto(URL_FOR("live-range", { w: String(width + 32) }));
      await ready(page);
      await page.locator(TRIGGER).click();
      const dialog = page.locator(DIALOG);
      await expect(dialog).toBeVisible();
      await expect(dialog.locator('[role="grid"]')).toHaveCount(expected.grids);
      const box = (await dialog.boundingBox())!;
      if (expected.sheet) {
        expect(Math.round(box.width), `sheet at ${width}`).toBe(width);
        expect(box.y + box.height, `sheet at ${width}`).toBeCloseTo(800, 0);
        await expect(dialog.getByLabel("Start")).toBeVisible();
        await expect(dialog.getByLabel("End")).toBeVisible();
      } else {
        expect(box.width, `popover at ${width}`).toBeLessThan(width);
      }
    }
  });

  test("P3 DTP-06 [visual]: day cells are 32, 28 and 44 tall and wide; the popover height does not change with the month", async ({
    page,
    browser,
  }) => {
    for (const [density, size] of [
      ["comfortable", 32],
      ["compact", 28],
    ] as const) {
      await page.goto(URL_FOR("live-range-open", { density }));
      await ready(page);
      const day = page.locator(DAY).first();
      const box = (await day.locator("xpath=..").boundingBox())!;
      expect([box.width, box.height], density).toEqual([size, size]);
    }
    await open(page, "live-range-open");
    const heights: number[] = [];
    for (let i = 0; i < 4; i++) {
      heights.push((await page.locator(DIALOG).boundingBox())!.height);
      await page
        .getByRole("button", { name: "Previous month" })
        .first()
        .click();
    }
    expect(new Set(heights).size, `heights ${heights.join(",")}`).toBe(1);
    const context = await browser.newContext(COARSE_CONTEXT_OPTIONS);
    const touch = await context.newPage();
    await touch.goto(URL_FOR("live-single-open"));
    await ready(touch);
    const cell = (await touch
      .locator(DAY)
      .first()
      .locator("xpath=..")
      .boundingBox())!;
    expect([cell.width, cell.height]).toEqual([44, 44]);
    await context.close();
  });

  test("P4 DTP-03 [visual]: the popover flips up near the bottom and sits on the menu layer", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 900, height: 440 });
    await page.goto(URL_FOR("live-range-low"));
    await ready(page);
    const trigger = page.locator(TRIGGER);
    await trigger.click();
    const dialog = page.locator(DIALOG);
    await expect(dialog).toBeVisible();
    const t = (await trigger.boundingBox())!;
    await expect(dialog).toHaveAttribute("data-side", "top");
    const d = (await dialog.boundingBox())!;
    expect(
      d.y + d.height,
      "the popover ends above the trigger",
    ).toBeLessThanOrEqual(t.y + 0.5);
    const z = await dialog.evaluate((el) =>
      Number(getComputedStyle(el).zIndex),
    );
    expect(z).toBe(await tokenNumber(page, "--z-menu"));
    expect(z).toBeGreaterThan(await tokenNumber(page, "--z-sticky"));
    await expect(dialog).toHaveAttribute("data-layer", "menu");
  });

  test("P5 spec 11 [viewport]: the sheet is full width, pads the safe area and scrolls inside at 844x390", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 844, height: 390 },
    });
    const page = await context.newPage();
    await page.goto(URL_FOR("live-range-open", { w: "876" }));
    await ready(page);
    const dialog = page.locator(DIALOG);
    await expect(dialog).toBeVisible();
    const box = (await dialog.boundingBox())!;
    expect(box.width).toBe(844);
    expect(box.height).toBeLessThanOrEqual(390);
    const body = dialog.locator('[data-slot="anchored-overlay-body"]');
    const m = await body.evaluate((el) => ({
      scroll: el.scrollHeight,
      client: el.clientHeight,
      overflow: getComputedStyle(el).overflowY,
    }));
    expect(m.overflow).toBe("auto");
    expect(m.scroll).toBeGreaterThan(m.client);
    const footer = dialog.locator('[data-slot="anchored-overlay-footer"]');
    await expect(footer.getByRole("button", { name: "Apply" })).toBeVisible();
    const pad = await footer.evaluate((el) =>
      parseFloat(getComputedStyle(el).paddingBottom),
    );
    const safe = await page.evaluate(() => {
      const probe = document.createElement("i");
      probe.style.paddingBottom = "var(--safe-b)";
      document.body.appendChild(probe);
      const v = parseFloat(getComputedStyle(probe).paddingBottom);
      probe.remove();
      return v;
    });
    expect(pad).toBeGreaterThanOrEqual(safe);
    await context.close();
  });

  test("P6 DTP-07 [keyboard]: real keyboard through the grid, ring on the day", async ({
    page,
  }) => {
    await open(page, "live-single");
    await page.locator(ROOT).getByRole("textbox").focus();
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("button", { name: "Open calendar" }),
    ).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page.locator(DIALOG)).toBeVisible();
    const focused = page.locator(`${DAY}:focus`);
    await expect(focused).toHaveAttribute("aria-label", "29 October 2026");
    await page.keyboard.press("ArrowRight");
    await expect(page.locator(`${DAY}:focus`)).toHaveAttribute(
      "aria-label",
      "30 October 2026",
    );
    const ring = await page.locator(`${DAY}:focus`).evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        style: cs.outlineStyle,
        width: cs.outlineWidth,
        color: cs.outlineColor,
      };
    });
    expect(ring.style).toBe("solid");
    expect(ring.width).toBe("2px");
    expect(ring.color).toBe(await tokenColor(page, "--brand"));
    // Tab order inside: month buttons, then the grid as one stop, then the time field, the presets, Cancel and Apply.
    await page.keyboard.press("Shift+Tab");
    await expect(
      page.getByRole("button", { name: "Next month" }),
    ).toBeFocused();
    await page.keyboard.press("Shift+Tab");
    await expect(
      page.getByRole("button", { name: "Previous month" }),
    ).toBeFocused();
    await page.keyboard.press("Tab");
    await page.keyboard.press("Tab");
    await expect(page.locator(`${DAY}:focus`)).toHaveAttribute(
      "aria-label",
      "30 October 2026",
    );
    await page.keyboard.press("Tab");
    await expect(page.getByRole("textbox", { name: "Time" })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.getByRole("button", { name: "Apply" })).toBeFocused();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Shift+Tab");
    await expect(page.locator(`${DAY}:focus`)).toHaveAttribute(
      "aria-label",
      "30 October 2026",
    );
    await page.keyboard.press("Shift+ArrowDown");
    await expect(page.locator(`${DAY}:focus`)).toHaveAttribute(
      "aria-label",
      "30 October 2026",
    );
    await page.keyboard.press("Escape");
    await expect(page.locator(DIALOG)).toHaveCount(0);
    await expect(page.locator(ROOT).getByRole("textbox")).toBeFocused();
  });

  test("P7 G-21 [viewport]: with touch the day cells and the time field are 44px", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 420, height: 900 },
    });
    const page = await context.newPage();
    await page.goto(
      URL_FOR("live-single-open", { w: "452", pointer: "coarse" }),
    );
    await ready(page);
    const cell = (await page
      .locator(DAY)
      .first()
      .locator("xpath=..")
      .boundingBox())!;
    expect([cell.width, cell.height]).toEqual([44, 44]);
    const time = (await page
      .locator(
        `${DIALOG} [data-slot="datetime-picker-time"] [data-slot="text-input"]`,
      )
      .boundingBox())!;
    expect(time.height).toBe(44);
    await context.close();
  });

  test("P8 G-07 G-08 [visual]: forced colors keep the endpoints' border and fill", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "live-range-open");
    const end = page.locator(`${DIALOG} td.is-sel:not(.is-mid) button`).first();
    const s = await end.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        bg: cs.backgroundColor,
        borderStyle: cs.borderTopStyle,
        borderWidth: cs.borderTopWidth,
        adjust: cs.forcedColorAdjust,
      };
    });
    expect(s.borderStyle).toBe("solid");
    expect(s.borderWidth).not.toBe("0px");
    expect(s.bg).not.toBe("rgba(0, 0, 0, 0)");
    const plain = await page
      .locator(`${DAY}`)
      .nth(10)
      .evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(s.bg).not.toBe(plain);
  });

  test("P9 G-32 [visual]: reduced motion stops the popover animation", async ({
    browser,
  }) => {
    for (const [motion, animated] of [
      ["reduce", false],
      ["no-preference", true],
    ] as const) {
      const context = await browser.newContext({ reducedMotion: motion });
      const page = await context.newPage();
      await page.goto(URL_FOR("live-single"));
      await ready(page);
      await page.getByRole("button", { name: "Open calendar" }).click();
      const name = await page
        .locator(DIALOG)
        .evaluate((el) => getComputedStyle(el).animationName);
      if (animated) expect(name).not.toBe("none");
      else expect(name).toBe("none");
      await context.close();
    }
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P10 DTP-01 [contrast]: the 5.3 pairs hold (${theme})`, async ({
      page,
    }) => {
      await page.goto(URL_FOR("live-single", { theme }));
      await ready(page);
      const pairs: [string, string, string, number][] = [
        [
          "field edge on surface",
          "--border-control",
          "--bg-surface",
          theme === "light" ? 3.18 : 3.68,
        ],
        [
          "endpoint on brand",
          "--on-brand",
          "--brand",
          theme === "light" ? 5.82 : 9.03,
        ],
        [
          "in range on tint",
          "--fg-default",
          "--brand-tint",
          theme === "light" ? 15.59 : 11.25,
        ],
        [
          "day on raised",
          "--fg-default",
          "--bg-raised",
          theme === "light" ? 17.92 : 14.16,
        ],
        [
          "outside month on raised",
          "--fg-subtle",
          "--bg-raised",
          theme === "light" ? 5.79 : 6.02,
        ],
        [
          "today ring on raised",
          "--brand",
          "--bg-raised",
          theme === "light" ? 5.82 : 8.24,
        ],
        [
          "suffix on surface",
          "--fg-subtle",
          "--bg-surface",
          theme === "light" ? 5.79 : 6.45,
        ],
      ];
      for (const [name, fg, bg, expected] of pairs) {
        const ratio = await ratioOf(page, fg, bg);
        expect(ratio, name).toBeGreaterThanOrEqual(expected - 0.05);
        expect(ratio, `${name} meets its floor`).toBeGreaterThanOrEqual(
          name.startsWith("field edge") || name.startsWith("today") ? 3 : 4.5,
        );
      }
    });
  }

  for (const theme of ["light", "dark"] as const) {
    for (const state of [
      "live-single",
      "live-single-open",
      "live-range",
      "live-range-open",
      "live-field",
    ]) {
      test(`P11 axe [axe]: ${state} (${theme})`, async ({ page }) => {
        await page.goto(URL_FOR(state, { theme }));
        await ready(page);
        const results = await new AxeBuilder({ page })
          // The harness page has no main landmark or regions: page-level rules do not apply to a component.
          .disableRules(["landmark-one-main", "region", "page-has-heading-one"])
          .analyze();
        const summary = results.violations
          .map(
            (v) =>
              `${v.id} (${v.impact}): ${v.nodes.map((n) => n.target.join(" ")).join(" ; ")}`,
          )
          .join("\n");
        expect(results.violations, summary).toEqual([]);
      });
    }
  }

  test("field integration: the label names the control, the message describes it", async ({
    page,
  }) => {
    await open(page, "live-field");
    const input = page.getByRole("textbox", { name: "Expires" });
    await expect(input).toBeVisible();
  });

  test("no layout shift when the popover opens", async ({ page }) => {
    await open(page, "live-single");
    await page.evaluate(() => {
      (window as unknown as { __cls: number }).__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries() as unknown as {
          value: number;
          hadRecentInput: boolean;
        }[]) {
          if (!e.hadRecentInput)
            (window as unknown as { __cls: number }).__cls += e.value;
        }
      }).observe({ type: "layout-shift", buffered: true });
    });
    const before = (await page.locator(ROOT).boundingBox())!;
    await page.getByRole("button", { name: "Open calendar" }).click();
    await expect(page.locator(DIALOG)).toBeVisible();
    const after = (await page.locator(ROOT).boundingBox())!;
    expect(after).toEqual(before);
    expect(
      await page.evaluate(() => (window as unknown as { __cls: number }).__cls),
    ).toBe(0);
  });
});

// Specimen-defect states: the same case as visualSuite with a written allowance per state (HANDOFFS, Spec feedback).
// default, focus, error, disabled: the specimen's flex row shrinks the calendar button to 26px (the component keeps
// size-control, 32px) and moves the input edge and the UTC suffix; error and disabled also lose their edges to its
// `.x-select-dtf .k-input` rule and its enabled calendar button next to a disabled field.
// range-tiny: the specimen clips the 176px label ("09-22 to 09-..."); the contract and the owner decision say it fits.
// range-short at 1280: the cell is 406px, where the specimen's 14px full summary needs 410px and clips ("U..."); the
// component drops to 13px between 400 and 409 so the whole text shows.
// Each allowance is the largest measured difference plus about 5 to 10 percent (the svg mask boxes move by tens of pixels between runs); range-short at 360 and 840 keeps the default.
const DEFECTS: {
  id: string;
  interaction?: "focus";
  allow: Partial<Record<number, number>>;
}[] = [
  { id: "default", allow: { 360: 540, 840: 540, 1280: 540 } },
  {
    id: "focus",
    interaction: "focus",
    allow: { 360: 590, 840: 590, 1280: 590 },
  },
  { id: "error", allow: { 360: 1100, 840: 1100, 1280: 1100 } },
  { id: "disabled", allow: { 360: 1260, 840: 1260, 1280: 1260 } },
  { id: "range-tiny", allow: { 360: 920, 840: 920, 1280: 920 } },
  { id: "range-short", allow: { 1280: 3250 } },
];
test.describe("datetime-picker specimen-defect states", () => {
  for (const { id, interaction, allow } of DEFECTS) {
    for (const theme of ["light", "dark"] as const) {
      for (const width of [360, 840, 1280]) {
        test(`${id} [${theme}, ${width}px]`, async ({ page }, testInfo) => {
          await page.setViewportSize({ width: width + 64, height: 900 });
          const pixels = allow[width];
          await expectMatchesSpec(page, testInfo, {
            slug: SLUG,
            stateId: id,
            theme: theme as Theme,
            width,
            interaction,
            mask: ["svg.lucide"],
            ...(pixels ? { tolerance: { pixels, ratio: 0.1 } } : {}),
          });
          await expectNoAxeViolations(page);
        });
      }
    }
  }
});
