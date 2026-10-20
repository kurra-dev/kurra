import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page, type Route } from "@playwright/test";

import { mockProviders, mockSignedOut } from "./fixtures/sign-in";

test.use({ viewport: { width: 1280, height: 900 }, locale: "en-US" });

const TOKEN = "signed.token.value";
const PATH = "/dashboard/select-organization";
const BASE = "/oauth/github/select-organization";

const info = {
  login: "octo",
  name: "Octo Cat",
  avatar_url: "",
  organizations: [
    { id: "o2", name: "Zeta Labs", role: "viewer", tenant_count: 1 },
    { id: "o1", name: "Acme Corp", role: "owner", tenant_count: 3 },
  ],
};

interface Mocks {
  lookup?: (route: Route) => Promise<void>;
  choose?: (route: Route) => Promise<void>;
  create?: (route: Route) => Promise<void>;
}

async function mock(page: Page, m: Mocks = {}) {
  await mockSignedOut(page);
  await mockProviders(page);
  await page.route(
    (url) => url.pathname === BASE,
    (route) => {
      if (route.request().method() === "GET")
        return m.lookup ? m.lookup(route) : route.fulfill({ json: info });
      return m.choose ? m.choose(route) : route.fulfill({ json: { ok: true } });
    },
  );
  await page.route(
    (url) => url.pathname === `${BASE}/new-organization`,
    (route) =>
      m.create
        ? m.create(route)
        : route.fulfill({ json: { onboarding_token: "onb.token" } }),
  );
}

async function theme(page: Page, value: "light" | "dark") {
  await page.addInitScript((v) => {
    try {
      localStorage.setItem("kurra-theme", v);
    } catch {
      // Storage may be unavailable.
    }
  }, value);
}

const h1 = (page: Page) => page.getByRole("heading", { level: 1 });
const open = (page: Page) => page.goto(`${PATH}#token=${TOKEN}`);

async function axeClean(page: Page) {
  const results = await new AxeBuilder({ page }).analyze();
  expect(results.violations).toEqual([]);
}

async function noHorizontalScroll(page: Page) {
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

const refused = (route: Route) =>
  route.fulfill({
    status: 422,
    json: { error: { code: "validation_error", message: "used" } },
  });

test.describe("the page", () => {
  test("bare canvas: no menu, the heading in focus, the organizations sorted, one secondary action", async ({
    page,
  }) => {
    await mock(page);
    await open(page);
    await expect(h1(page)).toHaveText("Choose an organization");
    await expect(h1(page)).toBeFocused();
    await expect(page).toHaveTitle("Choose an organization | kurra");
    await expect(page.getByRole("navigation")).toHaveCount(0);
    await expect(page.getByText("Signed in as octo")).toBeVisible();
    const rows = page.getByRole("button", { name: /tenant/ });
    await expect(rows).toHaveCount(2);
    await expect(rows.first()).toContainText("Acme Corp");
    await expect(rows.first()).toContainText("owner, 3 tenants");
    await expect(rows.nth(1)).toContainText("Zeta Labs");
    const box = (await rows.first().boundingBox())!;
    expect(box.height).toBeGreaterThanOrEqual(44);
    await expect(
      page.getByRole("button", { name: "Create an organization" }),
    ).toBeVisible();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no accessibility violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mock(page);
      await open(page);
      await expect(h1(page)).toBeVisible();
      await axeClean(page);
    });
  }

  test("a narrow screen reflows without horizontal scroll and stays accessible", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await mock(page);
    await open(page);
    await expect(h1(page)).toBeVisible();
    await noHorizontalScroll(page);
    await axeClean(page);
  });

  test("reduced motion keeps the page usable", async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await mock(page);
    await open(page);
    await expect(h1(page)).toBeVisible();
    await axeClean(page);
  });
});

test.describe("the token", () => {
  test("is removed from the address bar once read, and never shown", async ({
    page,
  }) => {
    await mock(page);
    await open(page);
    await expect(h1(page)).toBeVisible();
    await expect.poll(() => page.url()).not.toContain(TOKEN);
    expect(new URL(page.url()).search).toBe("");
    expect(new URL(page.url()).pathname).toBe(PATH);
    await expect(page.getByText(TOKEN)).toHaveCount(0);
    expect(await page.content()).not.toContain(TOKEN);
    // Going back does not bring it back: the entry was replaced.
    const history = await page.evaluate(() => window.history.length);
    expect(history).toBeLessThanOrEqual(2);
  });

  test("still works after it was removed from the address", async ({
    page,
  }) => {
    await mock(page);
    await open(page);
    await expect.poll(() => page.url()).not.toContain(TOKEN);
    const posted = page.waitForRequest(
      (r) => r.url().endsWith(BASE) && r.method() === "POST",
    );
    await page.getByRole("button", { name: /Acme Corp/ }).click();
    expect((await posted).postDataJSON()).toEqual({
      token: TOKEN,
      organization_id: "o1",
    });
  });

  for (const [name, answer] of [
    ["missing", ""],
    ["rejected", `#token=${TOKEN}`],
  ] as const) {
    test(`a ${name} token shows the unusable link state with Sign in again`, async ({
      page,
    }) => {
      await mock(page, {
        lookup: (route) =>
          route.fulfill({
            status: 400,
            json: { error: { code: "bad_request", message: "invalid" } },
          }),
      });
      await page.goto(`${PATH}${answer}`);
      await expect(h1(page)).toHaveText("This sign-in link can't be used");
      await expect(h1(page)).toBeFocused();
      await axeClean(page);
      await page.getByRole("button", { name: "Sign in again" }).click();
      await page.waitForURL("**/dashboard/sign-in");
    });
  }
});

test.describe("the actions", () => {
  test("choosing an organization posts it and leaves for the console", async ({
    page,
  }) => {
    await mock(page);
    await open(page);
    const posted = page.waitForRequest(
      (r) => r.url().endsWith(BASE) && r.method() === "POST",
    );
    await page.getByRole("button", { name: /Zeta Labs/ }).click();
    expect((await posted).postDataJSON()).toEqual({
      token: TOKEN,
      organization_id: "o2",
    });
    // No session in this mock, so the console sends the browser on to sign-in.
    await page.waitForURL(/\/dashboard\/(sign-in)?/);
  });

  test("an expired token on choosing shows the expired state", async ({
    page,
  }) => {
    await mock(page, { choose: refused });
    await open(page);
    await page.getByRole("button", { name: /Acme Corp/ }).click();
    await expect(h1(page)).toHaveText("Your sign-in has expired");
    await axeClean(page);
  });

  test("a membership that is gone shows its own state", async ({ page }) => {
    await mock(page, {
      choose: (route) =>
        route.fulfill({
          status: 404,
          json: { error: { code: "not_found", message: "no membership" } },
        }),
    });
    await open(page);
    await page.getByRole("button", { name: /Acme Corp/ }).click();
    await expect(h1(page)).toHaveText("That organization isn't available");
  });

  test("a server error is shown inline and the list stays", async ({
    page,
  }) => {
    await mock(page, {
      choose: (route) =>
        route.fulfill({
          status: 500,
          json: { error: { code: "internal_error", message: "boom" } },
        }),
    });
    await open(page);
    await page.getByRole("button", { name: /Acme Corp/ }).click();
    await expect(
      page.getByText("Couldn't open the organization"),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: /Acme Corp/ })).toBeVisible();
    await axeClean(page);
  });

  test("Create an organization goes to onboarding with the new token", async ({
    page,
  }) => {
    await mock(page);
    await page.route(
      (url) => url.pathname === "/oauth/github/onboarding",
      (route) =>
        route.fulfill({
          status: 400,
          json: { error: { code: "bad_request", message: "x" } },
        }),
    );
    await open(page);
    const posted = page.waitForRequest((r) =>
      r.url().endsWith(`${BASE}/new-organization`),
    );
    // The onboarding page reads the new token from the fragment and looks it up with a header.
    const lookedUp = page.waitForRequest(
      (r) =>
        new URL(r.url()).pathname === "/oauth/github/onboarding" &&
        r.method() === "GET",
    );
    await page.getByRole("button", { name: "Create an organization" }).click();
    expect((await posted).postDataJSON()).toEqual({ token: TOKEN });
    const lookup = await lookedUp;
    expect(lookup.headers()["x-kurra-token"]).toBe("onb.token");
    expect(lookup.url()).not.toContain("onb.token");
  });

  test("a double click sends one request", async ({ page }) => {
    let calls = 0;
    await mock(page, {
      choose: async (route) => {
        calls += 1;
        await new Promise((r) => setTimeout(r, 300));
        await route.fulfill({ json: { ok: true } });
      },
    });
    await open(page);
    const row = page.getByRole("button", { name: /Acme Corp/ });
    await row.dblclick();
    await page.waitForURL(/\/dashboard\/(sign-in)?/);
    expect(calls).toBe(1);
  });

  test("works by keyboard alone", async ({ page }) => {
    await mock(page);
    await open(page);
    await expect(h1(page)).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.getByRole("button", { name: /Acme Corp/ })).toBeFocused();
    const posted = page.waitForRequest(
      (r) => r.url().endsWith(BASE) && r.method() === "POST",
    );
    await page.keyboard.press("Enter");
    expect((await posted).postDataJSON().organization_id).toBe("o1");
  });
});
