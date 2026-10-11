import { expect, test, type Page } from "@playwright/test";

import { mockApi } from "./fixtures/shell";
import { mockProviders } from "./fixtures/sign-in";

async function mockMe(page: Page, status: 200 | 401) {
  if (status === 200) return mockApi(page);
  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    (route) =>
      route.fulfill({ status: 401, json: { error: { code: "unauthorized" } } }),
  );
}

test("signed in: / lands on /packages", async ({ page }) => {
  await mockMe(page, 200);
  await page.goto("/dashboard/");
  await expect(page).toHaveURL(/\/dashboard\/packages$/);
  await expect(
    page.getByRole("heading", { name: "Search", level: 1 }),
  ).toBeAttached();
});

test("signed out: a full navigation to the sign-in page with next", async ({
  page,
}) => {
  await mockMe(page, 401);
  await mockProviders(page);

  await page.goto("/dashboard/packages?q=lodash");
  await page.waitForURL(/\/dashboard\/sign-in\?next=/);
  const next = new URL(page.url()).searchParams.get("next");
  expect(next).toBe("/dashboard/packages?q=lodash");
  await expect(
    page.getByRole("heading", { name: "Sign in to kurra", level: 1 }),
  ).toBeVisible();
});

test("signed out at the root: next is the app root", async ({ page }) => {
  await mockMe(page, 401);
  await mockProviders(page);
  await page.goto("/dashboard/");
  await page.waitForURL(/\/dashboard\/sign-in\?next=/);
  expect(new URL(page.url()).searchParams.get("next")).toBe("/dashboard/");
});

test("an unknown URL shows not-found", async ({ page }) => {
  await mockMe(page, 200);
  await page.goto("/dashboard/no-such-page");
  await expect(
    page.getByRole("heading", { name: "Page not found" }),
  ).toBeVisible();
});
