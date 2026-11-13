import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite, type Theme } from "../support/visual";

visualSuite("destructive-confirm");

// Browser cases P1 to P13: the real pattern through the overlay stack, on the demo scenes of the states file
// (a page with a trigger or a row action, a list heading, and an echo of the audit draft). The specimen has no
// cell for them.
const SLUG = "destructive-confirm";
const PANEL = '[data-slot="confirm-dialog-content"]';

type Scene =
  | "live-typed"
  | "live-row"
  | "live-failure"
  | "live-reject"
  | "live-slow"
  | "live-one-click"
  | "live-unavailable";

async function openScene(
  page: Page,
  stateId: Scene,
  {
    viewport = { width: 1000, height: 800 },
    theme = "light",
    open = true,
    opener = "Delete upstream",
  }: {
    viewport?: { width: number; height: number };
    theme?: Theme;
    open?: boolean;
    opener?: string;
  } = {},
) {
  await page.setViewportSize(viewport);
  await openState(page, { slug: SLUG, stateId, theme, width: 840 });
  if (open) await reopen(page, opener);
}

async function reopen(page: Page, opener = "Delete upstream") {
  await page.getByRole("button", { name: opener }).first().click();
  await expect(page.getByRole("alertdialog")).toBeVisible();
  await page.waitForFunction(
    (sel) => getComputedStyle(document.querySelector(sel)!).opacity === "1",
    PANEL,
  );
}

const panel = (page: Page) => page.locator(PANEL);
const confirm = (page: Page, name = "Delete upstream") =>
  panel(page).getByRole("button", { name });
const cancel = (page: Page) =>
  panel(page).getByRole("button", { name: "Cancel" });
const field = (page: Page) => panel(page).getByRole("textbox");
const toastItem = (page: Page) => page.locator('[data-slot="toast-item"]');

const colorOf = (page: Page, value: string) =>
  page.evaluate((v) => {
    const probe = document.createElement("div");
    probe.style.color = v;
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, value);

async function metrics(page: Page) {
  return page.evaluate((sel) => {
    const p = document.querySelector(sel)!;
    const r = p.getBoundingClientRect();
    const cs = getComputedStyle(p);
    const f = getComputedStyle(
      document.querySelector('[data-slot="dialog-footer"]')!,
    );
    return {
      x: r.x,
      w: r.width,
      h: r.height,
      bottom: r.bottom,
      radiusTop: parseFloat(cs.borderTopLeftRadius),
      footerDirection: f.flexDirection,
    };
  }, PANEL);
}

const inViewport = (
  box: { x: number; y: number; width: number; height: number } | null,
  page: Page,
) => {
  const v = page.viewportSize()!;
  expect(box).not.toBeNull();
  expect(box!.y).toBeGreaterThanOrEqual(0);
  expect(box!.y + box!.height).toBeLessThanOrEqual(v.height + 0.5);
};

test.describe("destructive-confirm browser behavior", () => {
  test("P1 DCF spec 11 [viewport]: at 479 the dialog is a sheet (Cancel before confirm in DOM), at 480 it is centered with an inline footer", async ({
    page,
  }) => {
    await openScene(page, "live-typed", {
      viewport: { width: 479, height: 800 },
    });
    const sheet = await metrics(page);
    expect(sheet.w).toBe(479);
    expect(sheet.x).toBe(0);
    expect(sheet.bottom).toBe(800);
    expect(sheet.footerDirection).toBe("column-reverse");
    // Contract 11: the confirm is on top, Cancel below it.
    expect((await confirm(page).boundingBox())!.y).toBeLessThan(
      (await cancel(page).boundingBox())!.y,
    );
    const order = await panel(page)
      .locator('[data-slot="dialog-footer"] button')
      .allTextContents();
    expect(order.map((t) => t.trim())).toEqual(["Cancel", "Delete upstream"]);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await page.setViewportSize({ width: 480, height: 800 });
    await reopen(page);
    const centered = await metrics(page);
    // Typed mode is the 480px dialog with the 16px viewport margin (448 at 480).
    expect(centered.w).toBe(448);
    expect(centered.x).toBe(16);
    expect(centered.footerDirection).toBe("row");
    await page.setViewportSize({ width: 1000, height: 800 });
    await expect.poll(async () => (await metrics(page)).w).toBe(480);
  });

  test("P2 DCF-05 DCF-07 [visual]: the box is equal for unmatched, matched and failed; the scope chip is present; busy keeps the box", async ({
    page,
  }) => {
    await openScene(page, "live-failure");
    await expect(panel(page).getByText("platform-team")).toBeVisible();
    const before = (await panel(page).boundingBox())!;
    await field(page).fill("npmjs");
    const matched = (await panel(page).boundingBox())!;
    expect(matched.width).toBe(before.width);
    expect(matched.height).toBe(before.height);
    await confirm(page).click();
    await expect(panel(page).getByRole("alert")).toBeVisible();
    const failed = (await panel(page).boundingBox())!;
    expect(failed.width).toBe(before.width);
    await expect(field(page)).toHaveValue("npmjs");
  });

  test("P2 DCF-05 [visual]: submitting keeps the panel width and height", async ({
    page,
  }) => {
    await openScene(page, "live-slow");
    await field(page).fill("npmjs");
    const before = (await panel(page).boundingBox())!;
    await confirm(page).click();
    await expect(panel(page)).toHaveAttribute("aria-busy", "true");
    expect(await panel(page).boundingBox()).toEqual(before);
    await expect(cancel(page)).toBeDisabled();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toBeVisible();
    await page.evaluate(() =>
      window.__dcfSettle!({ ok: true, activityHref: "#a" }),
    );
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
  });

  test("P2 DCF-05 [visual]: the page trigger is outlined danger, the confirm is the one solid danger", async ({
    page,
  }) => {
    await openScene(page, "live-typed", { open: false });
    const trigger = page.getByRole("button", { name: "Delete upstream" });
    const solid = await colorOf(page, "var(--danger-solid)");
    const t = await trigger.evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.backgroundColor, cs.borderTopColor, cs.color];
    });
    expect(t[0]).not.toBe(solid);
    expect(t[1]).toBe(await colorOf(page, "var(--verdict-block)"));
    expect(t[2]).toBe(await colorOf(page, "var(--verdict-block)"));
    await reopen(page);
    await field(page).fill("npmjs");
    const c = await confirm(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.backgroundColor, cs.color];
    });
    expect(c[0]).toBe(solid);
    expect(c[1]).toBe(await colorOf(page, "var(--on-danger)"));
    expect(
      await panel(page).locator('[data-variant="danger-solid"]').count(),
    ).toBe(1);
  });

  test("P3 G-07 G-08 [visual]: forced colors keep the dashed unavailable edge, the warning glyph and the text; contrast more keeps the edge", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openScene(page, "live-typed");
    const edge = () =>
      confirm(page).evaluate((el) => {
        const cs = getComputedStyle(el);
        return [cs.borderTopWidth, cs.borderTopStyle, cs.borderTopColor];
      });
    expect((await edge()).slice(0, 2)).toEqual(["1px", "dashed"]);
    await expect(
      panel(page).getByRole("list").getByRole("listitem"),
    ).toHaveCount(3);
    expect(await panel(page).locator("ul svg").count()).toBe(3);
    await field(page).fill("npmjs");
    const on = await edge();
    expect(on.slice(0, 2)).toEqual(["1px", "solid"]);
    expect(on[2]).not.toBe("rgba(0, 0, 0, 0)");
    await expect(
      panel(page).getByText("Matches", { exact: true }),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await reopen(page);
    expect((await edge()).slice(0, 2)).toEqual(["1px", "dashed"]);
  });

  test("P4 G-32 [visual]: reduced motion has no transition on the panel and a mismatch runs no animation", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openScene(page, "live-typed");
    expect(
      await panel(page).evaluate(
        (el) => getComputedStyle(el).transitionDuration,
      ),
    ).toBe("0s");
    await field(page).pressSequentially("npx");
    await page.waitForTimeout(50);
    const running = await page.evaluate(
      (sel) =>
        document
          .querySelector(sel)!
          .getAnimations({ subtree: true })
          .filter(
            (a) =>
              !(
                a as CSSAnimation & { effect: KeyframeEffect }
              ).effect.target!.closest('[data-slot="button-spinner"]'),
          ).length,
      PANEL,
    );
    expect(running).toBe(0);
    await page.keyboard.press("Escape");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.getByRole("button", { name: "Delete upstream" }).click();
    const moving = await panel(page).evaluate(
      (el) => getComputedStyle(el).transitionDuration,
    );
    expect(parseFloat(moving)).toBeGreaterThan(0);
  });

  test("P5 G-27 [keyboard]: Cancel has the initial focus; the ring is 2px, 3px with contrast more", async ({
    page,
  }) => {
    await openScene(page, "live-typed");
    await expect(cancel(page)).toBeFocused();
    const ringOf = () =>
      page.evaluate(() => {
        const cs = getComputedStyle(document.activeElement!);
        return [cs.outlineWidth, cs.outlineStyle];
      });
    await cancel(page).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["2px", "solid"]);
    await field(page).focus();
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["2px", "solid"]);
    await page.keyboard.press("Escape");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await page.emulateMedia({ contrast: "more" });
    await reopen(page);
    await cancel(page).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["3px", "solid"]);
  });

  test("P6 G-21 [viewport]: with a touch pointer the close, field, Cancel and confirm are at least 44px and the confirm clears the safe area", async ({
    browser,
  }, testInfo) => {
    const context = await browser.newContext({
      ...testInfo.project.use,
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 390, height: 844 },
    });
    const page = await context.newPage();
    try {
      await openScene(page, "live-typed", {
        viewport: { width: 390, height: 844 },
      });
      for (const target of [
        panel(page).getByRole("button", { name: "Close" }),
        panel(page).locator('[data-slot="text-input"]'),
        cancel(page),
        confirm(page),
      ]) {
        expect((await target.boundingBox())!.height).toBeGreaterThanOrEqual(44);
      }
      const box = (await confirm(page).boundingBox())!;
      // The sheet pads the footer by the bottom safe inset (0 here) plus 16px: never within 8px of the edge.
      expect(844 - (box.y + box.height)).toBeGreaterThanOrEqual(8);
    } finally {
      await context.close();
    }
  });

  test("P7 G-82 [viewport]: at 844x390 with the keyboard up the typed field and the confirm stay in view", async ({
    page,
  }) => {
    await openScene(page, "live-typed", {
      viewport: { width: 844, height: 390 },
    });
    await page.setViewportSize({ width: 844, height: 195 });
    await field(page).focus();
    await page.keyboard.type("np");
    inViewport(await field(page).boundingBox(), page);
    await confirm(page).scrollIntoViewIfNeeded();
    inViewport(await confirm(page).boundingBox(), page);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 [axe]: typed empty, matched, one-click and failed have no violations (${theme})`, async ({
      page,
    }) => {
      const scan = async () =>
        (await new AxeBuilder({ page }).include(PANEL).analyze()).violations;
      await openScene(page, "live-failure", { theme });
      expect(await scan()).toEqual([]);
      await field(page).fill("npmjs");
      expect(await scan()).toEqual([]);
      await confirm(page).click();
      await expect(panel(page).getByRole("alert")).toBeVisible();
      expect(await scan()).toEqual([]);
      await page.keyboard.press("Escape");
      await openScene(page, "live-one-click", {
        theme,
        opener: "Delete credential",
      });
      expect(await scan()).toEqual([]);
    });

    test(`P9 [contrast]: on-danger on danger-solid (dark pair too), the effect glyph, body text and the field edge pass (${theme})`, async ({
      page,
    }) => {
      await openScene(page, "live-typed", { theme });
      const pairs = await page.evaluate((sel) => {
        const rgb = (value: string) =>
          (value.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        const lum = ([r, g, b]: number[]) => {
          const f = (c: number) => {
            const s = c / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (a: string, b: string) => {
          const [hi, lo] = [lum(rgb(a)), lum(rgb(b))].sort((x, y) => y - x);
          return (hi! + 0.05) / (lo! + 0.05);
        };
        const token = (name: string) => {
          const probe = document.createElement("div");
          probe.style.color = `var(${name})`;
          document.body.append(probe);
          const c = getComputedStyle(probe).color;
          probe.remove();
          return c;
        };
        const raised = getComputedStyle(
          document.querySelector(sel)!,
        ).backgroundColor;
        return {
          onDanger: ratio(token("--on-danger"), token("--danger-solid")),
          glyph: ratio(token("--verdict-block"), raised),
          body: ratio(token("--fg-default"), raised),
          edge: ratio(token("--border-strong"), raised),
        };
      }, PANEL);
      expect(pairs.onDanger).toBeGreaterThanOrEqual(4.5);
      expect(pairs.glyph).toBeGreaterThanOrEqual(4.5);
      expect(pairs.body).toBeGreaterThanOrEqual(4.5);
      expect(pairs.edge).toBeGreaterThanOrEqual(3);
    });
  }

  test("P11 [full flow]: open from the row action, effects, Cancel focused, partial name stays unavailable, exact name enables, Enter deletes, focus to the list heading, Toast with View in Activity and no Undo", async ({
    page,
  }) => {
    await openScene(page, "live-row", { opener: "Delete upstream..." });
    await expect(panel(page).getByRole("listitem")).toHaveText([
      "Removes 4,212 cached packages (18.4 GB)",
      "Clients using npmjs get errors from the next request",
      "3 tokens used this upstream in the last 24 hours",
    ]);
    await expect(cancel(page)).toBeFocused();
    await field(page).fill("npm");
    await expect(confirm(page)).toHaveAttribute("aria-disabled", "true");
    await expect(panel(page).getByText("Matches", { exact: true })).toHaveCount(
      0,
    );
    await field(page).fill("npmjs");
    await expect(
      panel(page).getByText("Matches", { exact: true }),
    ).toBeVisible();
    await expect(confirm(page)).not.toHaveAttribute("aria-disabled", "true");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await expect(
      page.getByRole("heading", { name: "Upstreams" }),
    ).toBeFocused();
    const item = toastItem(page);
    await expect(item).toContainText(
      "Deleted upstream npmjs from platform-team",
    );
    await expect(
      item.getByRole("button", { name: "View in Activity" }),
    ).toBeVisible();
    await expect(item.getByRole("button", { name: /undo/i })).toHaveCount(0);
    const audit = JSON.parse(
      (await page.getByLabel("Audit draft").textContent()) ?? "{}",
    );
    expect(audit.action).toBe("upstream.deleted");
    expect(audit.occurredAt).toMatch(/Z$/);
  });

  test("P12 [full flow]: a failure shows the alert, keeps the typed value and the dialog, and a retry succeeds", async ({
    page,
  }) => {
    await openScene(page, "live-failure");
    await field(page).fill("npmjs");
    await confirm(page).click();
    const alert = panel(page).getByRole("alert");
    await expect(alert).toContainText(
      "Couldn't delete npmjs. 2 tokens still reference it.",
    );
    await expect(field(page)).toHaveValue("npmjs");
    await expect(page.getByRole("alertdialog")).toBeVisible();
    await expect(confirm(page)).toBeFocused();
    await confirm(page).click();
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await expect(toastItem(page)).toContainText("Deleted upstream npmjs");
  });

  test("P13 [full flow]: the one-click path opens with the confirm enabled, Cancel focused and no typed field", async ({
    page,
  }) => {
    await openScene(page, "live-one-click", { opener: "Delete credential" });
    await expect(cancel(page)).toBeFocused();
    await expect(field(page)).toHaveCount(0);
    await expect(confirm(page, "Delete credential")).not.toHaveAttribute(
      "aria-disabled",
      "true",
    );
    await confirm(page, "Delete credential").click();
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await expect(toastItem(page)).toContainText("Deleted credential old-ci");
  });

  test("G-49 [keyboard]: a trigger without permission is focusable, aria-disabled, shows its reason and never opens the dialog", async ({
    page,
  }) => {
    await openScene(page, "live-unavailable", { open: false });
    const trigger = page.getByRole("button", { name: "Delete upstream" });
    await expect(trigger).toHaveAttribute("aria-disabled", "true");
    await trigger.hover();
    await expect(page.getByRole("tooltip")).toContainText(
      "Requires upstreams:write",
    );
    await page.keyboard.press("Enter");
    await trigger.click({ force: true });
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
  });

  test("CLS [visual]: opening the dialog and toasting the result shift nothing on the page", async ({
    page,
  }) => {
    await openScene(page, "live-typed", { open: false });
    const heading = page.getByRole("heading", { name: "Upstreams" });
    const before = await heading.boundingBox();
    await reopen(page);
    await field(page).fill("npmjs");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await expect(toastItem(page)).toBeVisible();
    expect(await heading.boundingBox()).toEqual(before);
  });
});
