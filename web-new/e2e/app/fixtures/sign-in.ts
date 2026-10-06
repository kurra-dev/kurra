import type { Page } from "@playwright/test";

/** Answers the public provider list the sign-in page asks for. Default: GitHub is configured. */
export async function mockProviders(
  page: Page,
  providers: { id: string }[] | number = [{ id: "github" }],
) {
  await page.route(
    (url) => url.pathname === "/oauth/providers",
    (route) =>
      typeof providers === "number"
        ? route.fulfill({ status: providers, json: {} })
        : route.fulfill({ json: { data: providers } }),
  );
}

/** Signed out: the identity call answers 401, as the sign-in page and the route guards expect. */
export async function mockSignedOut(page: Page) {
  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    (route) =>
      route.fulfill({
        status: 401,
        json: { error: { code: "unauthorized", message: "no session" } },
      }),
  );
}
