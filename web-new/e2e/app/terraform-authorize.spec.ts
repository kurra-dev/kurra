import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockRegistries } from "./fixtures/account";
import {
  adminPermissions,
  me,
  mockApi,
  mockOldApp,
  tenantsByOrg,
} from "./fixtures/shell";
import { mockProviders } from "./fixtures/sign-in";

const CHALLENGE = "k".repeat(43);
const params = {
  redirect_uri: "http://localhost:10000/callback",
  state: "state-abc",
  client_id: "kurra-terraform-cli",
  code_challenge: CHALLENGE,
  code_challenge_method: "S256",
};
const PATH = "/dashboard-new/terraform-authorize";
const link = (over: Partial<typeof params> = {}) =>
  `${PATH}?${new URLSearchParams({ ...params, ...over }).toString()}`;

test.use({ viewport: { width: 1280, height: 900 }, locale: "en-US" });

/** The CLI's listener is not running: answer its address so the final navigation completes, and record it. */
async function mockCli(page: Page) {
  const seen: string[] = [];
  await page.route(
    (url) => url.hostname === "localhost" && url.port === "10000",
    (route) => {
      seen.push(route.request().url());
      return route.fulfill({
        contentType: "text/html",
        body: "<title>cli</title><p id='cli'>cli listener</p>",
      });
    },
  );
  return seen;
}

/** POST /oauth/terraform/authorize: records the body and answers with the callback plus a code. */
async function mockAuthorize(
  page: Page,
  answer: (body: Record<string, string>) => { status: number; json: unknown },
) {
  const bodies: Record<string, string>[] = [];
  await page.route("**/oauth/terraform/authorize", (route) => {
    const body = route.request().postDataJSON() as Record<string, string>;
    bodies.push(body);
    expect(route.request().headers()["x-kurra-session"]).toBe("1");
    return route.fulfill(answer(body));
  });
  return bodies;
}

const approveOk = (body: Record<string, string>) => ({
  status: 200,
  json: {
    redirect_uri: `${body["redirect_uri"]}?code=signed.code&state=${body["state"]}`,
  },
});

async function theme(page: Page, value: "light" | "dark") {
  await page.addInitScript((v) => {
    try {
      localStorage.setItem("kurra-theme", v);
    } catch {
      // Storage may be unavailable.
    }
  }, value);
}

// The person holds terraform:pull and tokens:self, and the tenant caps token lifetimes at 90 days (30 by default).
const holder = {
  ...me,
  permissions: [...adminPermissions, "terraform:pull", "tokens:self"],
  token_lifetime: { default_days: 30, max_days: 90 },
};

async function setup(page: Page, fixture: Parameters<typeof mockApi>[1] = {}) {
  await mockApi(page, { me: holder, ...fixture });
  await mockRegistries(page);
  await mockOldApp(page);
}

test.describe("consent", () => {
  test("a cold load of the deep link shows what is being approved, with no app frame", async ({
    page,
  }) => {
    await setup(page);
    await page.goto(link());
    await expect(
      page.getByRole("heading", { level: 1, name: "Authorize Terraform CLI" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Authorize Terraform CLI | kurra");
    await expect(page.locator('[data-slot="shell"]')).toHaveCount(0);
    const details = page.getByLabel("What you're approving");
    await expect(details).toContainText("Terraform or OpenTofu command line");
    // What the token is limited to, not the role of the person approving.
    await expect(details).toContainText("terraform:pull");
    await expect(details).not.toContainText("admin");
    await expect(details).not.toContainText("Token name");
    await expect(details).not.toContainText("Lifetime");
    await expect(details).not.toContainText("Sent to");
    await expect(page.getByText("Signed in as Ada Lovelace")).toBeVisible();
    // The page starts at its heading, not on a button.
    await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await setup(page);
      await page.goto(link());
      await expect(
        page.getByRole("button", { name: "Deny access" }),
      ).toBeVisible();
      const results = await new AxeBuilder({ page }).analyze();
      expect(
        results.violations.map(
          (v) => `${v.id}: ${v.nodes.map((n) => n.target).join(" | ")}`,
        ),
      ).toEqual([]);
    });
  }

  test("is usable on a phone", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 800 });
    await setup(page);
    await page.goto(link());
    const authorize = page.getByRole("button", {
      name: "Authorize Terraform CLI",
    });
    await expect(authorize).toBeVisible();
    const box = await authorize.boundingBox();
    // 32px for a fine pointer; the design system's own coarse-pointer rule makes it 44px on a touch screen.
    expect(box?.height ?? 0).toBeGreaterThanOrEqual(32);
    expect(box?.width ?? 0).toBeLessThanOrEqual(390);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > window.innerWidth,
    );
    expect(overflow).toBe(false);
  });
});

test.describe("approve", () => {
  test("posts the request and lands on the CLI callback with the code", async ({
    page,
  }) => {
    await setup(page);
    const seen = await mockCli(page);
    const bodies = await mockAuthorize(page, approveOk);
    await page.goto(link());
    await page.getByRole("button", { name: "Authorize Terraform CLI" }).click();
    await expect(page.locator("#cli")).toBeVisible();
    // The request, plus the lifetime shown on the page; no registries means all of them.
    expect(bodies).toEqual([{ ...params, expires_in_days: 30 }]);
    expect(seen).toEqual([
      "http://localhost:10000/callback?code=signed.code&state=state-abc",
    ]);
  });

  test("sends the lifetime the person chooses, and refuses one above the maximum on the page", async ({
    page,
  }) => {
    await setup(page);
    await mockCli(page);
    const bodies = await mockAuthorize(page, approveOk);
    await page.goto(link());
    const days = page.getByRole("textbox", { name: /Days until expiry/ });
    await days.fill("91");
    await page.getByRole("button", { name: "Authorize Terraform CLI" }).click();
    await expect(
      page.getByText("Enter at most 90 days.").first(),
    ).toBeVisible();
    expect(bodies).toEqual([]);
    await days.fill("7");
    await page.getByRole("button", { name: "Authorize Terraform CLI" }).click();
    await expect(page.locator("#cli")).toBeVisible();
    expect(bodies).toEqual([{ ...params, expires_in_days: 7 }]);
  });

  test("says before approving that the permission is missing, and leaves Authorize available", async ({
    page,
  }) => {
    await setup(page, {
      me: { ...holder, permissions: [...adminPermissions, "tokens:self"] },
    });
    await page.goto(link());
    await expect(
      page.getByText(/doesn't have the permission this login needs/),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Authorize Terraform CLI" }),
    ).toBeEnabled();
  });

  test("a refused approval stays on the page with a plain error and can be retried", async ({
    page,
  }) => {
    await setup(page);
    await mockCli(page);
    let calls = 0;
    await mockAuthorize(page, (body) =>
      ++calls === 1
        ? {
            status: 500,
            json: { error: { code: "internal_error", message: "x" } },
          }
        : approveOk(body),
    );
    await page.goto(link());
    await page.getByRole("button", { name: "Authorize Terraform CLI" }).click();
    const alert = page.locator('[data-slot="inline-alert"]');
    await expect(alert).toContainText("Couldn't authorize Terraform CLI");
    await expect(alert).toBeFocused();
    await page.getByRole("button", { name: "Authorize Terraform CLI" }).click();
    await expect(page.locator("#cli")).toBeVisible();
  });

  test("never follows a server answer that points off this computer", async ({
    page,
  }) => {
    await setup(page);
    let escaped = false;
    await page.route("http://evil.example.com/**", (route) => {
      escaped = true;
      return route.fulfill({ body: "evil" });
    });
    await mockAuthorize(page, () => ({
      status: 200,
      json: { redirect_uri: "http://evil.example.com/?code=c" },
    }));
    await page.goto(link());
    await page.getByRole("button", { name: "Authorize Terraform CLI" }).click();
    await expect(page.locator('[data-slot="inline-alert"]')).toContainText(
      "Couldn't authorize Terraform CLI",
    );
    expect(page.url()).toContain(PATH);
    expect(escaped).toBe(false);
  });
});

test.describe("deny", () => {
  test("lands on the CLI callback with access_denied and the state, and posts nothing", async ({
    page,
  }) => {
    await setup(page);
    const seen = await mockCli(page);
    const bodies = await mockAuthorize(page, approveOk);
    await page.goto(link());
    await page.getByRole("button", { name: "Deny access" }).click();
    await expect(page.locator("#cli")).toBeVisible();
    expect(bodies).toEqual([]);
    expect(seen).toEqual([
      "http://localhost:10000/callback?error=access_denied&state=state-abc",
    ]);
  });
});

test.describe("a request that cannot be used", () => {
  const cases: [string, Partial<typeof params>, RegExp][] = [
    ["missing state", { state: "" }, /missing required information/],
    ["unknown client", { client_id: "other" }, /doesn't recognize/],
    ["no PKCE", { code_challenge_method: "plain" }, /security check/],
    [
      "a callback on another host",
      { redirect_uri: "http://evil.example.com:10000/callback" },
      /isn't on this computer/,
    ],
    [
      "a callback outside the port range",
      { redirect_uri: "http://localhost:8080/callback" },
      /isn't on this computer/,
    ],
  ];
  for (const [name, over, words] of cases) {
    test(`${name}: a clear error, no buttons to approve, no navigation`, async ({
      page,
    }) => {
      await setup(page);
      const seen = await mockCli(page);
      let evil = false;
      await page.route("http://evil.example.com:10000/**", (route) => {
        evil = true;
        return route.fulfill({ body: "evil" });
      });
      const bodies = await mockAuthorize(page, approveOk);
      await page.goto(link(over));
      await expect(
        page.getByRole("heading", {
          level: 1,
          name: "This login request can't be used",
        }),
      ).toBeVisible();
      await expect(
        page.locator('[data-slot="terraform-authorize-invalid"]'),
      ).toContainText(words);
      await expect(
        page.getByRole("button", { name: "Authorize Terraform CLI" }),
      ).toHaveCount(0);
      await expect(
        page.getByRole("button", { name: "Deny access" }),
      ).toHaveCount(0);
      expect(bodies).toEqual([]);
      expect(seen).toEqual([]);
      expect(evil).toBe(false);
    });
  }

  test("has no axe violations", async ({ page }) => {
    await setup(page);
    await page.goto(link({ state: "" }));
    await expect(
      page.getByRole("button", { name: "Open kurra" }),
    ).toBeVisible();
    const results = await new AxeBuilder({ page }).analyze();
    expect(results.violations.map((v) => v.id)).toEqual([]);
  });
});

test.describe("not signed in", () => {
  test("goes to sign-in and keeps the whole request to come back to", async ({
    page,
  }) => {
    await mockOldApp(page);
    await page.route(
      (url) => url.pathname === "/api/v1/me",
      (route) =>
        route.fulfill({
          status: 401,
          json: { error: { code: "unauthorized", message: "no session" } },
        }),
    );
    await mockProviders(page);
    await page.goto(link());
    await expect(
      page.getByRole("heading", { level: 1, name: "Sign in to kurra" }),
    ).toBeVisible();
    const url = new URL(page.url());
    expect(url.pathname).toBe("/dashboard-new/sign-in");
    const next = url.searchParams.get("next") ?? "";
    expect(next.startsWith("/dashboard-new/terraform-authorize?")).toBe(true);
    const back = new URL(next, "http://x");
    for (const [key, value] of Object.entries(params)) {
      expect(back.searchParams.get(key)).toBe(value);
    }
  });
});

test.describe("tenants", () => {
  test("a person with several tenants can choose, and the request survives the switch", async ({
    page,
  }) => {
    const switched: string[] = [];
    await setup(page, { onSwitch: (id) => switched.push(id) });
    await page.goto(link());
    const chooser = page.getByRole("combobox", {
      name: /Tenant for the token/,
    });
    await expect(chooser).toHaveText(/platform-team/);
    await chooser.click();
    const other = tenantsByOrg["o1"]?.data[1] as { name: string };
    await page.getByRole("option", { name: other.name }).click();
    await expect.poll(() => switched).toEqual(["t2"]);
    // The page reloads at the same address, parameters included.
    await expect(
      page.getByRole("heading", { level: 1, name: "Authorize Terraform CLI" }),
    ).toBeVisible();
    expect(new URL(page.url()).searchParams.get("state")).toBe("state-abc");
    expect(new URL(page.url()).searchParams.get("redirect_uri")).toBe(
      params.redirect_uri,
    );
  });
});
