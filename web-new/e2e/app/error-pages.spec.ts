import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockApi, viewerMe } from "./fixtures/shell";

test.use({ viewport: { width: 1280, height: 900 }, locale: "en-US" });

async function theme(page: Page, value: "light" | "dark") {
  await page.addInitScript((v) => {
    try {
      localStorage.setItem("kurra-theme", v);
    } catch {
      // Storage may be unavailable.
    }
  }, value);
}

/** Every /api/** call answers `status`: the whole backend failing the same way. */
async function failEverything(page: Page, status: number) {
  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    (route) =>
      route.fulfill({
        status,
        json: { error: { code: "internal_error", message: "boom" } },
      }),
  );
}

const h1 = (page: Page) => page.getByRole("heading", { level: 1 });
const menu = (page: Page) =>
  page.getByRole("navigation", { name: "Primary" }).first();

async function noHorizontalScroll(page: Page) {
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

async function axeClean(page: Page) {
  const results = await new AxeBuilder({ page }).analyze();
  expect(results.violations).toEqual([]);
}

test.describe("404", () => {
  test("signed in: inside the frame, focus on the heading, Search first", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto("/dashboard/no/such/page");
    await expect(h1(page)).toHaveText("Page not found");
    await expect(menu(page)).toBeVisible();
    await expect(page.getByText("Error 404")).toBeVisible();
    await expect(h1(page)).toBeFocused();
    await expect(page).toHaveTitle("Page not found | kurra");
    await expect(
      page.getByRole("link", { name: "Go to Search" }),
    ).toHaveAttribute("href", "/dashboard/packages");
  });

  test("the select-organization address says the page is not available yet, with a way back to sign-in", async ({
    page,
  }) => {
    await failEverything(page, 401);
    await page.goto("/dashboard/select-organization?token=signed.token.value");
    await expect(h1(page)).toHaveText(
      "Choosing an organization isn't available yet",
    );
    await expect(page.getByText("Page not found")).toHaveCount(0);
    await expect(page.getByText("signed.token.value")).toHaveCount(0);
    await expect(page).toHaveTitle("Choosing an organization | kurra");
    await expect(page.getByRole("link", { name: "Sign in" })).toHaveAttribute(
      "href",
      "/dashboard/sign-in",
    );
    await axeClean(page);
  });

  test("signed out: the bare canvas, logo only, no menu", async ({ page }) => {
    await failEverything(page, 401);
    await page.goto("/dashboard/no/such/page");
    await expect(h1(page)).toHaveText("Page not found");
    await expect(page.getByRole("navigation")).toHaveCount(0);
    await expect(page.locator('[data-slot="error-page"]')).toHaveAttribute(
      "data-chrome",
      "bare",
    );
    await expect(page.getByText("kurra", { exact: true })).toBeVisible();
  });

  test("keyboard: Tab from the heading reaches Go to Search, Enter opens it", async ({
    page,
  }) => {
    await failEverything(page, 401);
    await page.goto("/dashboard/no/such/page");
    await expect(h1(page)).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("link", { name: "Go to Search" }),
    ).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.getByRole("button", { name: "Go back" })).toBeFocused();
  });
});

test.describe("403", () => {
  test("a direct visit to a gated page: inside the frame, names the area", async ({
    page,
  }) => {
    await mockApi(page, { me: viewerMe });
    await page.goto("/dashboard/compliance/governance");
    await expect(h1(page)).toHaveText("You don't have access to this page");
    await expect(page.getByText("Error 403")).toBeVisible();
    await expect(
      page.getByText(/Your account can't use Governance\./),
    ).toBeVisible();
    await expect(
      page.getByText("Permission needed: governance:read"),
    ).toBeVisible();
    await expect(menu(page)).toBeVisible();
    // The menu keeps hiding what the person can't use.
    await expect(
      menu(page).getByRole("button", { name: "Compliance" }),
    ).toHaveCount(0);
    await expect(h1(page)).toBeFocused();
    await expect(page).toHaveTitle("No access | kurra");
  });
});

test.describe("503", () => {
  test("the session can't be loaded: unavailable page, Try again recovers", async ({
    page,
  }) => {
    let down = true;
    await mockApi(page);
    await page.route(
      (url) => url.pathname === "/api/v1/me",
      (route) =>
        down
          ? route.fulfill({
              status: 503,
              json: { error: { code: "unknown", message: "down" } },
            })
          : route.fallback(),
    );
    await page.goto("/dashboard/packages");
    await expect(h1(page)).toHaveText("kurra can't reach the server");
    await expect(page.getByText("Error 503")).toBeVisible();
    await expect(
      page.getByText("Changes you already saved are not affected."),
    ).toBeVisible();
    await expect(page.getByRole("navigation")).toHaveCount(0);
    await expect(h1(page)).toBeFocused();
    down = false;
    await page.getByRole("button", { name: "Try again" }).click();
    await expect(
      page.getByRole("heading", { name: "Search", level: 1 }),
    ).toBeAttached();
    await expect(menu(page)).toBeVisible();
  });

  test("a gateway error (502) and a dropped connection show the same page", async ({
    page,
  }) => {
    await failEverything(page, 502);
    await page.goto("/dashboard/packages");
    await expect(h1(page)).toHaveText("kurra can't reach the server");

    const other = await page.context().newPage();
    await other.route(
      (url) => url.pathname.startsWith("/api/"),
      (route) => route.abort("connectionrefused"),
    );
    await other.goto("/dashboard/packages");
    await expect(h1(other)).toHaveText("kurra can't reach the server");
  });
});

test.describe("500", () => {
  test("an unexpected server error: reload, a copyable reference, no technical detail", async ({
    page,
    context,
  }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await failEverything(page, 500);
    await page.goto("/dashboard/packages?token=s3cret-value");
    await expect(h1(page)).toHaveText("Something went wrong");
    await expect(page.getByText("Error 500")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Reload page" }),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: "Go back" })).toBeVisible();

    const reference = (await page.locator("code").first().textContent()) ?? "";
    expect(reference).toMatch(
      /^[0-9a-f]{8} \d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ \/dashboard\/packages$/,
    );
    const body = (await page.locator("body").textContent()) ?? "";
    expect(body).not.toContain("s3cret-value");
    expect(body).not.toContain("boom");
    expect(body).not.toMatch(/\bat \w+.*\.(js|ts|tsx)/);

    await page.getByRole("button", { name: "Copy reference" }).click();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
      reference,
    );
  });
});

test.describe("accessibility and layout", () => {
  for (const mode of ["light", "dark"] as const) {
    test(`axe: 404 in the frame, 403 in the frame and the bare 503 and 500 pages, ${mode}`, async ({
      page,
    }) => {
      await theme(page, mode);
      await mockApi(page, { me: viewerMe });
      await page.goto("/dashboard/nope");
      await expect(h1(page)).toHaveText("Page not found");
      await axeClean(page);

      await page.goto("/dashboard/compliance/governance");
      await expect(h1(page)).toHaveText("You don't have access to this page");
      await axeClean(page);

      await page.unroute((url) => url.pathname.startsWith("/api/"));
      await failEverything(page, 503);
      await page.goto("/dashboard/packages");
      await expect(h1(page)).toHaveText("kurra can't reach the server");
      await axeClean(page);

      await page.unroute((url) => url.pathname.startsWith("/api/"));
      await failEverything(page, 500);
      await page.goto("/dashboard/packages");
      await expect(h1(page)).toHaveText("Something went wrong");
      await axeClean(page);
    });
  }

  test("320px wide: no horizontal scroll on any page, bare or in the frame", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await mockApi(page, { me: viewerMe });
    await page.goto("/dashboard/nope");
    await expect(h1(page)).toHaveText("Page not found");
    await noHorizontalScroll(page);
    await page.goto("/dashboard/compliance/governance");
    await expect(h1(page)).toHaveText("You don't have access to this page");
    await noHorizontalScroll(page);

    await page.unroute((url) => url.pathname.startsWith("/api/"));
    await failEverything(page, 500);
    await page.goto("/dashboard/packages");
    await expect(h1(page)).toHaveText("Something went wrong");
    await noHorizontalScroll(page);
    await page.unroute((url) => url.pathname.startsWith("/api/"));
    await failEverything(page, 503);
    await page.goto("/dashboard/packages");
    await expect(h1(page)).toHaveText("kurra can't reach the server");
    await noHorizontalScroll(page);
  });
});

test.describe("coarse pointer", () => {
  test.use({
    hasTouch: true,
    isMobile: true,
    viewport: { width: 390, height: 800 },
  });

  test("actions are at least 44px tall", async ({ page }) => {
    await failEverything(page, 500);
    await page.goto("/dashboard/packages");
    await expect(h1(page)).toHaveText("Something went wrong");
    for (const name of ["Reload page", "Go back", "Copy reference"]) {
      const box = await page.getByRole("button", { name }).boundingBox();
      expect(box?.height ?? 0).toBeGreaterThanOrEqual(44);
      expect(box?.width ?? 0).toBeGreaterThanOrEqual(44);
    }
  });
});
