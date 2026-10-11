import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  mockOrgSettings,
  newWorld,
  tenantAdminMe,
  viewerRoleMe,
} from "./fixtures/org-settings";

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

const toast = (page: Page, text: string) =>
  page.locator('[data-slot="toast-message"]').filter({ hasText: text });
const nameField = (page: Page) =>
  page.getByRole("textbox", { name: "Organization name" });
const ceilingField = (page: Page) =>
  page.getByRole("textbox", { name: "Token lifetime ceiling" });
const ttlField = (page: Page) =>
  page.getByRole("textbox", { name: "Workload identity token lifetime" });
const rail = (page: Page) =>
  page.getByRole("navigation", { name: "On this page" });

test.describe("page", () => {
  test("is reached from the Organization menu and shows General and Operational limits", async ({
    page,
  }) => {
    await mockOrgSettings(page, newWorld());
    await page.goto("/dashboard/packages");
    await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: /^Settings/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/organization\/settings$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Organization settings" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Organization settings | kurra");
    await expect(nameField(page)).toHaveValue("Acme Corp");
    await expect(
      page.getByRole("heading", { level: 2, name: "General" }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 2, name: "Operational limits" }),
    ).toBeVisible();
    await expect(page.getByText("o1", { exact: true })).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Copy organization ID" }),
    ).toBeVisible();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations (${mode})`, async ({ page }) => {
      await theme(page, mode);
      await mockOrgSettings(page, newWorld());
      await page.goto(BASE);
      await expect(nameField(page)).toBeVisible();
      await expect(ceilingField(page)).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }

  test("has no axe violations in the read-only view (dark) and with the lifetime row locked", async ({
    page,
  }) => {
    await theme(page, "dark");
    await mockOrgSettings(page, newWorld({ workloadIdentity: false }), {
      me: viewerRoleMe,
    });
    await page.goto(BASE);
    await expect(ceilingField(page)).toBeVisible();
    await expectNoAxeViolations(page);
  });
});

test.describe("section list", () => {
  test("jumps to a section and moves focus to its heading", async ({
    page,
  }) => {
    await mockOrgSettings(page, newWorld());
    await page.goto(BASE);
    await rail(page).getByRole("link", { name: "Operational limits" }).click();
    await expect(page).toHaveURL(/#limits$/);
    await expect(
      page.getByRole("heading", { level: 2, name: "Operational limits" }),
    ).toBeFocused();
  });

  test("stays in view while the page scrolls", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 420 });
    await mockOrgSettings(page, newWorld());
    await page.goto(BASE);
    await expect(ceilingField(page)).toBeVisible();
    const before = await rail(page).boundingBox();
    expect(before).not.toBeNull();
    // The scrolling element is whichever one the shell makes scrollable: scroll the first that can, and prove it moved.
    const scrolled = await page.evaluate(() => {
      const scroller = [...document.querySelectorAll<HTMLElement>("*")].find(
        (el) =>
          el.scrollHeight > el.clientHeight + 40 &&
          /auto|scroll/.test(getComputedStyle(el).overflowY),
      );
      const target = scroller ?? document.scrollingElement;
      target?.scrollBy(0, 400);
      return (target?.scrollTop ?? 0) > 0;
    });
    expect(scrolled).toBe(true);
    const after = await rail(page).boundingBox();
    expect(after).not.toBeNull();
    // Stuck below the top bar: its top did not follow the content up and out of the window.
    expect(after!.y).toBeGreaterThanOrEqual(0);
    expect(after!.y).toBeLessThan(200);
    await expect(rail(page)).toBeInViewport();
  });

  test("folds into a disclosure at a narrow width", async ({ page }) => {
    await page.setViewportSize({ width: 480, height: 900 });
    await mockOrgSettings(page, newWorld());
    await page.goto(BASE);
    const trigger = page.getByRole("button", { name: "On this page" });
    await expect(trigger).toBeVisible();
    await expect(
      rail(page).getByRole("link", { name: "Operational limits" }),
    ).toBeHidden();
    await trigger.click();
    await rail(page).getByRole("link", { name: "Operational limits" }).click();
    await expect(page).toHaveURL(/#limits$/);
    await expectNoAxeViolations(page);
    // No horizontal scroll on the page.
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
  });
});

test.describe("General", () => {
  test("renames the organization", async ({ page }) => {
    const world = newWorld();
    await mockOrgSettings(page, world);
    await page.goto(BASE);
    await nameField(page).fill("  Acme Holdings ");
    await expect(page.getByText("Unsaved changes").first()).toBeVisible();
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(
      toast(page, "Organization renamed to Acme Holdings"),
    ).toBeVisible();
    expect(world.puts).toEqual([{ name: "Acme Holdings" }]);
    await expect(page.getByText("Unsaved changes")).toHaveCount(0);
    await expect(nameField(page)).toHaveValue("Acme Holdings");
  });

  test("says what is wrong with an empty name and sends nothing", async ({
    page,
  }) => {
    const world = newWorld();
    await mockOrgSettings(page, world);
    await page.goto(BASE);
    await nameField(page).fill("");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(
      page.getByText("Enter a name for the organization."),
    ).toBeVisible();
    await expect(nameField(page)).toHaveAttribute("aria-invalid", "true");
    expect(world.puts).toEqual([]);
  });

  test("shows a server error on the name field", async ({ page }) => {
    await mockOrgSettings(
      page,
      newWorld({ renameError: "must be at most 80 characters" }),
    );
    await page.goto(BASE);
    await nameField(page).fill("Other");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(page.getByText("must be at most 80 characters")).toBeVisible();
  });

  test("asks before leaving with an unsaved name", async ({ page }) => {
    await mockOrgSettings(page, newWorld());
    await page.goto(BASE);
    await nameField(page).fill("Unsaved");
    await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: /^Tenants/ })
      .click();
    const guard = page.getByRole("group", { name: "Discard changes?" });
    await expect(guard).toBeVisible();
    await guard.getByRole("button", { name: "Keep editing" }).click();
    await expect(nameField(page)).toHaveValue("Unsaved");
    await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: /^Tenants/ })
      .click();
    await page
      .getByRole("group", { name: "Discard changes?" })
      .getByRole("button", { name: "Discard changes" })
      .click();
    await expect(page).toHaveURL(/\/organization\/tenants$/);
  });
});

test.describe("Operational limits", () => {
  test("saves the changed keys as a patch and leaves the other keys alone", async ({
    page,
  }) => {
    const world = newWorld();
    await mockOrgSettings(page, world);
    await page.goto(BASE);
    await ceilingField(page).fill("30");
    await ttlField(page).fill("600");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(toast(page, "Operational limits saved")).toBeVisible();
    expect(world.patches).toEqual([
      {
        token_max_lifetime_days: 30,
        workload_identity_token_ttl_seconds: 600,
      },
    ]);
    // What Policies keeps in the same map is still there.
    expect(world.settings).toEqual({
      disabled_ecosystems: ["npm"],
      token_max_lifetime_days: 30,
      workload_identity_token_ttl_seconds: 600,
    });
  });

  test("an emptied field removes its key", async ({ page }) => {
    const world = newWorld({
      settings: { token_max_lifetime_days: 30, keep: true },
    });
    await mockOrgSettings(page, world);
    await page.goto(BASE);
    await expect(ceilingField(page)).toHaveValue("30");
    await ceilingField(page).fill("");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(toast(page, "Operational limits saved")).toBeVisible();
    expect(world.patches).toEqual([{ token_max_lifetime_days: null }]);
    expect(world.settings).toEqual({ keep: true });
  });

  test("refuses a lifetime out of range", async ({ page }) => {
    const world = newWorld();
    await mockOrgSettings(page, world);
    await page.goto(BASE);
    await ttlField(page).fill("5000");
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(
      page.getByText(
        "Enter a whole number of seconds from 60 to 3600, or leave it empty.",
      ),
    ).toBeVisible();
    expect(world.patches).toEqual([]);
  });

  test("shows the lifetime row locked when the plan lacks workload identity", async ({
    page,
  }) => {
    await mockOrgSettings(page, newWorld({ workloadIdentity: false }));
    await page.goto(BASE);
    const row = page
      .locator('[data-slot="settings-row"]')
      .filter({ hasText: "Workload identity token lifetime" });
    await expect(row).toHaveAttribute("data-locked", "");
    await expect(row.getByRole("textbox")).toHaveCount(0);
  });
});

test.describe("permissions", () => {
  test("a viewer reads the values and cannot change them", async ({ page }) => {
    await mockOrgSettings(
      page,
      newWorld({ settings: { token_max_lifetime_days: 45 } }),
      { me: viewerRoleMe },
    );
    await page.goto(BASE);
    await expect(
      page.getByText(/can read these settings but not change them/),
    ).toBeVisible();
    await expect(ceilingField(page)).toHaveValue("45");
    await expect(ceilingField(page)).toHaveAttribute("readonly", "");
    await expect(nameField(page)).toHaveAttribute("readonly", "");
    await expect(
      page.getByRole("button", { name: "Save changes" }),
    ).toHaveCount(0);
  });

  test("a tenant admin without an organization role gets the no-access state", async ({
    page,
  }) => {
    await mockOrgSettings(page, newWorld(), { me: tenantAdminMe });
    await page.goto(BASE);
    await expect(
      page.getByRole("heading", {
        name: "You can't open organization settings",
      }),
    ).toBeVisible();
  });
});
