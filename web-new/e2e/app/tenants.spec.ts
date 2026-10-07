import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  anchoredPopup,
  openAnchoredAndExpect,
} from "./fixtures/anchored-popup";
import {
  mockTenants,
  newWorld,
  readerMe,
  record,
  tenantAdminMe,
} from "./fixtures/tenants";

const BASE = "/dashboard/organization/tenants";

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
  page.getByRole("table", { name: "Tenants", exact: true });
const rowFor = (page: Page, name: string) =>
  ledger(page).getByRole("row").filter({ hasText: name });
const toast = (page: Page, text: string) =>
  page.locator('[data-slot="toast-message"]').filter({ hasText: text });
const openMenu = async (page: Page, name: string, item: string) => {
  await rowFor(page, name)
    .getByRole("button", { name: `Actions for ${name}` })
    .click();
  return page.getByRole("menuitem", { name: item });
};

test.describe("page", () => {
  test("is reached from the Organization menu and lists the tenants", async ({
    page,
  }) => {
    await mockTenants(page, newWorld());
    await page.goto("/dashboard/packages");
    await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: /^Tenants/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/organization\/tenants$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Tenants" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Tenants | kurra");
    // Header row plus three tenants, by name.
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    await expect(rowFor(page, "platform-team")).toContainText("Current");
    await expect(rowFor(page, "data-eng")).not.toContainText("Current");
    await expect(rowFor(page, "data-eng")).toContainText("data-eng-0a1b2c3d");
    // Two accounts in data-eng, one in platform-team.
    await expect(rowFor(page, "data-eng").getByRole("cell").nth(1)).toHaveText(
      "2",
    );
    await expect(page.getByText("3 of 5 tenants")).toBeVisible();
  });

  test("the scope switcher's Manage tenants link opens it", async ({
    page,
  }) => {
    await mockTenants(page, newWorld());
    await page.goto("/dashboard/packages");
    await page.getByRole("button", { name: /^Organization Acme Corp/ }).click();
    await page
      .getByRole("dialog", { name: "Switch organization or tenant" })
      .getByRole("link", { name: "Manage tenants" })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/organization\/tenants$/);
    await expect(rowFor(page, "security")).toBeVisible();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations (${mode})`, async ({ page }) => {
      await theme(page, mode);
      await mockTenants(page, newWorld());
      await page.goto(BASE);
      await expect(rowFor(page, "security")).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test(`has no axe violations with the inspector open (${mode})`, async ({
      page,
    }) => {
      await theme(page, mode);
      await mockTenants(page, newWorld());
      await page.goto(`${BASE}?tenant=t2`);
      await expect(
        page.getByRole("complementary", { name: "data-eng" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }

  test("fits a narrow viewport without a horizontal page scroll", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 800 });
    await mockTenants(page, newWorld());
    await page.goto(BASE);
    await expect(rowFor(page, "security")).toBeVisible();
    const overflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
    await expectNoAxeViolations(page);
  });
});

test.describe("popups inside the dialog", () => {
  test("the Add me as select stays anchored and Escape closes only the popup", async ({
    page,
  }) => {
    await mockTenants(page, newWorld({ newer: true }));
    await page.goto(BASE);
    await expect(rowFor(page, "security")).toBeVisible();
    await page.getByRole("button", { name: "Add tenant" }).click();
    const dialog = page.getByRole("dialog", { name: "Add tenant" });
    await openAnchoredAndExpect(
      page,
      dialog.getByRole("combobox", { name: /Add me as/ }),
      dialog,
    );
    await page.keyboard.press("Escape");
    await expect(anchoredPopup(page)).toHaveCount(0);
    await expect(dialog).toBeVisible();
  });
});

test.describe("URL state", () => {
  test("search lives in the URL and survives a reload", async ({ page }) => {
    await mockTenants(page, newWorld());
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    await page.getByRole("searchbox", { name: "Search tenants" }).fill("sec");
    await expect(page).toHaveURL(/q=sec/);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await page.reload();
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await expect(
      page.getByRole("searchbox", { name: "Search tenants" }),
    ).toHaveValue("sec");
  });

  test("a sort is in the URL", async ({ page }) => {
    await mockTenants(page, newWorld());
    await page.goto(`${BASE}?sort=created&dir=desc`);
    await expect(ledger(page).getByRole("row").nth(1)).toContainText(
      "security",
    );
    await expect(ledger(page).getByRole("row").nth(3)).toContainText(
      "platform-team",
    );
  });
});

test.describe("inspector", () => {
  test("opens from a row, shows the facts and closes with its X", async ({
    page,
  }) => {
    await mockTenants(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("link", { name: "data-eng", exact: true }).click();
    await expect(page).toHaveURL(/tenant=t2/);
    const drawer = page.getByRole("complementary", { name: "data-eng" });
    await expect(drawer).toContainText("data-eng-0a1b2c3d");
    await expect(drawer).toContainText("You're working in a different tenant.");
    // The header X is the only close control: the footer carries actions only.
    await expect(drawer.getByRole("button", { name: "Close" })).toHaveCount(1);
    await drawer.getByRole("button", { name: "Close" }).click();
    await expect(page).not.toHaveURL(/tenant=/);
    await expect(drawer).toHaveCount(0);
  });

  test("closes on a press outside, not inside, and Escape returns focus to the row", async ({
    page,
  }) => {
    await mockTenants(page, newWorld());
    await page.goto(BASE);
    const link = page.getByRole("link", { name: "data-eng", exact: true });
    await link.click();
    const drawer = page.getByRole("complementary", { name: "data-eng" });
    await expect(drawer).toBeVisible();
    await drawer.getByRole("heading", { name: "data-eng" }).click();
    await expect(drawer).toBeVisible();
    await page.getByRole("heading", { level: 1, name: "Tenants" }).click();
    await expect(drawer).toHaveCount(0);
    await expect(page).not.toHaveURL(/tenant=/);
    await expect(link).toBeFocused();

    await link.click();
    await expect(drawer).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveCount(0);
  });

  test("warns about a tenant that is not in the organization", async ({
    page,
  }) => {
    await mockTenants(page, newWorld());
    await page.goto(`${BASE}?tenant=gone`);
    await expect(page.getByText("Tenant not found")).toBeVisible();
  });
});

test.describe("gates", () => {
  test("a tenant admin without an organization role gets the no-access state and no tenant list call", async ({
    page,
  }) => {
    const world = newWorld();
    await mockTenants(page, world, { me: tenantAdminMe });
    await page.goto(BASE);
    await expect(
      page.getByRole("heading", { name: "You can't view tenants" }),
    ).toBeVisible();
    expect(world.listCalls).toBe(0);
    await expectNoAxeViolations(page);
  });

  test("a viewer reads the list; every write is unavailable with the permission named", async ({
    page,
  }) => {
    await mockTenants(page, newWorld(), { me: readerMe });
    await page.goto(BASE);
    await expect(rowFor(page, "data-eng")).toBeVisible();
    const add = page.getByRole("button", { name: "Add tenant" });
    await expect(add).toHaveAttribute("aria-disabled", "true");
    for (const item of ["Rename tenant", "Give access", "Delete tenant"]) {
      await expect(await openMenu(page, "data-eng", item)).toHaveAttribute(
        "aria-disabled",
        "true",
      );
      await page.keyboard.press("Escape");
    }
  });
});

test.describe("manage", () => {
  test("adds a tenant by name, derives the slug and opens it", async ({
    page,
  }) => {
    const world = newWorld();
    await mockTenants(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Add tenant" }).click();
    await expect(page).toHaveURL(/new=add/);
    const dialog = page.getByRole("dialog", { name: "Add tenant" });
    await dialog.getByRole("textbox", { name: /^Name/ }).fill("QA Staging");
    await dialog.getByRole("button", { name: "Add tenant" }).click();
    await expect(toast(page, "Tenant QA Staging added")).toBeVisible();
    expect(world.creates).toHaveLength(1);
    expect(world.creates[0]?.name).toBe("QA Staging");
    expect(world.creates[0]?.slug).toMatch(/^qa-staging-[0-9a-f]{8}$/);
    const drawer = page.getByRole("complementary", { name: "QA Staging" });
    await expect(drawer).toContainText(
      "don't have an account in this tenant yet",
    );
    await expect(
      drawer.getByRole("button", { name: "Switch to this tenant" }),
    ).toHaveAttribute("aria-disabled", "true");
    await expect(rowFor(page, "QA Staging")).toBeVisible();
  });

  test("a required name is refused before sending, and the limit makes Add unavailable", async ({
    page,
  }) => {
    const world = newWorld({ limit: 3 });
    await mockTenants(page, world);
    await page.goto(BASE);
    await expect(page.getByText("3 of 3 tenants")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Add tenant" }),
    ).toHaveAttribute("aria-disabled", "true");
    // A stale link still reaches the dialog; the server's refusal is shown in it.
    await page.goto(`${BASE}?new=add`);
    const dialog = page.getByRole("dialog", { name: "Add tenant" });
    await dialog.getByRole("button", { name: "Add tenant" }).click();
    await expect(dialog.getByText("Enter a name.").first()).toBeVisible();
    expect(world.creates).toHaveLength(0);
    await dialog.getByRole("textbox", { name: /^Name/ }).fill("QA");
    await dialog.getByRole("button", { name: "Add tenant" }).click();
    await expect(
      dialog.getByText(/has reached its tenant limit/).first(),
    ).toBeVisible();
  });

  test("renames from the row menu", async ({ page }) => {
    const world = newWorld();
    await mockTenants(page, world);
    await page.goto(BASE);
    await (await openMenu(page, "data-eng", "Rename tenant")).click();
    const dialog = page.getByRole("dialog", { name: "Rename data-eng" });
    const name = dialog.getByRole("textbox", { name: /^Name/ });
    await name.fill("analytics");
    await dialog.getByRole("button", { name: "Save name" }).click();
    await expect(toast(page, "Renamed to analytics")).toBeVisible();
    expect(world.renames).toEqual([{ id: "t2", name: "analytics" }]);
    await expect(rowFor(page, "analytics")).toBeVisible();
    // The name changed, the slug did not.
    await expect(rowFor(page, "analytics")).toContainText("data-eng-0a1b2c3d");
    await expect(
      page.getByRole("link", { name: "data-eng", exact: true }),
    ).toHaveCount(0);
  });

  test("deleting asks for the name and states what happens; the current tenant can't be deleted", async ({
    page,
  }) => {
    const world = newWorld();
    await mockTenants(page, world);
    await page.goto(BASE);
    const current = await openMenu(page, "platform-team", "Delete tenant");
    await expect(current).toHaveAttribute("aria-disabled", "true");
    await page.keyboard.press("Escape");

    await (await openMenu(page, "data-eng", "Delete tenant")).click();
    const confirm = page.getByRole("alertdialog");
    await expect(confirm).toContainText("stop working at once");
    await expect(confirm).toContainText("2 people lose their accounts in it");
    await expect(confirm).toContainText("kurra can't restore them");
    const button = confirm.getByRole("button", { name: "Delete tenant" });
    await expect(button).toHaveAttribute("aria-disabled", "true");
    await confirm.getByRole("textbox").fill("data-eng");
    await confirm.getByRole("button", { name: "Delete tenant" }).click();
    await expect(toast(page, "data-eng deleted")).toBeVisible();
    expect(world.deletes).toEqual(["t2"]);
    await expect(rowFor(page, "data-eng")).toHaveCount(0);
    await expect(ledger(page).getByRole("row")).toHaveCount(3);
  });

  test("gives an organization member access to a tenant", async ({ page }) => {
    const world = newWorld();
    await mockTenants(page, world);
    await page.goto(BASE);
    await (await openMenu(page, "data-eng", "Give access")).click();
    const dialog = page.getByRole("dialog", {
      name: "Give access to data-eng",
    });
    // Only the person without an account there is offered.
    await expect(dialog.getByRole("radio")).toHaveCount(1);
    await dialog.getByRole("radio", { name: "cy@acme.test" }).click();
    await dialog.getByRole("button", { name: "Give access" }).click();
    await expect(
      toast(page, "cy@acme.test now has the Reader role in data-eng"),
    ).toBeVisible();
    expect(world.grants).toEqual([
      { id: "t2", email: "cy@acme.test", role: "reader" },
    ]);
  });

  test("switches into a tenant and reloads; one without an account can't be switched to", async ({
    page,
  }) => {
    const world = newWorld();
    await mockTenants(page, world);
    await page.goto(BASE);
    await expect(
      await openMenu(page, "security", "Switch to this tenant"),
    ).toHaveAttribute("aria-disabled", "true");
    await page.keyboard.press("Escape");
    await (await openMenu(page, "data-eng", "Switch to this tenant")).click();
    await expect.poll(() => world.switches).toEqual(["t2"]);
    await expect(page).toHaveURL(/\/dashboard\/organization\/tenants$/);
  });

  test("a server failure to add shows in the dialog", async ({ page }) => {
    const world = newWorld({
      failCreate: { status: 500, code: "internal_error", message: "boom" },
    });
    await mockTenants(page, world);
    await page.goto(`${BASE}?new=add`);
    const dialog = page.getByRole("dialog", { name: "Add tenant" });
    await dialog.getByRole("textbox", { name: /^Name/ }).fill("QA");
    await dialog.getByRole("button", { name: "Add tenant" }).click();
    await expect(
      dialog.getByText(/Couldn't add the tenant\./).first(),
    ).toBeVisible();
    await expect(dialog.getByRole("textbox", { name: /^Name/ })).toHaveValue(
      "QA",
    );
  });

  test("shows the first-run state when the organization has none", async ({
    page,
  }) => {
    await mockTenants(page, newWorld({ tenants: [], people: [], mine: [] }));
    await page.goto(BASE);
    await expect(page.getByText("No tenants yet")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Add tenant" }).last(),
    ).toBeVisible();
  });

  test("a tenant added elsewhere shows after Refresh", async ({ page }) => {
    const world = newWorld();
    await mockTenants(page, world);
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    world.tenants = [...world.tenants, record("t7", "sandbox")];
    // Refresh sits in the toolbar's More options menu at this width.
    // The toolbar settles its layout after load and can drop an early press, so retry until the menu is open.
    const refresh = page.getByRole("menuitem", { name: "Refresh" });
    await expect(async () => {
      if (!(await refresh.isVisible()))
        await page.getByRole("button", { name: "More options" }).click();
      await expect(refresh).toBeVisible({ timeout: 1000 });
    }).toPass();
    await refresh.click();
    await expect(rowFor(page, "sandbox")).toBeVisible();
  });
});

test.describe("a newer server", () => {
  const removedWorld = () =>
    newWorld({
      newer: true,
      registries: { t1: 4, t2: 1 },
      removed: [record("t9", "legacy", "2025-12-01T10:00:00Z")],
    });

  test("shows the server's member and registry counts", async ({ page }) => {
    await mockTenants(page, removedWorld());
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    // Cells after the name: slug, members, registries, created.
    await expect(rowFor(page, "data-eng").getByRole("cell").nth(1)).toHaveText(
      "2",
    );
    await expect(
      rowFor(page, "platform-team").getByRole("cell").nth(2),
    ).toHaveText("4");
  });

  test("adds by name and adds the person with a role in the same request", async ({
    page,
  }) => {
    const world = removedWorld();
    await mockTenants(page, world);
    await page.goto(BASE);
    await expect(rowFor(page, "security")).toBeVisible();
    await page.getByRole("button", { name: "Add tenant" }).click();
    const dialog = page.getByRole("dialog", { name: "Add tenant" });
    await dialog.getByRole("textbox", { name: /^Name/ }).fill("QA Staging");
    await dialog.getByRole("combobox", { name: /Add me as/ }).click();
    await page.getByRole("option", { name: "Reader" }).click();
    await dialog.getByRole("button", { name: "Add tenant" }).click();
    await expect(toast(page, "Tenant QA Staging added")).toBeVisible();
    expect(world.creates).toEqual([
      { name: "QA Staging", grant_creator: "reader" },
    ]);
  });

  test("lists removed tenants on request and restores one", async ({
    page,
  }) => {
    const world = removedWorld();
    await mockTenants(page, world);
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    await expect(rowFor(page, "legacy")).toHaveCount(0);

    await page.goto(`${BASE}?removed=show`);
    await expect(ledger(page).getByRole("row")).toHaveCount(5);
    await expect(rowFor(page, "legacy")).toContainText("Removed");
    await expect(page.getByText("Showing removed tenants")).toBeVisible();

    await (await openMenu(page, "legacy", "Restore tenant")).click();
    const dialog = page.getByRole("dialog", { name: "Restore legacy" });
    await expect(dialog).toContainText("nobody has access");
    await dialog.getByRole("button", { name: "Restore tenant" }).click();
    await expect(toast(page, "legacy restored")).toBeVisible();
    expect(world.restores).toEqual([{ id: "t9" }]);
    await expect(
      page.getByRole("complementary", { name: "legacy" }),
    ).toBeVisible();
  });

  test("a removed tenant's inspector says what a restore brings back", async ({
    page,
  }) => {
    await mockTenants(page, removedWorld());
    await page.goto(`${BASE}?removed=show&tenant=t9`);
    const drawer = page.getByRole("complementary", { name: "legacy" });
    await expect(drawer).toContainText("This tenant was removed");
    await expect(
      drawer.getByRole("button", { name: "Restore tenant" }),
    ).toBeVisible();
    await expect(
      drawer.getByRole("button", { name: "Rename tenant" }),
    ).toHaveCount(0);
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations with removed tenants shown (${mode})`, async ({
      page,
    }) => {
      await theme(page, mode);
      await mockTenants(page, removedWorld());
      await page.goto(`${BASE}?removed=show`);
      await expect(rowFor(page, "legacy")).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test(`has no axe violations with the restore dialog open (${mode})`, async ({
      page,
    }) => {
      await theme(page, mode);
      await mockTenants(page, removedWorld());
      await page.goto(`${BASE}?removed=show&restore=t9`);
      await expect(
        page.getByRole("dialog", { name: "Restore legacy" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("an older server", () => {
  test("has no removed filter, no registries column and no Add me field", async ({
    page,
  }) => {
    await mockTenants(page, newWorld());
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    await expect(
      ledger(page).getByRole("columnheader", { name: "Registries" }),
    ).toHaveCount(0);
    await page.getByRole("button", { name: "Add tenant" }).click();
    await expect(
      page
        .getByRole("dialog", { name: "Add tenant" })
        .getByRole("combobox", { name: /Add me as/ }),
    ).toHaveCount(0);
  });
});
