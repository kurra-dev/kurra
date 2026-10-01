import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockOldApp, viewerMe } from "./fixtures/shell";
import { mockPolicies, newWorld } from "./fixtures/policies";

const BASE = "/dashboard-new/compliance/policies";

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

const row = (page: Page, id: string) => page.locator(`[data-setting="${id}"]`);

test.describe("page", () => {
  test("is reached from the Compliance menu and shows the tenant's policy", async ({
    page,
  }) => {
    await mockPolicies(page, newWorld({ org: { osv_block_severity: "high" } }));
    await mockOldApp(page);
    await page.goto("/dashboard-new/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Policies/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard-new\/compliance\/policies$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Policies" }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 2, name: /OSV\.dev/ }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 2, name: "Ecosystem access" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Policies | kurra");
    await expect(
      page.getByText("The organization sets a minimum of High"),
    ).toBeVisible();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mockPolicies(
        page,
        newWorld({ org: { disabled_ecosystems: ["pypi"] } }),
      );
      await page.goto(BASE);
      await expect(row(page, "eco.pypi")).toHaveAttribute(
        "data-setting-kind",
        "locked",
        { timeout: 20_000 },
      );
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("editing", () => {
  test("an override is saved with its thresholds, and the unsaved guard bar goes away", async ({
    page,
  }) => {
    const world = newWorld({ tenant: { keep: 1 } });
    await mockPolicies(page, world);
    await page.goto(BASE);
    const r = row(page, "npm.enabled");
    await r.getByRole("button", { name: /^Override/ }).click();
    await r.getByRole("switch").click();
    await expect(page.getByText("Unsaved changes")).toBeVisible();
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(page.getByText("Policy saved", { exact: true })).toBeVisible();
    expect(world.puts).toHaveLength(1);
    expect(world.puts[0]?.body.settings).toEqual({
      keep: 1,
      npm_advisory_quarantine_enabled: true,
      npm_advisory_quarantine_severity: "high",
      npm_advisory_block_severity: "critical",
    });
    await expect(page.getByText("Unsaved changes")).toHaveCount(0);
  });

  test("a weaker policy needs a confirmation; Cancel sends nothing", async ({
    page,
  }) => {
    const world = newWorld({
      tenant: { npm_advisory_quarantine_enabled: true },
    });
    await mockPolicies(page, world);
    await page.goto(BASE);
    await row(page, "npm.enabled").getByRole("switch").click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText("Weaken enforcement?");
    await expectNoAxeViolations(page);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(
      page.getByText("Not saved. Your changes are still here."),
    ).toBeVisible();
    expect(world.puts).toHaveLength(0);
    await page.getByRole("button", { name: "Save changes" }).click();
    await page
      .getByRole("alertdialog")
      .getByRole("button", { name: "Save weaker policy" })
      .click();
    await expect(page.getByText("Policy saved", { exact: true })).toBeVisible();
    expect(world.puts[0]?.body.settings).toEqual({
      npm_advisory_quarantine_enabled: false,
    });
  });

  test("leaving with unsaved changes asks first", async ({ page }) => {
    await mockPolicies(page, newWorld());
    await mockOldApp(page);
    await page.goto(BASE);
    const r = row(page, "eco.pypi");
    await r.getByRole("button", { name: /^Override/ }).click();
    await r.getByRole("switch").click();
    await page.getByRole("link", { name: /^Activity/ }).click();
    await expect(
      page.getByRole("group", { name: "Discard changes?" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(/compliance\/policies/);
  });
});

test.describe("organization level", () => {
  test("shows how many tenants override, and saving needs the organization's name typed", async ({
    page,
  }) => {
    const world = newWorld({ other: { disabled_ecosystems: ["go"] } });
    await mockPolicies(page, world);
    await page.goto(`${BASE}?level=organization`);
    const r = row(page, "eco.go");
    await expect(r).toContainText("Applies to 3 tenants, 1 override");
    await r.getByRole("switch").click();
    await page.getByRole("button", { name: "Save changes" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText("Change organization policy?");
    await dialog.getByRole("textbox").fill("Acme Corp");
    await dialog.getByRole("button", { name: "Save for all tenants" }).click();
    await expect(page.getByText("Policy saved", { exact: true })).toBeVisible();
    expect(world.puts[0]).toMatchObject({
      path: "/api/v1/organizations/o1/settings",
      body: { settings: { disabled_ecosystems: ["go"] } },
    });
  });

  test("the scope switch writes the level to the URL", async ({ page }) => {
    await mockPolicies(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("radio", { name: "Organization" }).click();
    await expect(page).toHaveURL(/level=organization/);
    await page.getByRole("radio", { name: "This tenant" }).click();
    await expect(page).not.toHaveURL(/level=/);
  });
});

test.describe("permissions", () => {
  test("a role without settings:write sees the policy but cannot change it", async ({
    page,
  }) => {
    await mockPolicies(page, newWorld(), {
      me: { ...viewerMe, permissions: ["governance:read", "settings:read"] },
    });
    await page.goto(BASE);
    await expect(
      row(page, "eco.npm").getByRole("button", { name: /^Override/ }),
    ).toHaveAttribute("aria-disabled", "true");
    await expect(page.getByRole("radio", { name: "Organization" })).toHaveCount(
      0,
    );
  });

  test("a role with settings:write but not org_tenants:read can edit, from the tenant's own map", async ({
    page,
  }) => {
    const world = newWorld({ tenant: { keep: 1 } });
    await mockPolicies(page, world, {
      me: {
        ...viewerMe,
        permissions: ["governance:read", "settings:read", "settings:write"],
      },
    });
    await page.goto(BASE);
    const switchRow = row(page, "npm.enabled");
    await switchRow.getByRole("button", { name: /^Override/ }).click();
    await switchRow.getByRole("switch").click();
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect.poll(() => world.puts.length).toBe(1);
    expect(world.puts[0]?.body.settings.keep).toBe(1);
  });

  test("an older server without the own map keeps the form read-only for that role", async ({
    page,
  }) => {
    await mockPolicies(page, newWorld(), {
      me: {
        ...viewerMe,
        permissions: ["governance:read", "settings:read", "settings:write"],
      },
      legacy: true,
    });
    await page.goto(BASE);
    await expect(
      row(page, "eco.npm").getByRole("button", { name: /^Override/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  test("a role without settings:read gets the permission state", async ({
    page,
  }) => {
    await mockPolicies(page, newWorld(), {
      me: { ...viewerMe, permissions: ["governance:read"] },
    });
    await page.goto(BASE);
    await expect(page.getByText("You cannot view policy")).toBeVisible();
  });
});
