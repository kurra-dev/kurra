import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite, type Theme } from "../support/visual";

visualSuite("secret-reveal");

const SECRET = "kur_9f2c7Qm3vT1xLd0aZbN8pYc2WkE5hRfUj4Gs";
const REST = SECRET.slice("kur_9f2c".length);
const PANEL = '[data-slot="dialog-content"]';

async function openLive(
  page: Page,
  {
    viewport = { width: 1000, height: 800 },
    theme = "light",
    stateId = "live",
  }: {
    viewport?: { width: number; height: number };
    theme?: Theme;
    stateId?: string;
  } = {},
) {
  await page.setViewportSize(viewport);
  await openState(page, { slug: "secret-reveal", stateId, theme, width: 840 });
  await page.getByRole("button", { name: "Create token" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.waitForFunction(
    (sel) => getComputedStyle(document.querySelector(sel)!).opacity === "1",
    PANEL,
  );
}

const panel = (page: Page) => page.locator(PANEL);
const reveal = (page: Page) =>
  page.getByRole("button", { name: /^(Reveal|Hide) token$/ });
const copy = (page: Page) => page.getByRole("button", { name: "Copy token" });
const done = (page: Page) => panel(page).getByRole("button", { name: "Done" });
const box = async (page: Page, sel: string) =>
  (await page.locator(sel).first().boundingBox())!;
// An open tooltip (Copied) takes the first Escape, as any tooltip does; the dialog guard answers the next one.
async function escapeDialog(page: Page) {
  if ((await page.getByRole("tooltip").count()) > 0) {
    await page.keyboard.press("Escape");
    await expect(page.getByRole("tooltip")).toHaveCount(0);
  }
  await page.keyboard.press("Escape");
}
const VALUE = '[data-slot="secret-reveal-secret"]';

async function layout(page: Page) {
  return page.evaluate(() => {
    const rect = (el: Element) => {
      const r = el.getBoundingClientRect();
      return { x: r.x, y: r.y, w: r.width, h: r.height };
    };
    const q = (s: string) => document.querySelector(s)!;
    const body = q('[data-slot="dialog-body"]');
    return {
      body: body.clientWidth - 0,
      value: rect(q('[data-slot="secret-reveal-secret"]')),
      copy: rect(q('[data-slot="copy-control"]')),
      reveal: rect(q("[aria-pressed]")),
      labelShown:
        getComputedStyle(q("[aria-pressed] [data-slot=button-label]"))
          .display !== "none",
      copyLabelShown:
        getComputedStyle(q("[data-slot=copy-control] [data-slot=button-label]"))
          .display !== "none",
    };
  });
}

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
const colorOf = (page: Page, sel: string, prop = "color") =>
  page
    .locator(sel)
    .first()
    .evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);
const token = (page: Page, name: string, prop = "color") =>
  page.evaluate(
    ([t, p]) => {
      const el = document.createElement("span");
      el.style.setProperty(p!, `var(${t})`);
      document.body.append(el);
      const c = getComputedStyle(el).getPropertyValue(p!);
      el.remove();
      return c;
    },
    [name, prop] as const,
  );

test.describe("secret-reveal browser behavior", () => {
  test("P1 spec 11 [viewport]: Reveal and Copy are icon-only while the dialog body is under 480 and carry text and one row at 719 and 720", async ({
    page,
  }) => {
    for (const width of [479, 480, 719, 720]) {
      await openLive(page, { viewport: { width, height: 800 } });
      const l = await layout(page);
      if (l.body < 480) {
        expect(l.labelShown, `${width}`).toBe(false);
        expect(l.copyLabelShown, `${width}`).toBe(false);
        expect(l.reveal.w, `${width}`).toBe(32);
        expect(l.copy.w, `${width}`).toBe(32);
        expect(l.value.w, `${width}`).toBeGreaterThan(l.body - 60);
        expect(l.copy.y, `${width}`).toBeGreaterThan(l.value.y);
        await expect(reveal(page)).toHaveAccessibleName(/^Reveal token$/);
        await expect(copy(page)).toHaveAccessibleName("Copy token");
        await reveal(page).hover();
        await expect(page.getByRole("tooltip")).toHaveText("Reveal token");
      } else {
        expect(l.labelShown, `${width}`).toBe(true);
        expect(l.copy.y, `${width}`).toBeCloseTo(l.value.y, 0);
        expect(l.copy.x, `${width}`).toBeGreaterThan(l.value.x + l.value.w);
      }
      await page.keyboard.press("Escape");
      await page.getByRole("checkbox").check();
      await page.keyboard.press("Escape");
      await expect(page.getByRole("dialog")).toHaveCount(0);
      await page.goto("about:blank");
    }
  });

  test("P1 spec 11 [viewport]: under 480 the dialog is a bottom sheet and the footer stacks", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 479, height: 800 } });
    const m = await panel(page).evaluate((el) => {
      const r = el.getBoundingClientRect();
      const f = getComputedStyle(
        document.querySelector('[data-slot="dialog-footer"]')!,
      );
      return { w: r.width, bottom: r.bottom, dir: f.flexDirection };
    });
    expect(m.w).toBe(479);
    expect(m.bottom).toBe(800);
    expect(m.dir).toBe("column");
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P2 OSR-01 [visual]: masked, revealed, copied, warned and acknowledged keep the value box and dialog size (G-83) (${theme})`, async ({
      page,
    }) => {
      await openLive(page, { theme });
      const masked = await box(page, VALUE);
      const dialog = await panel(page).boundingBox();
      await reveal(page).click();
      await expect(page.locator(`${VALUE} input`)).toHaveValue(REST);
      const shown = await box(page, VALUE);
      expect(shown).toEqual(masked);
      expect(await panel(page).boundingBox()).toEqual(dialog);
      await reveal(page).click();
      await copy(page).click();
      await expect(copy(page)).toHaveAttribute("data-state", "copied");
      expect(await box(page, VALUE)).toEqual(masked);
      const before = await copy(page).boundingBox();
      await escapeDialog(page);
      await expect(page.getByRole("checkbox")).toBeFocused();
      await expect(page.getByText(/can't be shown again/)).toBeVisible();
      expect((await copy(page).boundingBox())!.width).toBe(before!.width);
      await page.getByRole("checkbox").check();
      await expect(done(page)).not.toHaveAttribute("aria-disabled", "true");
      await expect(page.locator(`${VALUE} input`)).toHaveValue("");
    });
  }

  test("P3 G-07 G-08 [visual]: forced colors and more contrast keep glyph plus text on the notice, the checkmark and Copied", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openLive(page);
    const notice = page
      .locator('[data-slot="inline-alert"]')
      .filter({ hasText: "This token is shown once." });
    await expect(notice.locator("svg")).toBeVisible();
    await expect(notice).toContainText("Warning");
    const edge = await page
      .locator(VALUE)
      .evaluate((el) => getComputedStyle(el).borderTopWidth);
    expect(edge).toBe("1px");
    await copy(page).click();
    await expect(copy(page)).toHaveAttribute("data-state", "copied");
    await expect(copy(page)).toContainText("Copied");
    await expect(copy(page).locator("svg").first()).toBeVisible();
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await expect(notice.locator("svg")).toBeVisible();
    await expect(copy(page)).toBeVisible();
  });

  test("P4 G-32 [visual]: reduced motion drops the panel transition and the copy glyph fade; without the preference they run", async ({
    page,
  }) => {
    await openLive(page);
    expect(
      await panel(page).evaluate(
        (el) => getComputedStyle(el).transitionDuration,
      ),
    ).toBe("0s");
    expect(
      await page
        .locator('[data-slot="copy-control-glyph"] > span')
        .first()
        .evaluate((el) => getComputedStyle(el).transitionDuration),
    ).toBe("0s");
    await page.keyboard.press("Escape");
    await page.getByRole("checkbox").check();
    await page.keyboard.press("Escape");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.getByRole("button", { name: "Create token" }).click();
    const moving = await panel(page).evaluate((el) =>
      parseFloat(getComputedStyle(el).transitionDuration),
    );
    expect(moving).toBeGreaterThan(0);
  });

  test("P5 G-27 [keyboard]: real Tab order Copy, Reveal, tabs, snippet Copy, checkbox, Done, each with a 2px ring", async ({
    page,
  }) => {
    await openLive(page);
    await expect(copy(page)).toBeFocused();
    const seen: string[] = [];
    const rings: number[] = [];
    for (let i = 0; i < 12; i++) {
      const info = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement;
        const cs = getComputedStyle(el);
        return {
          name:
            el.getAttribute("aria-label") ??
            el.getAttribute("aria-labelledby") ??
            el.textContent ??
            "",
          role: el.getAttribute("role") ?? el.tagName.toLowerCase(),
          ring: Math.max(
            parseFloat(cs.outlineWidth) || 0,
            /inset|0px 0px 0px [23]px/.test(cs.boxShadow) ? 2 : 0,
          ),
          text: el.textContent ?? "",
        };
      });
      seen.push(`${info.role}:${info.name || info.text}`);
      if (
        info.role !== "tab" ||
        !seen.slice(0, -1).some((s) => s.startsWith("tab:"))
      )
        rings.push(info.ring);
      await page.keyboard.press("Tab");
    }
    const at = (needle: RegExp, from = 0) =>
      seen.findIndex((s, i) => i >= from && needle.test(s));
    const c = at(/Copy token/);
    const r = at(/(Reveal|Hide) token/, c);
    const t = at(/^tab:/, r);
    const s = at(/Copy snippet/, t);
    const k = at(/checkbox/, s);
    const d = at(/Done/, k);
    expect([c, r, t, s, k, d].every((n) => n >= 0)).toBe(true);
    expect(c).toBeLessThan(r);
    expect(r).toBeLessThan(t);
    expect(t).toBeLessThan(s);
    expect(s).toBeLessThan(k);
    expect(k).toBeLessThan(d);
    expect(rings.every((n) => n >= 2)).toBe(true);
  });

  test.describe("coarse pointer", () => {
    test.use({ ...COARSE_CONTEXT_OPTIONS });
    test("P6 G-21 [viewport]: Reveal, Copy and Done are at least 44px high", async ({
      page,
    }) => {
      await openLive(page);
      for (const h of [
        (await reveal(page).boundingBox())!.height,
        (await copy(page).boundingBox())!.height,
        (await done(page).boundingBox())!.height,
      ]) {
        expect(h).toBeGreaterThanOrEqual(44);
      }
    });
  });

  test("P7 G-82 [viewport]: at 844x390 the body scrolls, Done stays in the footer inside the viewport and the checkbox scrolls into view", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 844, height: 390 } });
    const m = await page.evaluate(() => {
      const body = document.querySelector('[data-slot="dialog-body"]')!;
      return {
        scrollable: body.scrollHeight > body.clientHeight,
        overflowY: getComputedStyle(body).overflowY,
      };
    });
    expect(m.scrollable).toBe(true);
    expect(m.overflowY).toBe("auto");
    const d = await done(page).boundingBox();
    expect(d!.y + d!.height).toBeLessThanOrEqual(390);
    await page.getByRole("checkbox").scrollIntoViewIfNeeded();
    const c = await page.getByRole("checkbox").boundingBox();
    const f = await page.locator('[data-slot="dialog-footer"]').boundingBox();
    expect(c!.y + c!.height).toBeLessThanOrEqual(f!.y + 0.5);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 [axe]: masked, revealed, warned and acknowledged have no violations (${theme})`, async ({
      page,
    }) => {
      await openLive(page, { theme });
      const scan = async () => {
        const results = await new AxeBuilder({ page }).include(PANEL).analyze();
        expect(results.violations).toEqual([]);
      };
      await scan();
      await reveal(page).click();
      await scan();
      await page.keyboard.press("Escape");
      await scan();
      await page.getByRole("checkbox").check();
      await scan();
    });

    test(`P9 [contrast]: value, notice, Copied glyph and text, syntax, checkbox edge pass (${theme})`, async ({
      page,
    }) => {
      await openLive(page, { theme });
      const surface = await colorOf(page, PANEL, "background-color");
      const inset = await colorOf(page, VALUE, "background-color");
      expect(
        ratio(await colorOf(page, `${VALUE} input`), inset),
      ).toBeGreaterThanOrEqual(4.5);
      const notice = '[data-slot="inline-alert"][data-tone="warning"]';
      expect(
        ratio(
          await colorOf(page, `${notice} [data-slot="inline-alert-glyph"]`),
          await colorOf(page, notice, "background-color"),
        ),
      ).toBeGreaterThanOrEqual(3);
      expect(
        ratio(
          await token(page, "--verdict-quarantine"),
          await token(page, "--verdict-quarantine-bg", "background-color"),
        ),
      ).toBeGreaterThanOrEqual(4.5);
      await copy(page).click();
      await expect(copy(page)).toHaveAttribute("data-state", "copied");
      expect(
        ratio(await colorOf(page, '[data-slot="copy-control"]'), surface),
      ).toBeGreaterThanOrEqual(4.5);
      const box = page.locator(
        '[data-slot="secret-reveal-acknowledge"] [role="checkbox"]',
      );
      const edge = await box.evaluate(
        (el) => getComputedStyle(el).borderTopColor,
      );
      expect(ratio(edge, surface)).toBeGreaterThanOrEqual(3);
      const code = page.locator('[data-slot="code-block-body"]');
      expect(
        ratio(
          await code.evaluate((el) => getComputedStyle(el).color),
          await code.evaluate(
            (el) =>
              getComputedStyle(el.closest('[data-slot="code-block-box"]')!)
                .backgroundColor,
          ),
        ),
      ).toBeGreaterThanOrEqual(4.5);
    });
  }

  test("P11 full flow: create, Copy focused, Copied then reset, Done unavailable, Escape warns, tick, Done closes, toast, focus back", async ({
    page,
  }) => {
    await openLive(page);
    await expect(copy(page)).toBeFocused();
    await copy(page).click();
    await expect(copy(page)).toHaveAttribute("data-state", "copied");
    await expect(copy(page)).toContainText("Copied");
    await expect(copy(page)).toHaveAttribute("data-state", "idle", {
      timeout: 4000,
    });
    await expect(done(page)).toHaveAttribute("aria-disabled", "true");
    await escapeDialog(page);
    await expect(page.getByRole("checkbox")).toBeFocused();
    await expect(page.getByText(/can't be shown again/)).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(1);
    await page.getByRole("checkbox").check();
    await done(page).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(
      page.locator('[data-slot="toast-message"]', {
        hasText: "Created token ci-platform",
      }),
    ).toBeVisible();
    await expect(page.locator('[data-probe="done"]')).toHaveText("done 1");
    await expect(
      page.getByRole("button", { name: "Create token" }),
    ).toBeFocused();
  });

  test("P12 OSR-02, G-54 [visual]: no request, URL, title, console line or toast holds the secret across the flow; after close the DOM holds none", async ({
    page,
  }) => {
    const seen: string[] = [];
    page.on("request", (r) => seen.push(r.url(), r.postData() ?? ""));
    page.on("console", (m) => seen.push(m.text()));
    await openLive(page);
    await copy(page).click();
    await reveal(page).click();
    expect(await page.content()).toContain(REST);
    await reveal(page).click();
    await page.keyboard.press("Escape");
    await page.getByRole("checkbox").check();
    await done(page).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(
      page.locator('[data-slot="toast-message"]', {
        hasText: "Created token ci-platform",
      }),
    ).toBeVisible();
    expect(await page.content()).not.toContain(REST);
    expect(await page.title()).not.toContain(REST);
    expect(page.url()).not.toContain(REST);
    expect(seen.join("\n")).not.toContain(REST);
    expect(
      await page.evaluate(
        () =>
          document.querySelector('[role="region"][aria-label*="otification"]')
            ?.textContent ?? "",
      ),
    ).not.toContain(REST);
  });

  test("P13 OSR-07: 60 seconds while revealed re-masks; a hidden page re-masks", async ({
    page,
  }) => {
    await page.clock.install();
    await openLive(page);
    await reveal(page).click();
    await expect(reveal(page)).toHaveAttribute("aria-pressed", "true");
    await page.clock.fastForward(59_000);
    await expect(reveal(page)).toHaveAttribute("aria-pressed", "true");
    await page.clock.fastForward(1_500);
    await expect(reveal(page)).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator(`${VALUE} input`)).toHaveValue("");

    await reveal(page).click();
    await expect(reveal(page)).toHaveAttribute("aria-pressed", "true");
    await page.evaluate(() => {
      Object.defineProperty(document, "visibilityState", {
        configurable: true,
        get: () => "hidden",
      });
      document.dispatchEvent(new Event("visibilitychange"));
    });
    await expect(reveal(page)).toHaveAttribute("aria-pressed", "false");
  });

  test("OSR-05: seven snippets show six tabs and More; choosing NuGet swaps it into the bar", async ({
    page,
  }) => {
    await openLive(page);
    await expect(page.getByRole("tab", { name: /^(?!More$)/ })).toHaveCount(6);
    await page.getByRole("tab", { name: "More" }).click();
    await page.getByRole("menuitem", { name: "NuGet" }).click();
    await expect(page.getByRole("tab", { name: "NuGet" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  test("OSR-04: the tab strip scrolls inside itself at a narrow width and the snippet never holds the secret", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 400, height: 800 } });
    const m = await page.getByRole("tablist").evaluate((el) => ({
      overflowX: getComputedStyle(el).overflowX,
      scrolls: el.scrollWidth > el.clientWidth,
    }));
    expect(m.overflowX).toBe("auto");
    expect(m.scrolls).toBe(true);
    expect(
      await page.locator('[data-slot="secret-reveal-snippets"]').textContent(),
    ).not.toContain(REST);
  });
});
