import { expect, test, type Page } from "@playwright/test";

const me = {
  user_id: "u1",
  role: "admin",
  permissions: [],
  tenant: { id: "t1", name: "Acme Tenant", slug: "acme", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme Org" },
  login: "ada",
};

// Mocks the API by pathname (a glob would also catch Vite's own /src/app/lib/api.ts).
async function mockMe(page: Page, status: 200 | 401) {
  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    (route) =>
      status === 200
        ? route.fulfill({ json: me })
        : route.fulfill({
            status: 401,
            json: { error: { code: "unauthorized" } },
          }),
  );
}

test("signed in: / lands on /packages with the tenant and parsed search", async ({
  page,
}) => {
  await mockMe(page, 200);
  await page.goto("/dashboard-new/");
  await expect(page).toHaveURL(/\/dashboard-new\/packages$/);
  await expect(page.getByTestId("tenant-name")).toHaveText("Acme Tenant");

  await page.goto("/dashboard-new/packages?q=lodash&ecosystem=npm");
  await expect(page.getByTestId("search-params")).toContainText(
    '"q": "lodash"',
  );
  await expect(page.getByTestId("search-params")).toContainText(
    '"ecosystem": "npm"',
  );
});

test("signed out: a full navigation to /dashboard/ with next", async ({
  page,
}) => {
  await mockMe(page, 401);
  // The old app is not served by this dev server: answer its URL so the navigation completes.
  await page.route(
    (url) => url.pathname === "/dashboard/",
    (route) =>
      route.fulfill({
        contentType: "text/html",
        body: "<title>sign-in</title>",
      }),
  );

  await page.goto("/dashboard-new/packages?q=lodash");
  await page.waitForURL(/\/dashboard\/\?next=/);
  const next = new URL(page.url()).searchParams.get("next");
  expect(next).toBe("/dashboard-new/packages?q=lodash");
});

test("signed out at the root: next is the app root", async ({ page }) => {
  await mockMe(page, 401);
  await page.route(
    (url) => url.pathname === "/dashboard/",
    (route) =>
      route.fulfill({
        contentType: "text/html",
        body: "<title>sign-in</title>",
      }),
  );
  await page.goto("/dashboard-new/");
  await page.waitForURL(/\/dashboard\/\?next=/);
  expect(new URL(page.url()).searchParams.get("next")).toBe("/dashboard-new/");
});

test("an unknown URL shows not-found", async ({ page }) => {
  await mockMe(page, 200);
  await page.goto("/dashboard-new/no-such-page");
  await expect(
    page.getByRole("heading", { name: "Page not found" }),
  ).toBeVisible();
});
