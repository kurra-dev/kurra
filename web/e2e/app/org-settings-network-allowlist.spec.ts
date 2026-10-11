import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  allowlistAuditorMe,
  mockAllowlist,
  newAllowlistWorld,
} from "./fixtures/org-network-allowlist";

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
const section = (page: Page) =>
  page.locator(
    '[data-slot="org-settings-section"][data-section="network-allowlist"]',
  );
const list = (page: Page) =>
  page.getByRole("table", { name: "Network allowlist" });
const addButton = (page: Page) =>
  section(page).getByRole("button", { name: "Add entry" });
const addDialog = (page: Page) =>
  page.getByRole("dialog", { name: "Add to the allowlist" });
const prefixField = (page: Page) =>
  addDialog(page).getByRole("textbox", { name: /^Range or hostname/ });
const submit = (page: Page) =>
  addDialog(page).getByRole("button", { name: "Add to allowlist" });

/** Closes the add dialog with unsaved input: it asks before throwing the input away. */
async function discardAdd(page: Page) {
  await page.keyboard.press("Escape");
  await page
    .getByRole("group", { name: "Discard changes?" })
    .getByRole("button", { name: "Discard changes" })
    .click();
  await expect(addDialog(page)).toBeHidden();
}

async function open(page: Page) {
  await page.goto(BASE);
  await expect(list(page)).toBeVisible();
  await expect(list(page).getByText("10.20.0.0/16")).toBeVisible();
}

test.describe("section", () => {
  test("lists the entries with who added them and when, and is in the section list", async ({
    page,
  }) => {
    await mockAllowlist(page, newAllowlistWorld());
    await open(page);
    await expect(
      page.getByRole("heading", { level: 2, name: "Network allowlist" }),
    ).toBeVisible();
    await expect(
      page
        .getByRole("navigation", { name: "On this page" })
        .getByRole("link", { name: "Network allowlist" }),
    ).toBeVisible();
    const first = list(page)
      .getByRole("row")
      .filter({ hasText: "10.20.0.0/16" });
    await expect(first).toContainText("Internal Artifactory");
    await expect(first).toContainText("Ada Lovelace");
    await expect(first.locator("time")).toHaveAttribute(
      "datetime",
      "2026-03-14T10:00:00Z",
    );
    await expect(section(page).getByText("2 of 100 entries")).toBeVisible();
  });

  test("jumps to the section from the link at #network-allowlist", async ({
    page,
  }) => {
    await mockAllowlist(page, newAllowlistWorld());
    await page.goto(`${BASE}#network-allowlist`);
    await expect(list(page)).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 2, name: "Network allowlist" }),
    ).toBeInViewport();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations: list, add dialog, remove confirmation (${mode})`, async ({
      page,
    }) => {
      await theme(page, mode);
      await mockAllowlist(page, newAllowlistWorld());
      await open(page);
      await expectNoAxeViolations(page);

      await addButton(page).click();
      await expect(addDialog(page)).toBeVisible();
      await prefixField(page).fill("8.8.8.0/24");
      await submit(page).click();
      await expect(prefixField(page)).toHaveAttribute("aria-invalid", "true");
      await expectNoAxeViolations(page);
      await discardAdd(page);

      await list(page)
        .getByRole("button", { name: "Actions for 10.20.0.0/16" })
        .click();
      await page.getByRole("menuitem", { name: "Remove" }).click();
      await expect(
        page.getByRole("alertdialog", {
          name: "Remove 10.20.0.0/16 from the allowlist?",
        }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }

  test("has no axe violations when empty (dark), and explains the allowlist and the risk", async ({
    page,
  }) => {
    await theme(page, "dark");
    await mockAllowlist(page, newAllowlistWorld({ entries: [] }));
    await page.goto(BASE);
    await expect(
      page.getByText("No private addresses are allowed"),
    ).toBeVisible();
    await expect(
      page.getByText(
        /lets every tenant of the organization reach everything inside it/,
      ),
    ).toBeVisible();
    await expectNoAxeViolations(page);
  });

  test("fits a narrow viewport without scrolling the page sideways", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 480, height: 900 });
    await mockAllowlist(page, newAllowlistWorld());
    await page.goto(BASE);
    await expect(list(page)).toBeVisible();
    await expect(list(page).getByText("10.20.0.0/16")).toBeVisible();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
    await expectNoAxeViolations(page);
    await addButton(page).click();
    await expect(addDialog(page)).toBeVisible();
    await expectNoAxeViolations(page);
  });
});

test.describe("plan and edition", () => {
  test("stays as a locked state without the entitlement, and asks for nothing", async ({
    page,
  }) => {
    const world = newAllowlistWorld({ licensed: false });
    await mockAllowlist(page, world);
    await page.goto(BASE);
    const locked = section(page);
    await expect(
      page.getByRole("heading", { level: 2, name: "Network allowlist" }),
    ).toBeVisible();
    await expect(
      locked.getByRole("link", { name: /Contact sales/ }),
    ).toBeVisible();
    await expect(list(page)).toHaveCount(0);
    expect(world.lists).toBe(0);
    await expectNoAxeViolations(page);
  });

  test("shows only the edition note on kurra's hosted service, and asks for nothing", async ({
    page,
  }) => {
    const world = newAllowlistWorld({ edition: "saas", licensed: false });
    await mockAllowlist(page, world);
    await page.goto(BASE);
    await expect(
      page.getByText(
        "Network allowlist isn't available on kurra's hosted service.",
      ),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 2, name: "Network allowlist" }),
    ).toHaveCount(0);
    await expect(
      page
        .getByRole("navigation", { name: "On this page" })
        .getByRole("link", { name: "Network allowlist" }),
    ).toHaveCount(0);
    expect(world.lists).toBe(0);
    await expectNoAxeViolations(page);
  });
});

test.describe("add", () => {
  test("shows how a bare address is stored, posts it and lists it", async ({
    page,
  }) => {
    const world = newAllowlistWorld();
    await mockAllowlist(page, world);
    await open(page);
    await addButton(page).click();
    await prefixField(page).fill("10.30.5.1");
    await expect(addDialog(page)).toContainText("Saved as 10.30.5.1/32");
    await addDialog(page)
      .getByRole("textbox", { name: /^Description/ })
      .fill("Build cache");
    await submit(page).click();
    await expect(toast(page, "Added 10.30.5.1 to the allowlist")).toBeVisible();
    expect(world.posts).toEqual([
      { prefix: "10.30.5.1", description: "Build cache" },
    ]);
    await expect(addDialog(page)).toBeHidden();
    await expect(list(page).getByText("10.30.5.1")).toBeVisible();
    await expect(section(page).getByText("3 of 100 entries")).toBeVisible();
  });

  test("says what is wrong before asking, and asks nothing", async ({
    page,
  }) => {
    const world = newAllowlistWorld();
    await mockAllowlist(page, world);
    await open(page);
    await addButton(page).click();
    for (const [typed, problem] of [
      ["0.0.0.0/0", /This range includes public addresses/],
      ["169.254.0.0/16", /includes a cloud metadata address/],
      ["not a host!", /Enter a range such as/],
      ["10.20.9.9/16", /This is already on the allowlist/],
    ] as const) {
      await prefixField(page).fill(typed);
      await submit(page).click();
      await expect(addDialog(page).getByText(problem)).toBeVisible();
      await expect(prefixField(page)).toHaveAttribute("aria-invalid", "true");
    }
    expect(world.posts).toEqual([]);
  });

  test("shows the server's refusal on the field it names and keeps what was typed", async ({
    page,
  }) => {
    const world = newAllowlistWorld({
      postFailure: {
        status: 422,
        code: "validation_error",
        details: [
          { field: "prefix", message: "the server refuses this range" },
        ],
      },
    });
    await mockAllowlist(page, world);
    await open(page);
    await addButton(page).click();
    await prefixField(page).fill("10.40.0.0/16");
    await submit(page).click();
    await expect(
      addDialog(page).getByText("the server refuses this range"),
    ).toBeVisible();
    await expect(prefixField(page)).toHaveValue("10.40.0.0/16");
    expect(world.posts).toHaveLength(1);
  });

  test("closes with Escape and the header X, and starts empty the next time", async ({
    page,
  }) => {
    await mockAllowlist(page, newAllowlistWorld());
    await open(page);
    await addButton(page).click();
    await prefixField(page).fill("10.50.0.0/16");
    await discardAdd(page);
    await addButton(page).click();
    await expect(prefixField(page)).toHaveValue("");
    await addDialog(page).getByRole("button", { name: "Close" }).click();
    await expect(addDialog(page)).toBeHidden();
  });
});

test.describe("remove", () => {
  test("states the effect, removes the entry and says so", async ({ page }) => {
    const world = newAllowlistWorld();
    await mockAllowlist(page, world);
    await open(page);
    await list(page)
      .getByRole("button", { name: "Actions for 10.20.0.0/16" })
      .click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    const dialog = page.getByRole("alertdialog", {
      name: "Remove 10.20.0.0/16 from the allowlist?",
    });
    await expect(dialog).toContainText(
      "Private addresses matching 10.20.0.0/16 stop being allowed.",
    );
    await expect(dialog).toContainText("New mirrors can't be pointed at it");
    await dialog.getByRole("button", { name: "Remove entry" }).click();
    await expect(
      toast(page, "Removed 10.20.0.0/16 from the allowlist"),
    ).toBeVisible();
    expect(world.deletes).toEqual(["e1"]);
    await expect(list(page).getByText("10.20.0.0/16")).toHaveCount(0);
    await expect(list(page).getByText("registry.corp.example")).toBeVisible();
  });

  test("keeps the entry and says why when the server refuses", async ({
    page,
  }) => {
    const world = newAllowlistWorld({
      deleteFailure: { status: 500, code: "internal_error" },
    });
    await mockAllowlist(page, world);
    await open(page);
    await list(page)
      .getByRole("button", { name: "Actions for 10.20.0.0/16" })
      .click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByRole("button", { name: "Remove entry" }).click();
    await expect(
      dialog.getByText(/Couldn't remove 10\.20\.0\.0\/16\./),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(list(page).getByText("10.20.0.0/16")).toBeVisible();
  });
});

test.describe("permissions", () => {
  test("an auditor reads the list; adding and removing are unavailable with the reason", async ({
    page,
  }) => {
    const world = newAllowlistWorld();
    await mockAllowlist(page, world, { me: allowlistAuditorMe });
    await open(page);
    await expect(addButton(page)).toHaveAttribute("aria-disabled", "true");
    await addButton(page).focus();
    await expect(addButton(page)).toHaveAccessibleDescription(
      /Only an organization owner can change the allowlist/,
    );
    await list(page)
      .getByRole("button", { name: "Actions for 10.20.0.0/16" })
      .click();
    await expect(
      page.getByRole("menuitem", { name: "Remove" }),
    ).toHaveAttribute("aria-disabled", "true");
    await expectNoAxeViolations(page);
  });

  test("a person without network_allowlist:read does not get the section", async ({
    page,
  }) => {
    const world = newAllowlistWorld();
    await mockAllowlist(page, world, {
      me: {
        ...allowlistAuditorMe,
        permissions: [
          "org_settings:read",
          "entitlements:read",
          "organizations:read",
        ],
      },
    });
    await page.goto(BASE);
    await expect(
      page.getByRole("heading", { level: 2, name: "Operational limits" }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 2, name: "Network allowlist" }),
    ).toHaveCount(0);
    expect(world.lists).toBe(0);
  });
});
