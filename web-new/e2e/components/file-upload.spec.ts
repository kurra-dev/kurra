import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("file-upload");

const SLUG = "file-upload";
const zone = (page: Page) => page.locator('[data-slot="file-upload-zone"]');
const root = (page: Page) => page.locator('[data-slot="file-upload"]');
const input = (page: Page) => page.locator('input[type="file"]').first();
const open = (
  page: Page,
  stateId: string,
  opts: { theme?: "light" | "dark"; width?: number; density?: string } = {},
) => openState(page, { slug: SLUG, stateId, ...opts });

/** Computed rgb() of a token, through a probe element. */
async function token(page: Page, name: string) {
  return page.evaluate((n) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${n})`;
    document.body.append(probe);
    const value = getComputedStyle(probe).color;
    probe.remove();
    return value;
  }, name);
}

async function dragOver(page: Page) {
  const transfer = await page.evaluateHandle(() => {
    const data = new DataTransfer();
    data.items.add(new File(["x"], "a.tgz"));
    return data;
  });
  await input(page).dispatchEvent("dragenter", { dataTransfer: transfer });
  await input(page).dispatchEvent("dragover", { dataTransfer: transfer });
  return transfer;
}

const contrast = (page: Page, fg: string, bg: string) =>
  page.evaluate(
    ([a, b]) => {
      const lum = (rgb: string) => {
        const [r, g, bl] = (rgb.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        const f = (v: number) => {
          const s = v / 255;
          return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
        };
        return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(bl!);
      };
      const [hi, lo] = [lum(a!), lum(b!)].sort((x, y) => y - x);
      return (hi! + 0.05) / (lo! + 0.05);
    },
    [fg, bg] as const,
  );

test.describe("file-upload container and pointer (P1)", () => {
  test("P1 UPL §11 [viewport]: the drag text hides under 480 of the content area, shows at 480", async ({
    page,
  }) => {
    // The content area (vp) is the stage width minus 32; the specimen keys on it.
    for (const [stage, visible] of [
      [511, false],
      [512, true],
      [513, true],
    ] as const) {
      await open(page, "idle", { width: stage });
      const shown = await page
        .locator('[data-slot="file-upload-instruction"]')
        .isVisible();
      expect(shown, `stage ${stage} vp ${stage - 32}`).toBe(visible);
    }
  });

  test("P1 UPL §11 [viewport]: rows become the narrow grid under 480, 4 columns at 480", async ({
    page,
  }) => {
    await open(page, "file-rows", { width: 1280 });
    const cols = async (w: number) => {
      await root(page).evaluate((el, px) => {
        (el as HTMLElement).style.width = `${px}px`;
      }, w);
      return page
        .locator('[data-slot="file-upload-item"]')
        .first()
        .evaluate(
          (el) => getComputedStyle(el).gridTemplateColumns.split(" ").length,
        );
    };
    expect(await cols(479)).toBe(3);
    expect(await cols(480)).toBe(4);
    expect(await cols(481)).toBe(4);
    expect(await cols(640)).toBe(4);
  });

  test("P1 UPL §11 [viewport]: a coarse pointer removes the icon and drag text, the Browse button is full width and 44px, rows are 52px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page, "file-rows", { width: 840 });
    const row = await page
      .locator('[data-slot="file-upload-item"]')
      .first()
      .boundingBox();
    expect(row!.height).toBeGreaterThanOrEqual(52);
    await open(page, "idle", { width: 840 });
    await expect(
      page.locator('[data-slot="file-upload-instruction"]'),
    ).toBeHidden();
    await expect(zone(page).locator("svg")).toBeHidden();
    const browse = await page
      .locator('[data-slot="file-upload-browse"]')
      .boundingBox();
    const box = await zone(page).boundingBox();
    expect(browse!.height).toBeGreaterThanOrEqual(44);
    expect(browse!.width).toBeGreaterThan(box!.width - 40);
    await ctx.close();
  });

  test("P1 UPL §11 [viewport]: a coarse pointer gives the row actions a 44px target", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page, "file-rows", { width: 840 });
    const button = await page
      .getByRole("button", { name: "Remove left-pad-1.3.0.tgz" })
      .boundingBox();
    expect(button!.width).toBeGreaterThanOrEqual(44);
    expect(button!.height).toBeGreaterThanOrEqual(44);
    await ctx.close();
  });
});

test.describe("file-upload drag over (P2, P3)", () => {
  for (const theme of ["light", "dark"] as const) {
    test(`P2 UPL-03 [visual]: a real drag over the zone gives a solid --brand edge, the tint fill and Drop to add files, height unchanged (${theme})`, async ({
      page,
    }) => {
      await open(page, "idle", { theme });
      const before = await zone(page).boundingBox();
      const idle = await zone(page).evaluate((el) => {
        const c = getComputedStyle(el);
        return { style: c.borderTopStyle, bg: c.backgroundColor };
      });
      expect(idle.style).toBe("dashed");
      await dragOver(page);
      await expect(root(page)).toHaveAttribute("data-dragging", "");
      const over = await zone(page).evaluate((el) => {
        const c = getComputedStyle(el);
        return {
          style: c.borderTopStyle,
          color: c.borderTopColor,
          bg: c.backgroundColor,
        };
      });
      expect(over.style).toBe("solid");
      expect(over.color).toBe(await token(page, "--brand"));
      expect(over.bg).toBe(await token(page, "--brand-tint"));
      await expect(
        page
          .getByText("Drop to add files")
          .and(page.locator(":not([aria-hidden])")),
      ).toBeVisible();
      const after = await zone(page).boundingBox();
      expect(after!.height).toBe(before!.height);
      expect(after!.width).toBe(before!.width);
      await input(page).dispatchEvent("dragleave");
      await expect(root(page)).not.toHaveAttribute("data-dragging");
    });
  }

  test("P2 UPL-03 [visual]: dropping clears the drag state and adds the file", async ({
    page,
  }) => {
    await open(page, "idle");
    const transfer = await dragOver(page);
    await input(page).dispatchEvent("drop", { dataTransfer: transfer });
    await expect(root(page)).not.toHaveAttribute("data-dragging");
    await expect(page.getByRole("listitem")).toHaveCount(1);
    await expect(page.locator('[data-slot="file-upload-name"]')).toHaveText(
      "a.tgz",
    );
  });

  for (const density of ["comfortable", "compact"] as const) {
    test(`P3 UPL-01 [visual]: the zone box height is equal across idle, hover, drag over, focus and unavailable (${density})`, async ({
      page,
    }) => {
      const heights: Record<string, number> = {};
      const measure = async (label: string) => {
        heights[label] = (await zone(page).boundingBox())!.height;
      };
      await open(page, "idle", { density });
      await measure("idle");
      await zone(page).hover();
      await measure("hover");
      await page.keyboard.press("Tab");
      await measure("focus");
      await dragOver(page);
      await measure("drag");
      await open(page, "disabled-permission", { density });
      await measure("unavailable");
      const values = new Set(Object.values(heights));
      expect(values.size, JSON.stringify(heights)).toBe(1);
      expect([...values][0]).toBeGreaterThanOrEqual(
        density === "compact" ? 96 : 120,
      );
    });
  }

  test("P3 UPL-01 [visual]: hover steps the dashed edge to --fg-muted", async ({
    page,
  }) => {
    await open(page, "idle");
    await zone(page).hover();
    expect(
      await zone(page).evaluate((el) => getComputedStyle(el).borderTopColor),
    ).toBe(await token(page, "--fg-muted"));
  });

  test("P3 UPL-01 [visual]: unavailable draws a dashed disabled edge and keeps the Browse affordance", async ({
    page,
  }) => {
    await open(page, "disabled-permission");
    const c = await zone(page).evaluate((el) => {
      const s = getComputedStyle(el);
      return {
        style: s.borderTopStyle,
        color: s.borderTopColor,
        cursor: s.cursor,
      };
    });
    expect(c.style).toBe("dashed");
    expect(c.color).toBe(await token(page, "--border-disabled"));
    expect(c.cursor).toBe("not-allowed");
    await expect(
      page.locator('[data-slot="file-upload-browse"]'),
    ).toBeVisible();
  });
});

test.describe("file-upload keyboard (P4, P5)", () => {
  test("P4 G-27 to G-30 [keyboard]: a real Tab puts a 2px --brand outline around the whole zone", async ({
    page,
  }) => {
    await open(page, "idle");
    await page.keyboard.press("Tab");
    await expect(input(page)).toBeFocused();
    const ring = await zone(page).evaluate((el) => {
      const c = getComputedStyle(el);
      return { w: c.outlineWidth, s: c.outlineStyle, c: c.outlineColor };
    });
    expect(ring.w).toBe("2px");
    expect(ring.s).toBe("solid");
    expect(ring.c).toBe(await token(page, "--brand"));
  });

  test("P5 UPL-01 [keyboard]: Enter opens the native file chooser", async ({
    page,
  }) => {
    await open(page, "idle");
    await page.keyboard.press("Tab");
    const chooser = page.waitForEvent("filechooser");
    await page.keyboard.press("Enter");
    expect((await chooser).isMultiple()).toBe(true);
  });

  test("P5 UPL-01 [keyboard]: Space opens the native file chooser", async ({
    page,
  }) => {
    await open(page, "idle");
    await page.keyboard.press("Tab");
    const chooser = page.waitForEvent("filechooser");
    await page.keyboard.press("Space");
    await chooser;
  });

  test("P5 UPL-01 [keyboard]: an unavailable zone does not open the chooser", async ({
    page,
  }) => {
    await open(page, "disabled-permission");
    let opened = false;
    page.on("filechooser", () => {
      opened = true;
    });
    await page.keyboard.press("Tab");
    await page.keyboard.press("Enter");
    await zone(page).click({ force: true });
    await page.waitForTimeout(150);
    expect(opened).toBe(false);
  });

  test("P5 UPL-01 [keyboard]: the unavailable zone shows its reason in a tooltip on focus", async ({
    page,
  }) => {
    await open(page, "disabled-permission");
    await page.keyboard.press("Tab");
    await expect(page.locator('[data-slot="tooltip-content"]')).toHaveText(
      "Requires upstreams:write",
    );
  });
});

test.describe("file-upload form value (P6)", () => {
  test("P6 CC-25 [unit]: two files are selected, the form submits File objects, the refused file is absent", async ({
    page,
  }) => {
    await open(page, "playground");
    await input(page).setInputFiles([
      {
        name: "left-pad-1.3.0.tgz",
        mimeType: "application/gzip",
        buffer: Buffer.from("a"),
      },
      {
        name: "notes.zip",
        mimeType: "application/zip",
        buffer: Buffer.from("b"),
      },
      {
        name: "serde-1.0.203.crate",
        mimeType: "application/octet-stream",
        buffer: Buffer.from("c"),
      },
    ]);
    await expect(page.getByRole("listitem")).toHaveCount(3);
    await page.getByRole("button", { name: "Submit" }).click();
    await expect(page.getByTestId("submitted")).toHaveText(
      "left-pad-1.3.0.tgz, serde-1.0.203.crate",
    );
    // Removing a row removes its File from the form value.
    await page
      .getByRole("button", { name: "Remove left-pad-1.3.0.tgz" })
      .click();
    await page.getByRole("button", { name: "Submit" }).click();
    await expect(page.getByTestId("submitted")).toHaveText(
      "serde-1.0.203.crate",
    );
  });

  test("P6 UPL-07 [unit]: selecting a file makes no network request", async ({
    page,
  }) => {
    await open(page, "playground");
    const requests: string[] = [];
    page.on("request", (r) => {
      if (r.method() !== "GET") requests.push(r.url());
    });
    await input(page).setInputFiles({
      name: "a.tgz",
      mimeType: "application/gzip",
      buffer: Buffer.from("a"),
    });
    await expect(page.getByRole("listitem")).toHaveCount(1);
    expect(requests).toEqual([]);
  });
});

test.describe("file-upload long names (P7)", () => {
  for (const width of [352, 672]) {
    test(`P7 UPL-10 [visual]: a 56-character name is middle-truncated, the full name shows on hover and on focus (${width - 32}px)`, async ({
      page,
    }) => {
      await open(page, "long-name", { width });
      const name = page.locator('[data-slot="file-upload-name"]');
      const full = "acme-internal-platform-toolkit-2.4.1-py3-none-any.whl";
      const text = (await name.textContent())!;
      expect(text).toContain("…");
      expect(Array.from(text)).toHaveLength(40);
      expect(text.startsWith("acme-internal")).toBe(true);
      expect(text.endsWith("any.whl")).toBe(true);
      expect(await name.getAttribute("title")).toBeNull();
      await name.hover();
      await expect(page.locator('[data-slot="tooltip-content"]')).toHaveText(
        full,
      );
      await page.mouse.move(900, 600, { steps: 5 });
      await expect(page.locator('[data-slot="tooltip-content"]')).toHaveCount(
        0,
      );
      await page.keyboard.press("Tab");
      await expect(name).toBeFocused();
      await expect(page.locator('[data-slot="tooltip-content"]')).toHaveText(
        full,
      );
    });
  }
});

test.describe("file-upload forced colors, contrast, motion (P8, P10)", () => {
  test("P8 G-07 G-08 [visual]: forced colors keep the edge as a system color and state by text and glyph", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "idle");
    const idle = await zone(page).evaluate((el) => {
      const c = getComputedStyle(el);
      return {
        style: c.borderTopStyle,
        width: c.borderTopWidth,
        color: c.borderTopColor,
      };
    });
    expect(idle.style).toBe("dashed");
    expect(idle.width).toBe("1px");
    await dragOver(page);
    const over = await zone(page).evaluate((el) => {
      const c = getComputedStyle(el);
      return { style: c.borderTopStyle, color: c.borderTopColor };
    });
    expect(over.style).toBe("solid");
    expect(over.color).not.toBe(idle.color);
    await expect(page.getByText("Drop to add files").first()).toBeVisible();
    await page.keyboard.press("Tab");
    const ring = await zone(page).evaluate(
      (el) => getComputedStyle(el).outlineStyle,
    );
    expect(ring).toBe("solid");
    await open(page, "file-rows");
    const bar = await page
      .locator('[data-slot="progress-fill"]')
      .evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(bar).not.toBe("rgba(0, 0, 0, 0)");
  });

  test("P8 G-32 [visual]: reduced motion steps the progress fill without a transition", async ({
    browser,
  }) => {
    const duration = async (reduced: boolean) => {
      const ctx = await browser.newContext({
        reducedMotion: reduced ? "reduce" : "no-preference",
      });
      const page = await ctx.newPage();
      await open(page, "file-rows");
      const value = await page
        .locator('[data-slot="progress-fill"]')
        .evaluate((el) => getComputedStyle(el).transitionDuration);
      await ctx.close();
      return value;
    };
    expect(await duration(true)).toBe("0s");
    expect(await duration(false)).not.toBe("0s");
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P10 G-14 [contrast]: the pairs of section 5.3 (${theme})`, async ({
      page,
    }) => {
      await open(page, "file-rows", { theme });
      const surface = await token(page, "--bg-surface");
      const sample = (selector: string) =>
        page
          .locator(selector)
          .first()
          .evaluate((el) => getComputedStyle(el).color);
      const err = await sample("[data-invalid] span.text-verdict-block");
      expect(await contrast(page, err, surface)).toBeGreaterThanOrEqual(4.5);
      await open(page, "idle", { theme });
      const instruction = await sample(
        '[data-slot="file-upload-instruction"] span',
      );
      const constraint = await sample('[data-slot="file-upload-constraint"]');
      expect(await contrast(page, instruction, surface)).toBeGreaterThanOrEqual(
        4.5,
      );
      expect(await contrast(page, constraint, surface)).toBeGreaterThanOrEqual(
        4.5,
      );
      const edge = await zone(page).evaluate(
        (el) => getComputedStyle(el).borderTopColor,
      );
      expect(await contrast(page, edge, surface)).toBeGreaterThanOrEqual(3);
      const brand = await token(page, "--brand");
      const tint = await token(page, "--brand-tint");
      expect(await contrast(page, brand, tint)).toBeGreaterThanOrEqual(3);
      await dragOver(page);
      const dragText = await sample(
        '[data-slot="file-upload-instruction"] span',
      );
      expect(await contrast(page, dragText, tint)).toBeGreaterThanOrEqual(4.5);
    });
  }
});

test.describe("file-upload axe (P9)", () => {
  for (const theme of ["light", "dark"] as const) {
    for (const stateId of [
      "idle",
      "hover",
      "focus-visible",
      "drag-over",
      "disabled-permission",
      "file-rows",
      "compact",
      "long-name",
    ]) {
      test(`P9 UPL-01 [axe]: ${stateId} has no violations (${theme})`, async ({
        page,
      }) => {
        await open(page, stateId, { theme });
        if (stateId === "drag-over") await dragOver(page);
        const results = await new AxeBuilder({ page })
          .include('[data-slot="file-upload"]')
          .analyze();
        expect(results.violations).toEqual([]);
      });
    }
  }
});

test.describe("file-upload layout stability (CLS)", () => {
  test("G-83 [visual]: the zone does not shift when rows appear or the drag state toggles", async ({
    page,
  }) => {
    await open(page, "playground");
    const top = (await zone(page).boundingBox())!.y;
    await dragOver(page);
    expect((await zone(page).boundingBox())!.y).toBe(top);
    await input(page).dispatchEvent("dragleave");
    await input(page).setInputFiles({
      name: "a.tgz",
      mimeType: "application/gzip",
      buffer: Buffer.from("a"),
    });
    await expect(page.getByRole("listitem")).toHaveCount(1);
    expect((await zone(page).boundingBox())!.y).toBe(top);
  });
});
