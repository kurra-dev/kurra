import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  auditorMe,
  membership,
  mockOrgMembers,
  newWorld,
  tenantAdminMe,
} from "./fixtures/org-members";
import { mockOldApp } from "./fixtures/shell";

const BASE = "/dashboard-new/organization/members";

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

const ledger = (page: Page) =>
  page.getByRole("table", { name: "Organization members", exact: true });
const rowFor = (page: Page, who: string) =>
  ledger(page).getByRole("row").filter({ hasText: who });
const toast = (page: Page, text: string) =>
  page.locator('[data-slot="toast-message"]').filter({ hasText: text });
const openMenu = async (page: Page, who: string, item: string) => {
  await rowFor(page, who)
    .getByRole("button", { name: `Actions for ${who}` })
    .click();
  return page.getByRole("menuitem", { name: item });
};

test.describe("page", () => {
  test("is reached from the Organization menu and lists who holds which role", async ({
    page,
  }) => {
    await mockOrgMembers(page, newWorld());
    await mockOldApp(page);
    await page.goto("/dashboard-new/packages");
    await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: /^Organization members/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard-new\/organization\/members$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Organization members" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Organization members | kurra");
    // Header row plus Ada (owner) and Bob (auditor).
    await expect(ledger(page).getByRole("row")).toHaveCount(3);
    await expect(rowFor(page, "ada@acme.test")).toContainText("Owner");
    await expect(rowFor(page, "ada@acme.test")).toContainText("You");
    await expect(rowFor(page, "bob@acme.test")).toContainText("Auditor");
    await expect(rowFor(page, "bob@acme.test")).toContainText("data-eng");
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations (${mode})`, async ({ page }) => {
      await theme(page, mode);
      await mockOrgMembers(page, newWorld());
      await page.goto(BASE);
      await expect(rowFor(page, "bob@acme.test")).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("gates", () => {
  test("a tenant admin without an organization role gets the no-access state and no organization calls", async ({
    page,
  }) => {
    const paths: string[] = [];
    page.on("request", (r) => paths.push(new URL(r.url()).pathname));
    await mockOrgMembers(page, newWorld(), { me: tenantAdminMe });
    await page.goto(BASE);
    await expect(
      page.getByRole("heading", {
        name: "You need access to view organization members",
      }),
    ).toBeVisible();
    await expect(
      page.getByText(/Organization access comes from an organization role/),
    ).toBeVisible();
    expect(
      paths.filter(
        (p) =>
          p.startsWith("/api/v1/organizations/o1/") &&
          !p.endsWith("/tenants/mine"),
      ),
    ).toEqual([]);
    await expectNoAxeViolations(page);
  });

  test("an auditor reads the list; managing roles is unavailable with the reason", async ({
    page,
  }) => {
    await mockOrgMembers(page, newWorld(), { me: auditorMe });
    await page.goto(BASE);
    await expect(rowFor(page, "bob@acme.test")).toBeVisible();
    await expect(
      page.getByRole("button", { name: /^Grant role/ }),
    ).toHaveAttribute("aria-disabled", "true");
    const change = await openMenu(page, "bob@acme.test", "Change role");
    await expect(change).toHaveAttribute("aria-disabled", "true");
  });
});

test.describe("manage", () => {
  test("grants a role to a person without one", async ({ page }) => {
    const world = newWorld();
    await mockOrgMembers(page, world);
    await page.goto(BASE);
    await expect(rowFor(page, "bob@acme.test")).toBeVisible();
    await page.getByRole("button", { name: "Grant role" }).click();
    const dialog = page.getByRole("dialog", {
      name: "Grant organization role",
    });
    await expect(dialog.getByRole("radio", { name: "Viewer" })).toBeChecked();
    const people = dialog.getByRole("radiogroup", { name: "Person" });
    await expect(people.getByRole("radio")).toHaveCount(2);
    await people.getByRole("radio", { name: "cy@acme.test" }).click();
    await dialog.getByRole("radio", { name: "Auditor" }).click();
    await dialog.getByRole("button", { name: "Grant role" }).click();
    await expect(
      toast(page, "Granted the Auditor role to cy@acme.test"),
    ).toBeVisible();
    expect(world.posts).toEqual([{ user_id: "u3", role: "auditor" }]);
    await expect(rowFor(page, "cy@acme.test")).toContainText("Auditor");
  });

  test("without advanced RBAC, auditor and viewer are unavailable with the reason in view", async ({
    page,
  }) => {
    await mockOrgMembers(page, newWorld({ advancedRbac: false }));
    await page.goto(`${BASE}?grant=true`);
    const dialog = page.getByRole("dialog", {
      name: "Grant organization role",
    });
    await expect(
      dialog.getByRole("radio", { name: "Auditor" }),
    ).toHaveAttribute("aria-disabled", "true");
    await expect(dialog.getByRole("radio", { name: "Viewer" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    await expect(
      dialog.getByText(
        "The auditor and viewer roles require the Enterprise plan. Owner is available on every plan.",
      ),
    ).toBeVisible();
  });

  test("the only owner can't be demoted or removed", async ({ page }) => {
    await mockOrgMembers(page, newWorld());
    await page.goto(BASE);
    await expect(rowFor(page, "ada@acme.test")).toBeVisible();
    const change = await openMenu(page, "ada@acme.test", "Change role");
    await expect(change).toHaveAttribute("aria-disabled", "true");
    await expect(
      page.getByRole("menuitem", { name: /^Remove role/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  test("the server's last-owner refusal is an inline error in the dialog", async ({
    page,
  }) => {
    // Two owners on screen, but the server has already removed the other one.
    const world = newWorld({
      memberships: [membership("u1", "owner"), membership("u2", "owner")],
    });
    await mockOrgMembers(page, world);
    await page.goto(`${BASE}?edit=u2`);
    const dialog = page.getByRole("dialog", {
      name: "Change organization role for bob@acme.test",
    });
    await expect(dialog).toBeVisible();
    world.memberships = [membership("u2", "owner")];
    await dialog.getByRole("radio", { name: "Viewer" }).click();
    await dialog.getByRole("button", { name: "Change role" }).click();
    await expect(
      dialog
        .getByText(/The organization would be left without an owner/)
        .first(),
    ).toBeVisible();
    await expect(dialog).toBeVisible();
  });

  test("removes an auditor after a one-click confirmation", async ({
    page,
  }) => {
    const world = newWorld();
    await mockOrgMembers(page, world);
    await page.goto(BASE);
    await (await openMenu(page, "bob@acme.test", "Remove role")).click();
    const confirm = page.getByRole("alertdialog");
    await expect(confirm).toContainText(
      "Their account and their roles in tenants stay as they are.",
    );
    await confirm.getByRole("button", { name: "Remove role" }).click();
    await expect(
      toast(page, "Removed the organization role of bob@acme.test"),
    ).toBeVisible();
    expect(world.deletes).toEqual(["u2"]);
    await expect(rowFor(page, "bob@acme.test")).toHaveCount(0);
  });
});
