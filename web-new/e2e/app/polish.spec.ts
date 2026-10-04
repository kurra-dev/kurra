import { expect, test, type Page } from "@playwright/test";

import { mockApi, mockOldApp } from "./fixtures/shell";

const COUNT_PATHS = [
  /\/tenants\/t1\/registries\?kind=mirror&state=active&limit=200$/,
  /\/tenants\/t1\/registries\?kind=hosted&state=active&limit=200$/,
  /\/tenants\/t1\/upstream-credentials$/,
  /\/tenants\/t1\/users\?limit=200$/,
  /\/tenants\/t1\/tokens\?limit=200$/,
  /\/tenants\/t1\/artifacts\/governance$/,
  /\/organizations\/o1\/tenants$/,
];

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
  await mockOldApp(page);
}

test.describe("menu counts", () => {
  test("navigating between pages requests each count at most once", async ({
    page,
  }) => {
    const seen: string[] = [];
    page.on("request", (r) => {
      const u = new URL(r.url());
      if (u.pathname.startsWith("/api/")) seen.push(u.pathname + u.search);
    });
    await setup(page, { width: 1440, height: 900 });
    await page.goto("/dashboard-new/packages?q=l");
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
    expect(seen.filter((p) => COUNT_PATHS[0]!.test(p)).length).toBe(1);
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
    await page.goto("/dashboard-new/packages");
    await expect(page.locator('[data-slot="shell"]')).toBeVisible();
    await page.waitForLoadState("networkidle");
    // The mirrors list is the Search page's own (cold-start checklist), so it is not a menu request.
    const menuOnly = COUNT_PATHS.filter(
      (re) =>
        !re.test("/tenants/t1/registries?kind=mirror&state=active&limit=200"),
    );
    for (const re of menuOnly) {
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
      await page.goto("/dashboard-new/packages");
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
      await page.goto("/dashboard-new/packages");
      await expect(
        page.getByRole("searchbox", { name: "Search packages" }),
      ).toHaveAttribute("placeholder", /ecosystem:npm/);
      await page.screenshot({ path: `e2e/app/shots/wide-${theme}.png` });
    });
  }
});
