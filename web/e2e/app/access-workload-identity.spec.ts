import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  anchoredPopup,
  openAnchoredAndExpect,
} from "./fixtures/anchored-popup";
import {
  mockWorkloadIdentity,
  newWiWorld,
  wiReaderMe,
} from "./fixtures/workload-identity";

const BASE = "/dashboard/access/workload-identity";
const ORG_SETTINGS = "/dashboard/organization/settings";
const P1 = "11111111-aaaa-4aaa-8aaa-111111111111";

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
  page.getByRole("table", { name: "Trust policies" });
const pageRoot = (page: Page) =>
  page.locator('[data-slot="workload-identity"]');
const addButton = (page: Page) =>
  pageRoot(page).getByRole("button", { name: "Add policy" }).first();
const toast = (page: Page, text: string) =>
  page.locator('[data-slot="toast-message"]').filter({ hasText: text });

async function openLedger(page: Page) {
  await page.goto(BASE);
  await expect(ledger(page).getByText("my-org/api")).toBeVisible();
}

test.describe("page", () => {
  test("is under Access and shows the tenant's ledger with names and plain words", async ({
    page,
  }) => {
    await mockWorkloadIdentity(page, newWiWorld());
    await openLedger(page);
    await expect(
      page.getByRole("heading", { level: 1, name: "Workload identity" }),
    ).toBeVisible();
    await expect(
      pageRoot(page).getByText(/policies of the platform-team tenant/),
    ).toBeVisible();
    const table = ledger(page);
    await expect(table.getByText("Only refs/heads/main")).toBeVisible();
    await expect(table.getByText("Environment production")).toBeVisible();
    await expect(table.getByText("Any branch or tag")).toBeVisible();
    await expect(table.getByText("release").first()).toBeVisible();
    await expect(table.getByText("1 registry")).toBeVisible();
    await expect(
      pageRoot(page).getByText(/Tokens issued to CI jobs last 15 minutes\./),
    ).toBeVisible();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations (${mode})`, async ({ page }) => {
      await theme(page, mode);
      await mockWorkloadIdentity(page, newWiWorld());
      await openLedger(page);
      await expectNoAxeViolations(page);
    });
  }

  test("has no axe violations in the inspector (dark)", async ({ page }) => {
    await theme(page, "dark");
    await mockWorkloadIdentity(page, newWiWorld());
    await page.goto(`${BASE}?wiPolicy=${P1}`);
    const drawer = page.getByRole("complementary", { name: "my-org/api" });
    await expect(drawer.getByText("https://kurra.example")).toBeVisible();
    await expectNoAxeViolations(page);
  });

  test("holds at a narrow width: no horizontal scroll, and the form is reachable", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 480, height: 900 });
    await mockWorkloadIdentity(page, newWiWorld());
    await openLedger(page);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
    await expectNoAxeViolations(page);
    await addButton(page).click();
    const form = page.getByRole("dialog");
    await expect(
      form.getByRole("combobox", { name: /CI provider/ }),
    ).toBeVisible();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
  });
});

test.describe("inspector", () => {
  test("opens from a row, keeps its place in the address and closes", async ({
    page,
  }) => {
    await mockWorkloadIdentity(page, newWiWorld());
    await openLedger(page);
    await ledger(page).getByRole("link", { name: "my-org/api" }).click();
    await expect(page).toHaveURL(new RegExp(`wiPolicy=${P1}`));
    const drawer = page.getByRole("complementary", { name: "my-org/api" });
    await expect(drawer.getByText("Use it from CI")).toBeVisible();
    await expect(
      drawer.getByText("repo:my-org/my-repo:ref:refs/heads/main"),
    ).toBeVisible();
    // The header X is the only close control: the footer carries actions only.
    await drawer.getByRole("button", { name: "Close" }).click();
    await expect(page).not.toHaveURL(/wiPolicy/);
    await expect(drawer).toHaveCount(0);
  });

  test("tests the policy with sample job details", async ({ page }) => {
    const world = newWiWorld();
    await mockWorkloadIdentity(page, world);
    await page.goto(`${BASE}?wiPolicy=${P1}`);
    const drawer = page.getByRole("complementary", { name: "my-org/api" });
    await drawer.getByRole("button", { name: "Test", exact: true }).click();
    await expect(drawer.getByText(/This policy would be used/)).toBeVisible();
    expect(world.tested).toEqual([
      {
        provider: "github_actions",
        repository: "my-org/api",
        ref: "refs/heads/main",
        environment: "production",
        policy_id: P1,
      },
    ]);
  });
});

test.describe("popups inside the drawer", () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test("the Registries multi-select stays anchored under its field, selects and closes on Escape", async ({
    page,
  }) => {
    await mockWorkloadIdentity(page, newWiWorld());
    await openLedger(page);
    await addButton(page).click();
    const form = page.getByRole("dialog");
    await form.getByRole("radio", { name: /Only chosen registries/ }).check();
    const trigger = form.getByRole("combobox", { name: /Registries/ });
    await openAnchoredAndExpect(page, trigger, form);
    const option = page.getByRole("option", { name: /npm-public/ });
    await option.click();
    await expect(option).toHaveAttribute("aria-selected", "true");
    await page.keyboard.press("Escape");
    await expect(anchoredPopup(page)).toHaveCount(0);
    await expect(form).toBeVisible();
  });

  test("the CI provider select stays anchored", async ({ page }) => {
    await mockWorkloadIdentity(page, newWiWorld());
    await openLedger(page);
    await addButton(page).click();
    const form = page.getByRole("dialog");
    const trigger = form.getByRole("combobox", { name: /CI provider/ });
    await openAnchoredAndExpect(page, trigger, form);
    await page.keyboard.press("Escape");
    await expect(anchoredPopup(page)).toHaveCount(0);
    await expect(form).toBeVisible();
  });
});

test.describe("add", () => {
  test("adds a GitHub Actions policy and opens it", async ({ page }) => {
    const world = newWiWorld();
    await mockWorkloadIdentity(page, world);
    await openLedger(page);
    await addButton(page).click();
    const form = page.getByRole("dialog");
    await expect(form.getByRole("textbox", { name: "Tenant" })).toHaveValue(
      "platform-team",
    );
    await form.getByRole("combobox", { name: /CI provider/ }).click();
    await page.getByRole("option", { name: "GitHub Actions" }).click();
    await form
      .getByRole("textbox", { name: /^Repository(?! id)/ })
      .fill("my-org/web");
    await form.getByRole("textbox", { name: /^Ref/ }).fill("refs/heads/main");
    await form.getByRole("combobox", { name: /Service principal/ }).click();
    await page.getByRole("option", { name: "release (publisher)" }).click();
    await expect(
      form.getByRole("checkbox", { name: /npm:pull/ }),
    ).toBeChecked();
    await form.getByRole("button", { name: "Add policy" }).click();
    await expect(
      toast(page, "Trust policy for my-org/web added"),
    ).toBeVisible();
    expect(world.created).toEqual([
      {
        provider: "github_actions",
        repository: "my-org/web",
        ref: "refs/heads/main",
        environment: "",
        service_principal_id: "sp1",
        permissions: ["npm:pull", "oci:pull"],
        registry_scope: "all",
        registry_ids: [],
      },
    ]);
    await expect(page).toHaveURL(/wiPolicy=33333333/);
    await expect(
      ledger(page).getByRole("link", { name: "my-org/web" }),
    ).toBeVisible();
  });

  test("says what is wrong before sending", async ({ page }) => {
    const world = newWiWorld();
    await mockWorkloadIdentity(page, world);
    await openLedger(page);
    await addButton(page).click();
    const form = page.getByRole("dialog");
    await form.getByRole("combobox", { name: /CI provider/ }).click();
    await page.getByRole("option", { name: "GitHub Actions" }).click();
    await form.getByRole("textbox", { name: /^Repository(?! id)/ }).fill("*/*");
    await form.getByRole("button", { name: "Add policy" }).click();
    await expect(
      form.getByText(/would trust every job of the provider/).first(),
    ).toBeVisible();
    expect(world.created).toEqual([]);
    // The form with its errors is accessible too.
    await expectNoAxeViolations(page);
  });
});

test.describe("edit and delete", () => {
  test("edits a policy and sends only what changed", async ({ page }) => {
    const world = newWiWorld();
    await mockWorkloadIdentity(page, world);
    await page.goto(`${BASE}?wiEdit=${P1}`);
    const form = page.getByRole("dialog");
    await expect(
      form.getByRole("textbox", { name: /^Repository(?! id)/ }),
    ).toHaveValue("my-org/api");
    await expect(
      form.getByRole("combobox", { name: /CI provider/ }),
    ).toBeDisabled();
    await form
      .getByRole("textbox", { name: /^Ref/ })
      .fill("refs/heads/release");
    await form.getByRole("button", { name: "Save policy" }).click();
    await expect(
      toast(page, "Trust policy for my-org/api saved"),
    ).toBeVisible();
    expect(world.patched).toEqual([{ ref: "refs/heads/release" }]);
  });

  test("deletes a policy after the repository is typed, and says what happens", async ({
    page,
  }) => {
    const world = newWiWorld();
    await mockWorkloadIdentity(page, world);
    await page.goto(`${BASE}?wiDelete=${P1}`);
    const dialog = page.getByRole("alertdialog");
    await expect(dialog.getByText(/stop getting Kurra tokens/)).toBeVisible();
    await expect(
      dialog.getByRole("button", { name: "Delete policy" }),
    ).toHaveAttribute("aria-disabled", "true");
    await dialog.getByRole("textbox").fill("my-org/api");
    await dialog.getByRole("button", { name: "Delete policy" }).click();
    await expect(
      toast(page, "Trust policy for my-org/api deleted"),
    ).toBeVisible();
    expect(world.deleted).toEqual([P1]);
    await expect(page).not.toHaveURL(/wiDelete/);
    await expect(ledger(page).getByText("my-org/api")).toHaveCount(0);
  });
});

test.describe("states", () => {
  test("explains an empty list and offers Add", async ({ page }) => {
    await mockWorkloadIdentity(page, newWiWorld({ policies: [] }));
    await page.goto(BASE);
    await expect(page.getByText("No trust policies yet")).toBeVisible();
    await expect(
      page.getByText(/Nothing secret is stored in CI/),
    ).toBeVisible();
    await expectNoAxeViolations(page);
  });

  test("is read only for a reader of the tenant", async ({ page }) => {
    await mockWorkloadIdentity(page, newWiWorld(), { me: wiReaderMe });
    await openLedger(page);
    await expect(addButton(page)).toHaveAttribute("aria-disabled", "true");
  });

  test("is locked without the workload identity plan", async ({ page }) => {
    await mockWorkloadIdentity(
      page,
      newWiWorld({
        listStatus: 403,
        listMessage: "workload identity is not licensed for this organization",
      }),
      { plan: false },
    );
    await page.goto(BASE);
    await expect(
      pageRoot(page).getByText("Workload identity isn't in your plan"),
    ).toBeVisible();
    await expect(
      page.getByRole("table", { name: "Trust policies" }),
    ).toHaveCount(0);
    await expectNoAxeViolations(page);
  });

  test("shows the forbidden state when the server refuses", async ({
    page,
  }) => {
    await mockWorkloadIdentity(page, newWiWorld({ listStatus: 403 }));
    await page.goto(BASE);
    await expect(page.getByText("You can't see trust policies")).toBeVisible();
  });
});

test("the organization settings have no workload identity section", async ({
  page,
}) => {
  await mockWorkloadIdentity(page, newWiWorld());
  await page.goto(ORG_SETTINGS);
  const sections = page.getByRole("navigation", { name: "On this page" });
  await expect(
    sections.getByRole("link", { name: "General" }),
  ).toBeVisible();
  await expect(
    sections.getByRole("link", { name: /Workload identity/ }),
  ).toHaveCount(0);
  await expect(page.getByRole("table", { name: "Trust policies" })).toHaveCount(
    0,
  );
});
