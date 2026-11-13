import { expect, test, type Page } from "@playwright/test";

import { mockApi } from "./fixtures/shell";

// The menu's counts: one request for everything the tenant counts, and the organization's tenant count.
const TENANT_COUNTS = /\/tenants\/t1\/counts$/;
const ORG_TENANTS = /\/organizations\/o1\/tenants\?limit=200$/;
const COUNT_PATHS = [TENANT_COUNTS, ORG_TENANTS];

async function setup(
  page: Page,
  size: { width: number; height: number },
  theme = "light",
) {
  await page.setViewportSize(size);
  await page.addInitScript((t) => {
    try {
      localStorage.setItem("kurra-theme", t);
    } catch {
      // Storage may be unavailable.
    }
  }, theme);
  await mockApi(page);
}

test.describe("menu counts", () => {
  test("navigating between pages requests each count at most once", async ({
    page,
  }) => {
    const seen: string[] = [];
    // Completed requests only: StrictMode's dev remount aborts the first fetch and starts it again.
    page.on("requestfinished", (r) => {
      const u = new URL(r.url());
      if (u.pathname.startsWith("/api/")) seen.push(u.pathname + u.search);
    });
    await setup(page, { width: 1440, height: 900 });
    await page.goto("/dashboard/packages?q=l");
    await expect(page.getByRole("option", { name: /lodash/ })).toBeVisible();
    await page.getByRole("option", { name: /lodash/ }).click();
    await expect(page).toHaveURL(/name=lodash/);
    await page.goBack();
    await page
      .getByRole("button", { name: "Search", exact: true })
      .first()
      .click()
      .catch(() => {});
    await page.keyboard.press("Escape");
    for (const re of COUNT_PATHS) {
      const n = seen.filter((p) => re.test(p)).length;
      expect(n, String(re)).toBeLessThanOrEqual(1);
    }
    // The badges did load (the assertion above is not vacuous).
    for (const re of COUNT_PATHS) {
      expect(seen.filter((p) => re.test(p)).length, String(re)).toBe(1);
    }
  });

  test("a narrow viewport with the drawer closed requests no count lists", async ({
    page,
  }) => {
    const seen: string[] = [];
    page.on("request", (r) => {
      const u = new URL(r.url());
      seen.push(u.pathname + u.search);
    });
    await setup(page, { width: 390, height: 844 });
    await page.goto("/dashboard/packages");
    await expect(page.locator('[data-slot="shell"]')).toBeVisible();
    await page.waitForLoadState("networkidle");
    // The tenant counts are also the Search page's own (cold-start checklist), so only the tenant count is menu-only.
    for (const re of [ORG_TENANTS]) {
      expect(
        seen.filter((p) => re.test(p)),
        String(re),
      ).toHaveLength(0);
    }
  });
});

test.describe("search placeholder", () => {
  for (const theme of ["light", "dark"]) {
    test(`is not clipped at 390px (${theme})`, async ({ page }) => {
      await setup(page, { width: 390, height: 844 }, theme);
      await page.goto("/dashboard/packages");
      const input = page.getByRole("searchbox", { name: "Search packages" });
      await expect(input).toBeVisible();
      await expect.poll(() => input.getAttribute("placeholder")).toBeTruthy();
      const fits = await input.evaluate((el: HTMLInputElement) => {
        const cs = getComputedStyle(el);
        const c = document.createElement("canvas").getContext("2d")!;
        c.font = `${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
        const text = c.measureText(el.placeholder).width;
        const box =
          el.clientWidth -
          parseFloat(cs.paddingLeft) -
          parseFloat(cs.paddingRight);
        return { text, box, scroll: el.scrollWidth, client: el.clientWidth };
      });
      expect(fits.text).toBeLessThanOrEqual(fits.box);
      expect(fits.scroll).toBeLessThanOrEqual(fits.client);
      await page.screenshot({ path: `e2e/app/shots/narrow-${theme}.png` });
    });
  }

  for (const theme of ["light", "dark"]) {
    test(`keeps the full hint where it fits (1440px, ${theme})`, async ({
      page,
    }) => {
      await setup(page, { width: 1440, height: 900 }, theme);
      await page.goto("/dashboard/packages");
      await expect(
        page.getByRole("searchbox", { name: "Search packages" }),
      ).toHaveAttribute("placeholder", /ecosystem:npm/);
      await page.screenshot({ path: `e2e/app/shots/wide-${theme}.png` });
    });
  }
});
