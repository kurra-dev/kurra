import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  mockSso,
  newSsoWorld,
  ssoAuditorMe,
} from "./fixtures/org-settings-sso";

const BASE = "/dashboard/organization/settings";

test.use({ viewport: { width: 1440, height: 1000 } });

async function theme(page: Page, value: "light" | "dark") {
  await page.addInitScript((v) => {
    localStorage.setItem("kurra-theme", v);
  }, value);
}

async function expectNoAxeViolations(page: Page) {
  // The shell owns the main landmark; this page renders inside it.
  const results = await new AxeBuilder({ page })
    .disableRules(["landmark-one-main", "region"])
    .analyze();
  expect(
    results.violations.map(
      (v) => `${v.id}: ${v.nodes.map((n) => n.target).join(" | ")}`,
    ),
  ).toEqual([]);
}

const table = (page: Page) =>
  page.getByRole("table", { name: "Single sign-on connections" });
// The inspector is a non-modal panel at this width and a dialog at a narrow one: found by its slot and title.
const drawer = (page: Page, name: string) =>
  page
    .locator('[data-slot="drawer-content"]')
    .filter({ has: page.getByRole("heading", { name, exact: true }) });
const toast = (page: Page, text: string) =>
  page.locator('[data-slot="toast-message"]').filter({ hasText: text });

test.describe("section", () => {
  test("lists the connections, in the section list, with the heading and anchor", async ({
    page,
  }) => {
    await mockSso(page, newSsoWorld());
    await page.goto(BASE);
    await expect(
      page.getByRole("heading", { level: 2, name: "Single sign-on" }),
    ).toBeVisible();
    await expect(table(page).getByRole("link", { name: "Okta" })).toBeVisible();
    await expect(
      table(page).getByRole("link", { name: "Entra" }),
    ).toBeVisible();
    await page
      .getByRole("navigation", { name: "On this page" })
      .getByRole("link", { name: "Single sign-on" })
      .click();
    await expect(page).toHaveURL(/#sso$/);
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations, with the inspector open (${mode})`, async ({
      page,
    }) => {
      await theme(page, mode);
      await mockSso(page, newSsoWorld());
      await page.goto(BASE);
      await expect(table(page)).toBeVisible();
      await expectNoAxeViolations(page);
      await page.goto(`${BASE}?sso=c1`);
      await expect(drawer(page, "Okta")).toBeVisible();
      await expect(
        drawer(page, "Okta").getByRole("list", {
          name: "groups is engineering",
        }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }

  test("keeps working at a narrow width: the section list folds and nothing scrolls sideways", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 480, height: 900 });
    await mockSso(page, newSsoWorld());
    await page.goto(BASE);
    await expect(table(page)).toBeVisible();
    await page.getByRole("button", { name: "On this page" }).click();
    await expect(
      page
        .getByRole("navigation", { name: "On this page" })
        .getByRole("link", { name: "Single sign-on" }),
    ).toBeVisible();
    await expectNoAxeViolations(page);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
  });

  test("shows a locked state, with no connections requested, when the plan lacks sso", async ({
    page,
  }) => {
    await mockSso(page, newSsoWorld({ sso: false }));
    await page.goto(BASE);
    await expect(
      page.getByText("Single sign-on isn't in your plan"),
    ).toBeVisible();
    await expect(table(page)).toHaveCount(0);
  });

  test("says the edition does not offer it on the open-source build", async ({
    page,
  }) => {
    await mockSso(page, newSsoWorld({ sso: false, edition: "oss" }));
    await page.goto(BASE);
    await expect(
      page.getByText(/Single sign-on isn't available/),
    ).toBeVisible();
    await expect(
      page.getByText("Single sign-on isn't in your plan"),
    ).toHaveCount(0);
  });

  test("is read-only for an auditor", async ({ page }) => {
    await mockSso(page, newSsoWorld(), { me: ssoAuditorMe });
    await page.goto(`${BASE}?sso=c1`);
    await expect(drawer(page, "Okta")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Add OpenID Connect" }),
    ).toHaveAttribute("aria-disabled", "true");
    await expect(
      drawer(page, "Okta").getByRole("button", { name: "Edit" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

test.describe("inspector", () => {
  test("shows the values to enter at the identity provider with copy controls", async ({
    page,
  }) => {
    await mockSso(page, newSsoWorld());
    await page.goto(BASE);
    await table(page).getByRole("link", { name: "Okta" }).click();
    await expect(page).toHaveURL(/[?&]sso=c1/);
    const d = drawer(page, "Okta");
    await expect(
      d.getByText("https://kurra.example/sso/c1/oidc/callback"),
    ).toBeVisible();
    await expect(
      d.getByRole("button", { name: "Copy Redirect URI" }),
    ).toBeVisible();
    await expect(d.getByText("Stored, never shown")).toBeVisible();
  });

  test("closes on a press outside it and from its header", async ({ page }) => {
    await mockSso(page, newSsoWorld());
    await page.goto(`${BASE}?sso=c1`);
    await expect(drawer(page, "Okta")).toBeVisible();
    await page.getByRole("heading", { level: 1 }).click();
    await expect(drawer(page, "Okta")).toBeHidden();
    await expect(page).not.toHaveURL(/sso=c1/);
    await page.goto(`${BASE}?sso=c1`);
    await drawer(page, "Okta")
      .getByRole("button", { name: /^Close/ })
      .click();
    await expect(drawer(page, "Okta")).toBeHidden();
  });

  test("shows the SAML values: ACS URL, entity ID and metadata URL", async ({
    page,
  }) => {
    await mockSso(page, newSsoWorld());
    await page.goto(`${BASE}?sso=c2`);
    const d = drawer(page, "Entra");
    await expect(
      d.getByText("https://kurra.example/sso/c2/saml/acs"),
    ).toBeVisible();
    await expect(
      d.getByRole("button", { name: "Copy Service provider entity ID" }),
    ).toBeVisible();
    await expect(d.getByText(/This connection is disabled/)).toBeVisible();
  });
});

test.describe("connections", () => {
  test("adds an OpenID Connect connection and opens it", async ({ page }) => {
    const world = newSsoWorld();
    await mockSso(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Add OpenID Connect" }).click();
    const dialog = page.getByRole("dialog", {
      name: "Add OpenID Connect connection",
    });
    await dialog.getByRole("button", { name: "Add connection" }).click();
    await expect(
      dialog.getByText("Enter the issuer URL.").first(),
    ).toBeVisible();
    await dialog.getByRole("textbox", { name: /^Name/ }).fill("Okta two");
    await dialog
      .getByRole("textbox", { name: /^Issuer URL/ })
      .fill("https://login.example.com");
    await dialog.getByRole("textbox", { name: /^Client ID/ }).fill("abc");
    await dialog.getByLabel(/^Client secret/).fill("s3cret-value");
    await dialog.getByRole("button", { name: "Add connection" }).click();
    await expect(drawer(page, "Okta two")).toBeVisible();
    expect(world.created).toMatchObject([
      {
        protocol: "oidc",
        name: "Okta two",
        oidc_issuer: "https://login.example.com",
        oidc_client_secret: "s3cret-value",
      },
    ]);
    await expect(page.getByText("s3cret-value")).toHaveCount(0);
  });

  test("deletes a connection after its name is typed", async ({ page }) => {
    const world = newSsoWorld();
    await mockSso(page, world);
    await page.goto(`${BASE}?sso=c2`);
    await drawer(page, "Entra").getByRole("button", { name: "Delete" }).click();
    const dialog = page.getByRole("alertdialog", { name: "Delete Entra" });
    await expect(
      dialog.getByText(/People it already gave access to keep that access/),
    ).toBeVisible();
    await dialog.getByRole("textbox").fill("Entra");
    await dialog.getByRole("button", { name: "Delete connection" }).click();
    await expect(toast(page, "Deleted Entra")).toBeVisible();
    expect(world.connections.map((c) => c.id)).toEqual(["c1"]);
  });

  test("enables a disabled connection", async ({ page }) => {
    const world = newSsoWorld();
    await mockSso(page, world);
    await page.goto(`${BASE}?sso=c2`);
    await drawer(page, "Entra").getByRole("button", { name: "Enable" }).click();
    await expect(toast(page, "Enabled Entra")).toBeVisible();
    expect(world.patched).toEqual([{ enabled: true }]);
  });
});

test.describe("mapping", () => {
  test("shows one value with every tenant and role it grants", async ({
    page,
  }) => {
    await mockSso(page, newSsoWorld());
    await page.goto(`${BASE}?sso=c1`);
    const eng = drawer(page, "Okta").getByRole("list", {
      name: "groups is engineering",
    });
    await expect(eng.getByText("Publisher in Platform")).toBeVisible();
    await expect(eng.getByText("Reader in Payments")).toBeVisible();
    await expect(
      drawer(page, "Okta").getByText(/The person is refused/),
    ).toBeVisible();
  });

  test("maps one value to two tenants in one request", async ({ page }) => {
    const world = newSsoWorld({ rules: [] });
    await mockSso(page, world);
    await page.goto(`${BASE}?sso=c1`);
    await drawer(page, "Okta")
      .getByRole("button", { name: "Add mapping" })
      .click();
    const dialog = page.getByRole("dialog", { name: "Add mapping" });
    await dialog.getByRole("textbox", { name: /^Value/ }).fill("finance");
    await dialog
      .getByRole("radiogroup", { name: "Tenant 1" })
      .getByRole("radio", { name: "Payments" })
      .click();
    await dialog.getByRole("button", { name: "Add another tenant" }).click();
    await dialog
      .getByRole("radiogroup", { name: "Tenant 2" })
      .getByRole("radio", { name: "Data" })
      .click();
    await dialog.getByRole("button", { name: "Add mapping" }).click();
    await expect(
      drawer(page, "Okta").getByRole("list", { name: "groups is finance" }),
    ).toBeVisible();
    expect(world.addedRules).toEqual([
      {
        attribute: "groups",
        value: "finance",
        targets: [
          { tenant_id: "t2", role: "reader" },
          { tenant_id: "t3", role: "reader" },
        ],
      },
    ]);
  });

  test("removes one tenant and role from a value after a confirmation", async ({
    page,
  }) => {
    const world = newSsoWorld();
    await mockSso(page, world);
    await page.goto(`${BASE}?sso=c1`);
    await drawer(page, "Okta")
      .getByRole("button", { name: "Remove Reader in Payments" })
      .click();
    const dialog = page.getByRole("alertdialog", { name: "Remove mapping" });
    await dialog.getByRole("button", { name: "Remove mapping" }).click();
    await expect(toast(page, "Mapping removed")).toBeVisible();
    expect(world.rules.map((r) => r.id)).toEqual(["r1", "r3"]);
  });

  test("tells what a sample sign-in would get", async ({ page }) => {
    const world = newSsoWorld();
    await mockSso(page, world);
    await page.goto(`${BASE}?sso=c1`);
    const d = drawer(page, "Okta");
    await d
      .getByRole("textbox", { name: "Claims and attributes" })
      .fill("groups=engineering");
    await d.getByRole("button", { name: "Check access" }).click();
    const result = d.getByRole("group", { name: "Result" });
    await expect(
      result.getByText("This person would get 2 tenant and role pairs."),
    ).toBeVisible();
    await expect(result.getByText("Publisher in Platform")).toBeVisible();
    expect(world.previews).toEqual([
      { attributes: { groups: ["engineering"] } },
    ]);
    await d
      .getByRole("textbox", { name: "Claims and attributes" })
      .fill("groups=sales");
    await d.getByRole("button", { name: "Check access" }).click();
    await expect(
      d.getByText(/No access. This person would be refused/),
    ).toBeVisible();
  });
});
