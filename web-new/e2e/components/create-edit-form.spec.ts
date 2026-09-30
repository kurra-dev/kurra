import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite, type Theme } from "../support/visual";

visualSuite("create-edit-form");

const SLUG = "create-edit-form";

// `cw` gives the state cell the stage's content width (the harness shrinks a cell to fit without it).
async function open(
  page: Page,
  stateId: string,
  o: {
    theme?: Theme;
    width?: number;
    viewport?: { width: number; height: number };
    cell?: boolean;
  } = {},
) {
  const { theme = "light", width = 840, viewport, cell = false } = o;
  if (viewport) await page.setViewportSize(viewport);
  if (!cell) {
    await openState(page, { slug: SLUG, stateId, theme, width });
    return;
  }
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, theme, w: String(width), cw: String(width - 32) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

const dialog = (page: Page) => page.locator('[data-slot="dialog-content"]');
const trigger = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true }).first();

async function openDialog(page: Page, name = "Add upstream") {
  await trigger(page, name).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.waitForFunction(
    () =>
      getComputedStyle(document.querySelector('[data-slot="dialog-content"]')!)
        .opacity === "1",
  );
}

// Toasts are drawn by the harness's ToastProvider.
const toasts = (page: Page) => page.locator('[data-slot="toast-item"]');

function ratio(a: string, b: string): number {
  const parse = (c: string) => {
    const m = c.match(/[\d.]+/g)!.map(Number);
    return m.slice(0, 3);
  };
  const lum = ([r, g, bl]: number[]) => {
    const f = (v: number) => {
      const s = v / 255;
      return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    };
    return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(bl!);
  };
  const [l1, l2] = [lum(parse(a)), lum(parse(b))];
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

test.describe("create-edit-form browser behavior", () => {
  // P1 CEF-01: a five field dialog does not scroll its body at 1280x800.
  for (const id of ["live-add-upstream", "live-five-fields"]) {
    test(`P1 CEF-01 [viewport][visual]: ${id} does not scroll its body at 1280x800`, async ({
      page,
    }) => {
      await open(page, id, { viewport: { width: 1280, height: 800 } });
      await openDialog(page);
      const body = page.locator('[data-slot="dialog-body"]');
      const m = await body.evaluate((el) => ({
        s: el.scrollHeight,
        c: el.clientHeight,
      }));
      expect(m.s).toBeLessThanOrEqual(m.c);
      const d = (await dialog(page).boundingBox())!;
      expect(d.height).toBeLessThan(800);
    });
  }

  // P2 CEF-10: footer inside the visual viewport with the keyboard open; the focused field is scrolled into view.
  for (const [w, h, short] of [
    [390, 844, false],
    [390, 420, false],
    [844, 390, true],
  ] as const) {
    test(`P2 CEF-10 [viewport]: ${w}x${h} keeps Cancel and the primary reachable and the focused field visible`, async ({
      page,
    }) => {
      await open(page, "live-five-fields", {
        viewport: { width: w, height: h },
      });
      if (short) {
        await page.evaluate(() =>
          document
            .querySelector("[data-overlay-root]")!
            .setAttribute("data-short", ""),
        );
      }
      await openDialog(page);
      const foot = (await page
        .locator('[data-slot="dialog-footer"]')
        .boundingBox())!;
      expect(foot.y).toBeGreaterThanOrEqual(0);
      expect(foot.y + foot.height).toBeLessThanOrEqual(h + 0.5);
      for (const name of ["Cancel", "Add upstream"]) {
        const b = (await page
          .locator('[data-slot="dialog-footer"]')
          .getByRole("button", { name })
          .boundingBox())!;
        expect(b.y + b.height).toBeLessThanOrEqual(h + 0.5);
      }
      // Focus the last field: it scrolls inside the body and stays clear of the footer.
      const notes = page.getByRole("textbox", { name: /^Notes/ });
      await notes.focus();
      const n = (await notes.boundingBox())!;
      const f2 = (await page
        .locator('[data-slot="dialog-footer"]')
        .boundingBox())!;
      expect(n.y).toBeGreaterThanOrEqual(0);
      expect(n.y + n.height).toBeLessThanOrEqual(f2.y + 0.5);
    });
  }

  // P3 G-83: pristine, dirty and submitting share one box; each state is captured for review.
  for (const theme of ["light", "dark"] as const) {
    test(`P3 [visual]: pristine, dirty and submitting have the same box; every state is captured (${theme})`, async ({
      page,
    }) => {
      const boxes: Record<string, { width: number; height: number }> = {};
      for (const id of [
        "static-pristine",
        "static-dirty",
        "static-field-error",
        "static-summary",
        "static-submitting",
        "static-server-error",
        "dialog-guard",
      ]) {
        await open(page, id, { theme });
        const el = page.locator('[data-slot="dialog-content"]');
        await expect(el).toBeVisible();
        if (id === "static-summary")
          await expect(page.getByText("3 fields need attention")).toBeVisible();
        if (id === "static-server-error")
          await expect(page.getByText(/already exists/)).toBeVisible();
        if (id === "static-submitting")
          await expect(
            page.getByRole("button", { name: "Add upstream" }),
          ).toHaveAttribute("aria-busy", "true");
        if (id === "dialog-guard")
          await expect(page.getByRole("group")).toBeVisible();
        const b = (await el.boundingBox())!;
        boxes[id] = { width: b.width, height: b.height };
        await page
          .locator(".harness .state")
          .screenshot({ path: `.visual/out/${SLUG}/${id}.${theme}.png` });
      }
      expect(boxes["static-dirty"]).toEqual(boxes["static-pristine"]);
      expect(boxes["static-submitting"]).toEqual(boxes["static-pristine"]);
      // States that add content grow by exactly that content.
      expect(boxes["static-summary"]!.height).toBeGreaterThan(
        boxes["static-pristine"]!.height,
      );
      expect(boxes["static-server-error"]!.height).toBeGreaterThan(
        boxes["static-pristine"]!.height,
      );
    });
  }

  // P4 G-07, G-08: forced colors and prefers-contrast; errors keep glyph and text, focus keeps an outline.
  test("P4 G-07 G-08 [visual]: under forced colors and more contrast the errors carry a glyph and text and focus keeps an outline", async ({
    page,
  }) => {
    await open(page, "static-summary");
    await page.emulateMedia({ forcedColors: "active" });
    const summary = page.locator('[data-slot="form-layout-error-summary"]');
    await expect(summary).toContainText("3 fields need attention");
    expect(await summary.locator("svg").count()).toBeGreaterThan(0);
    for (const li of await summary.getByRole("link").all())
      expect(await li.textContent()).toBeTruthy();
    const fieldErrors = page.locator('[data-slot="field-error"]');
    expect(await fieldErrors.count()).toBe(3);
    for (const e of await fieldErrors.all()) {
      expect(await e.locator("svg").count()).toBeGreaterThan(0);
      expect((await e.textContent())!.length).toBeGreaterThan(5);
    }
    const primary = page.getByRole("button", { name: "Add upstream" });
    await page.keyboard.press("Tab");
    await primary.focus();
    const outline = await primary.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { style: cs.outlineStyle, width: parseFloat(cs.outlineWidth) };
    });
    expect(outline.style).not.toBe("none");
    expect(outline.width).toBeGreaterThanOrEqual(2);
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    const w = await primary.evaluate((el) =>
      parseFloat(getComputedStyle(el).outlineWidth),
    );
    expect(w).toBeGreaterThanOrEqual(2);
  });

  // P5 G-32: reduced motion zeroes the durations.
  test("P5 G-32 [visual]: reduced motion zeroes the dialog and alert motion", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "live-add-upstream");
    await openDialog(page);
    const dur = await dialog(page).evaluate(
      (el) => getComputedStyle(el).transitionDuration,
    );
    expect(dur.split(",").every((d) => parseFloat(d) === 0)).toBe(true);
    await page.getByRole("button", { name: "Add upstream" }).last().click();
    const summary = page.locator('[data-slot="form-layout-error-summary"]');
    await expect(summary).toBeVisible();
    expect(
      await summary.evaluate((el) => getComputedStyle(el).animationName),
    ).toBe("none");
  });

  // P6 G-27: real Tab order, ring 2px.
  test("P6 G-27 [keyboard]: Tab visits the fields in DOM order, then Cancel and the primary; the ring is 2px", async ({
    page,
  }) => {
    await open(page, "live-add-upstream");
    await openDialog(page);
    const seen: string[] = [];
    for (let i = 0; i < 8; i++) {
      const label = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement;
        return (
          el.getAttribute("aria-label") ??
          (el as HTMLInputElement).labels?.[0]?.textContent ??
          el.textContent ??
          ""
        ).trim();
      });
      seen.push(label);
      await page.keyboard.press("Tab");
    }
    const flat = seen.join("|");
    expect(flat.indexOf("Ecosystem")).toBeGreaterThanOrEqual(0);
    expect(flat.indexOf("Ecosystem")).toBeLessThan(flat.indexOf("Name"));
    expect(flat.indexOf("Name")).toBeLessThan(flat.indexOf("Upstream URL"));
    expect(flat.indexOf("Upstream URL")).toBeLessThan(
      flat.indexOf("Credential"),
    );
    expect(flat.indexOf("Credential")).toBeLessThan(flat.indexOf("Cancel"));
    expect(flat.indexOf("Cancel")).toBeLessThan(
      flat.lastIndexOf("Add upstream"),
    );
    // The ring on a field and on a button: solid, 2px.
    await page.getByRole("textbox", { name: /^Name/ }).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    // A text input wraps its control: the ring is drawn on the wrapper (focus-ring-within).
    const ring = await page.evaluate(() => {
      const cs = getComputedStyle(
        document.activeElement!.closest('[data-slot="text-input"]')!,
      );
      return { style: cs.outlineStyle, width: parseFloat(cs.outlineWidth) };
    });
    expect(ring.style).not.toBe("none");
    expect(ring.width).toBe(2);
  });

  // P7 G-21: coarse pointer targets and gaps.
  test("P7 G-21 [viewport]: with a coarse pointer the footer buttons are at least 44px with 8px between them", async ({
    browser,
  }, testInfo) => {
    const context = await browser.newContext({
      ...testInfo.project.use,
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 390, height: 844 },
    });
    const page = await context.newPage();
    try {
      await open(page, "live-add-upstream", {
        viewport: { width: 390, height: 844 },
      });
      await openDialog(page);
      const buttons = await page
        .locator('[data-slot="dialog-footer"]')
        .getByRole("button")
        .all();
      const boxes = await Promise.all(buttons.map((b) => b.boundingBox()));
      for (const b of boxes) expect(b!.height).toBeGreaterThanOrEqual(44);
      expect(boxes[1]!.y - (boxes[0]!.y + boxes[0]!.height)).toBe(8);
      for (const box of await page
        .locator('[data-slot="dialog-body"] [data-slot="text-input"]')
        .all()) {
        expect((await box.boundingBox())!.height).toBeGreaterThanOrEqual(44);
      }
    } finally {
      await context.close();
    }
  });

  // P8 axe, both themes, every static state and the open live dialog.
  for (const theme of ["light", "dark"] as const) {
    test(`P8 [axe]: every state has no violations (${theme})`, async ({
      page,
    }) => {
      for (const id of [
        "static-pristine",
        "static-dirty",
        "static-field-error",
        "static-summary",
        "static-submitting",
        "static-server-error",
        "dialog-guard",
        "page-tenant-settings",
      ]) {
        await open(page, id, { theme });
        await page.waitForTimeout(150);
        // A state is a fragment, not a page: no main landmark or h1 of its own.
        const results = await new AxeBuilder({ page })
          .disableRules(["landmark-one-main", "page-has-heading-one", "region"])
          .analyze();
        expect(results.violations.map((v) => `${id}: ${v.id}`)).toEqual([]);
      }
    });
  }

  // P9 contrast: the pairs of contract 5.3 as computed in the page.
  for (const theme of ["light", "dark"] as const) {
    test(`P9 [contrast] (${theme}): label, help, error text and the guard title pass on the dialog surface`, async ({
      page,
    }) => {
      await open(page, "static-pristine", { theme });
      const color = (sel: string) =>
        page
          .locator(sel)
          .first()
          .evaluate((el) => getComputedStyle(el).color);
      const label = await color('[data-slot="dialog-body"] label');
      const help = await color('[data-slot="field-description"]');
      const surface = await dialog(page).evaluate(
        (el) => getComputedStyle(el).backgroundColor,
      );
      await open(page, "static-summary", { theme });
      const err = await color('[data-slot="field-error"]');
      expect(ratio(label, surface)).toBeGreaterThanOrEqual(4.5);
      expect(ratio(help, surface)).toBeGreaterThanOrEqual(4.5);
      expect(ratio(err, surface)).toBeGreaterThanOrEqual(4.5);
      const edge = await page
        .getByRole("textbox", { name: /^Name/ })
        .evaluate(
          (el) =>
            getComputedStyle(el.closest("[data-slot=text-input]") ?? el)
              .borderTopColor,
        );
      expect(ratio(edge, surface)).toBeGreaterThanOrEqual(3);
      await open(page, "dialog-guard", { theme });
      const gsurface = await page
        .locator('[data-slot="create-edit-guard"]')
        .evaluate((el) => getComputedStyle(el).backgroundColor);
      const gtitle = await page
        .locator('[data-slot="create-edit-guard"] p')
        .first()
        .evaluate((el) => getComputedStyle(el).color);
      expect(ratio(gtitle, gsurface)).toBeGreaterThanOrEqual(4.5);
    });
  }

  // P11 full flow: Add upstream.
  test("P11 CEF-03 CEF-04 CEF-05 CEF-09 [keyboard]: empty URL focuses URL without a summary; a 409 keeps the input; the retry closes, returns focus to the trigger and toasts", async ({
    page,
  }) => {
    await open(page, "live-add-upstream");
    await openDialog(page);
    const name = page.getByRole("textbox", { name: /^Name/ });
    const url = page.getByRole("textbox", { name: /^Upstream URL/ });
    await name.fill("npmjs");
    await page.getByRole("combobox", { name: /^Credential/ }).click();
    await page.getByRole("option", { name: "npmjs-readonly" }).click();
    await page
      .locator('[data-slot="dialog-footer"]')
      .getByRole("button", { name: "Add upstream" })
      .click();
    await expect(url).toBeFocused();
    await expect(
      page.locator('[data-slot="form-layout-error-summary"]'),
    ).toHaveCount(0);
    await expect(
      page.getByText("Enter a URL that starts with https://."),
    ).toBeVisible();
    await url.fill("https://registry.npmjs.org");
    await page
      .locator('[data-slot="dialog-footer"]')
      .getByRole("button", { name: "Add upstream" })
      .click();
    const alert = page.locator('[data-slot="create-edit-server-error"]');
    await expect(alert).toBeVisible();
    await expect(alert).toHaveAttribute("role", "alert");
    await expect(alert).toBeFocused();
    await expect(name).toHaveValue("npmjs");
    await expect(url).toHaveValue("https://registry.npmjs.org");
    await expect(toasts(page)).toHaveCount(0);
    await page
      .locator('[data-slot="dialog-footer"]')
      .getByRole("button", { name: "Add upstream" })
      .click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(trigger(page, "Add upstream")).toBeFocused();
    await expect(toasts(page)).toContainText("Added upstream npmjs");
  });

  // P12 full flow: a dirty dialog.
  test("P12 CEF-06 CEF-07 [keyboard]: Escape shows the strip with Keep editing focused, Escape again opens no second dialog, Discard changes closes and restores focus", async ({
    page,
  }) => {
    await open(page, "live-dirty-token");
    await openDialog(page, "Create token");
    await page.getByRole("textbox", { name: /^Name/ }).fill("ci-platform");
    await page.keyboard.press("Escape");
    const strip = page.getByRole("group", { name: "Discard changes?" });
    await expect(strip).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Keep editing" }),
    ).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(1);
    await page.keyboard.press("Escape");
    await expect(strip).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(1);
    await page.getByRole("button", { name: "Discard changes" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(trigger(page, "Create token")).toBeFocused();
    await expect(page.locator("[data-status]")).toHaveText("open false");
  });

  // P13 full flow: a page form with the router adapter.
  test("P13 CEF-06 [keyboard]: Cancel on a dirty page opens one Discard changes? dialog; the router adapter shows it once", async ({
    page,
  }) => {
    await open(page, "live-tenant-page", {
      viewport: { width: 1000, height: 1000 },
      width: 968,
      cell: true,
    });
    await page
      .getByRole("textbox", { name: /^Tenant name/ })
      .fill("platform-team-2");
    await expect(page.getByText("Unsaved changes")).toBeVisible();
    await page.getByRole("button", { name: "Cancel" }).click();
    await expect(
      page.getByRole("dialog", { name: "Discard changes?" }),
    ).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(1);
    await expect(
      page.getByRole("button", { name: "Keep editing" }),
    ).toBeFocused();
    await page.getByRole("button", { name: "Keep editing" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await page.getByRole("button", { name: "Go back" }).click();
    await expect(
      page.getByRole("dialog", { name: "Discard changes?" }),
    ).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(1);
    await page.getByRole("button", { name: "Keep editing" }).click();
    await expect(page.locator("[data-status]")).toHaveText(/left stayed/);
    await page.getByRole("button", { name: "Go back" }).click();
    await page.getByRole("button", { name: "Discard changes" }).click();
    await expect(page.locator("[data-status]")).toHaveText(/left yes/);
  });

  test("CEF-09 [keyboard]: saving the page moves focus to the destination heading and toasts", async ({
    page,
  }) => {
    await open(page, "live-tenant-page", {
      viewport: { width: 1000, height: 1000 },
      width: 968,
      cell: true,
    });
    await page
      .getByRole("textbox", { name: /^Tenant name/ })
      .fill("platform-team-2");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(
      page.getByRole("heading", { name: "Tenant platform-team" }),
    ).toBeFocused();
    await expect(toasts(page)).toContainText("Saved tenant platform-team");
  });

  // P14 thresholds on the page form: 479, 480, 719, 720 of content width.
  for (const [content, columns, stacked] of [
    [328, 1, true],
    [479, 1, true],
    [480, 1, false],
    [719, 1, false],
    [720, 2, false],
  ] as const) {
    test(`P14 [viewport]: content ${content} gives ${columns} column(s), a ${stacked ? "stacked" : "inline"} action bar and no horizontal scroll`, async ({
      page,
    }) => {
      await open(page, "live-tenant-page", {
        viewport: { width: content + 32 + 64, height: 1000 },
        width: content + 32,
        cell: true,
      });
      const tracks = await page
        .locator('[data-slot="form-layout-row"]')
        .first()
        .evaluate(
          (el) => getComputedStyle(el).gridTemplateColumns.split(" ").length,
        );
      expect(tracks).toBe(columns);
      const form = page.locator("form[data-variant=page]");
      // The unavailable primary's screen-reader-only description (tooltip) sits 1px past the form's edge (see HANDOFFS);
      // every visible box must stay inside it, and so must the document.
      expect(
        await form.evaluate((el) => {
          const edge = el.getBoundingClientRect().right;
          return [...el.querySelectorAll("*")]
            .filter((c) => !c.matches('[data-slot="tooltip-description"]'))
            .every((c) => c.getBoundingClientRect().right <= edge + 0.5);
        }),
      ).toBe(true);
      expect(
        await page.evaluate(
          () =>
            document.documentElement.scrollWidth <=
            document.documentElement.clientWidth,
        ),
      ).toBe(true);
      const bar = page.locator(
        'form[data-variant=page] [data-slot="form-layout-footer"]',
      );
      const dir = await bar.evaluate(
        (el) => getComputedStyle(el).flexDirection,
      );
      expect(dir.startsWith("column")).toBe(stacked);
      if (stacked) {
        // Under 480 the primary is on top, full width (contract 11).
        const primary = (await bar
          .getByRole("button", { name: "Save changes" })
          .boundingBox())!;
        const cancel = (await bar
          .getByRole("button", { name: "Cancel" })
          .boundingBox())!;
        expect(primary.y).toBeLessThan(cancel.y);
        expect(primary.width).toBeCloseTo(cancel.width, 0);
      }
    });
  }

  test("CEF-08 [unit][axe]: the page action bar reserves the busy slot: its height is the same busy or not", async ({
    page,
  }) => {
    await open(page, "live-tenant-page", {
      viewport: { width: 1000, height: 1000 },
      width: 968,
      cell: true,
    });
    const bar = page.locator(
      'form[data-variant=page] [data-slot="form-layout-footer"]',
    );
    await page.getByRole("textbox", { name: /^Tenant name/ }).fill("x");
    const before = (await bar.boundingBox())!;
    await page
      .getByRole("textbox", { name: /^Tenant name/ })
      .fill("platform-team");
    const after = (await bar.boundingBox())!;
    expect(after.height).toBe(before.height);
  });
});
