import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Locator, type Page } from "@playwright/test";

import {
  formOf,
  mockRegistries,
  newWorld,
  noAccessMe,
  readOnlyMe,
  reg,
} from "./fixtures/registries";

const BASE = "/dashboard/registry/hosted";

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
  page.getByRole("table", { name: "Hosted registries", exact: true });
const names = (page: Page) =>
  page.getByRole("table", { name: "Previously published names", exact: true });
const rowFor = (page: Page, name: string) =>
  ledger(page)
    .getByRole("row")
    .filter({ has: page.getByRole("link", { name, exact: true }) });

test.describe("page", () => {
  test("is reached from the Registry menu and lists only the hosted registries", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto("/dashboard/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Hosted/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/registry\/hosted$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Hosted" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Hosted | Kurra");
    await expect(
      page.getByText(/in the storage bucket acme-kurra/),
    ).toBeVisible();
    // Header row plus the two active hosted registries.
    await expect(ledger(page).getByRole("row")).toHaveCount(3);
    const npm = rowFor(page, "Internal npm");
    await expect(npm).toContainText("/npm/internal");
    await expect(npm).toContainText("On");
    await expect(npm).toContainText("30 days");
    await expect(rowFor(page, "Corp apt")).toContainText("Off");
    await expect(rowFor(page, "Corp apt")).toContainText("90 days");
    await expect(
      npm.getByRole("button", { name: /Copy address of Internal npm/ }),
    ).toBeVisible();
  });

  test("search, filters and the open registry live in the URL and survive a reload", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(3);
    await page
      .getByRole("searchbox", { name: "Search hosted registries" })
      .fill("corp");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=corp/);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await page.reload();
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await page.goto(`${BASE}?state=removed`);
    await expect(rowFor(page, "Old wheels")).toContainText("27 days left");
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mockRegistries(page, newWorld());
      await page.goto(BASE);
      await expect(rowFor(page, "Internal npm")).toBeVisible();
      await expectNoAxeViolations(page);

      // The Create page.
      await page
        .getByRole("button", { name: "Create hosted registry" })
        .click();
      await expect(
        page.getByRole("heading", { level: 1, name: "Create hosted registry" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);

      // A registry's drawer (the non-modal inspector at this width), with snippets and reserved names.
      await page.goto(`${BASE}?registry=h-npm`);
      const drawer = page.getByRole("complementary", { name: "Internal npm" });
      await expect(drawer).toBeVisible();
      await expect(drawer.getByRole("tab", { name: "Publish" })).toBeVisible();
      await expectNoAxeViolations(page);

      // The Edit page.
      await page.goto(`${BASE}?edit=h-npm`);
      await expect(
        page.getByRole("heading", { level: 1, name: "Edit Internal npm" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);

      // The ever-hosted ledger.
      await page.goto(`${BASE}?tab=names`);
      await expect(names(page).getByRole("row")).toHaveCount(3);
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("create", () => {
  test("creates a hosted registry, with the slug rule said first, then shows its drawer", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Create hosted registry" }).click();
    await expect(page).toHaveURL(/new=npm/);
    const dialog = page.getByRole("dialog", { name: "Create hosted registry" });
    await expect(dialog).toContainText(
      "You can't change the slug, and Kurra never reuses it",
    );
    await dialog.getByLabel(/^Name/).fill("Web packages");
    await dialog.getByLabel(/^Slug/).fill("web");
    await dialog.getByRole("button", { name: "Create registry" }).click();
    await expect(
      page.getByText("Created hosted registry Web packages", { exact: true }),
    ).toBeVisible();
    await expect(page).toHaveURL(/registry=new-1/);
    expect(world.posts).toEqual([
      {
        path: "/api/v1/tenants/t1/registries",
        body: {
          ecosystem: "npm",
          kind: "hosted",
          slug: "web",
          display_name: "Web packages",
          retention_days: 30,
        },
      },
    ]);
    const drawer = page.getByRole("complementary", { name: "Web packages" });
    await expect(drawer).toBeVisible();
    await expect(drawer).toContainText(
      "Only names that are reserved in this registry can be published",
    );
  });

  test("a licence refusal from the server stays in the dialog", async ({
    page,
  }) => {
    const world = newWorld({
      postError: {
        status: 403,
        code: "quota_exceeded",
        message:
          "creating a hosted registry requires a license that includes hosted registries",
      },
    });
    await mockRegistries(page, world);
    await page.goto(`${BASE}?new=apt`);
    const dialog = page.getByRole("dialog", { name: "Create hosted registry" });
    await dialog.getByLabel(/^Slug/).fill("debs");
    await dialog.getByRole("button", { name: "Create registry" }).click();
    await expect(
      dialog.getByText(/Your plan doesn't include this/),
    ).toBeVisible();
    await expect(dialog.getByLabel(/^Slug/)).toHaveValue("debs");
  });
});

test.describe("a registry's drawer", () => {
  test("shows where to publish and install, per ecosystem, and where it is stored", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("link", { name: "Internal npm", exact: true }).click();
    await expect(page).toHaveURL(/registry=h-npm/);
    const drawer = page.getByRole("complementary", { name: "Internal npm" });
    await expect(drawer).toContainText("/npm/internal/");
    await expect(drawer).toContainText("acme-kurra/h-npm/");
    await drawer.getByRole("tab", { name: "Publish" }).click();
    await expect(drawer.getByText("npm publish")).toBeVisible();
    // The header X is the only close control: the footer carries actions only.
    await expect(drawer.getByRole("button", { name: "Close" })).toHaveCount(1);
    await drawer.getByRole("button", { name: "Close" }).click();
    await expect(page).not.toHaveURL(/registry=/);
  });

  test("closes on a press outside, not inside, and Escape returns focus to the row", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(BASE);
    const link = page.getByRole("link", { name: "Internal npm", exact: true });
    await link.click();
    await expect(page).toHaveURL(/registry=h-npm/);
    const drawer = page.getByRole("complementary", { name: "Internal npm" });
    await expect(drawer).toBeVisible();
    await drawer.getByRole("heading", { name: "Internal npm" }).click();
    await expect(drawer).toBeVisible();
    await page.getByRole("heading", { level: 1, name: "Hosted" }).click();
    await expect(drawer).toHaveCount(0);
    await expect(page).not.toHaveURL(/registry=/);
    await expect(link).toBeFocused();

    await link.click();
    await expect(drawer).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveCount(0);
    await expect(link).toBeFocused();
  });

  test("lists the signing keys, registers one, and revokes one after the name is typed", async ({
    page,
  }) => {
    const world = newWorld({
      signingKeys: [
        {
          id: "k1",
          tenant_id: "t1",
          registry_id: "h-npm",
          key_type: "openpgp",
          label: "release",
          public_key: "",
          fingerprint: "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
          key_id: "CF4EC4E63970F1E1",
          algorithm: "RSA",
          bits: 4096,
          created_at_key: "2026-03-01T10:00:00Z",
          expires_at_key: null,
          added_by: "u1",
          added_at: "2026-03-01T10:00:00Z",
          revoked_at: null,
        },
      ],
    });
    await mockRegistries(page, world);
    await page.goto(`${BASE}?registry=h-npm`);
    // The drawer only shows the registry: neither the keys nor the reserved names are in it.
    const drawer = page.getByRole("complementary", { name: "Internal npm" });
    await expect(drawer.getByText("Signing keys")).toHaveCount(0);
    await expect(drawer.getByText("Reserved names")).toHaveCount(0);
    await drawer.getByRole("button", { name: "Edit hosted registry" }).click();

    // Both are changed on the registry's Edit page, below its form.
    await expect(page).toHaveURL(/edit=h-npm/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Edit Internal npm" }),
    ).toBeVisible();
    await expect(
      page.getByRole("region", { name: "Reserved names" }),
    ).toBeVisible();
    const keys = page.getByRole("region", { name: "Signing keys" });
    await expect(keys).toBeVisible();
    const table = keys.getByRole("table", { name: "Registered signing keys" });
    await expect(table).toContainText("release");
    await expect(table).toContainText(
      "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
    );
    await table.scrollIntoViewIfNeeded();
    await page.screenshot({
      path: "test-results/signing-keys-page.png",
      fullPage: true,
    });

    // A button above the table, at its right, opens the dialog that registers a key.
    await keys.getByRole("button", { name: "Register key" }).click();
    const add = page.getByRole("dialog", { name: "Register a key" });
    await expect(add).toBeVisible();
    await add
      .getByLabel(/^Public key/)
      .fill(
        "-----BEGIN PGP PUBLIC KEY BLOCK-----\nx\n-----END PGP PUBLIC KEY BLOCK-----",
      );
    await page.screenshot({
      path: "test-results/signing-keys-dialog.png",
      fullPage: false,
    });
    await add.getByRole("button", { name: "Register key" }).click();
    await expect(add).toHaveCount(0);
    await expect(table.getByRole("row")).toHaveCount(3);
    expect(world.posts.at(-1)?.body).toMatchObject({ key_type: "openpgp" });

    await table.getByRole("button", { name: "Revoke release" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByRole("textbox").fill("release");
    await dialog.getByRole("button", { name: "Revoke key" }).click();
    await expect(
      table.getByRole("row").filter({ hasText: "release" }),
    ).toContainText("Revoked");
    expect(world.actions).toContain("POST revoke k1");
    await expectNoAxeViolations(page);
  });

  test("lists a key shared by two registries once and links each registry to its keys page", async ({
    page,
  }) => {
    const shared = {
      tenant_id: "t1",
      key_type: "openpgp",
      label: "release",
      public_key: "",
      fingerprint: "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
      key_id: "CF4EC4E63970F1E1",
      algorithm: "RSA",
      bits: 4096,
      created_at_key: "2026-03-01T10:00:00Z",
      expires_at_key: null,
      added_by: "u1",
      added_at: "2026-03-01T10:00:00Z",
      revoked_at: null,
    };
    await mockRegistries(
      page,
      newWorld({
        signingKeys: [
          { ...shared, id: "k1", registry_id: "h-npm" },
          { ...shared, id: "k2", registry_id: "deb" },
        ],
      }),
    );
    await page.goto("/dashboard/registry/signing-keys");
    await expect(
      page.getByRole("heading", { level: 1, name: "Signing keys" }),
    ).toBeVisible();
    const table = page.getByRole("table", { name: "Signing keys" });
    await expect(table.getByRole("row")).toHaveCount(2);
    await expect(table).toContainText("2 registries");
    await page.screenshot({
      path: "test-results/tenant-signing-keys.png",
      fullPage: true,
    });

    await table.getByRole("link", { name: "release" }).click();
    await expect(page).toHaveURL(/key=DAB19C6C/);
    const drawer = page.getByRole("complementary", { name: "release" });
    await expect(drawer).toBeVisible();
    await page.screenshot({
      path: "test-results/tenant-signing-keys-drawer.png",
      fullPage: false,
    });
    await expect(drawer.getByRole("link", { name: "Debian" })).toHaveAttribute(
      "href",
      /\/registry\/mirrors\?edit=deb&key=k2$/,
    );
    await expectNoAxeViolations(page);

    await drawer.getByRole("link", { name: "Internal npm" }).click();
    await expect(page).toHaveURL(/registry\/hosted\?edit=h-npm&key=k1/);
    const marked = page
      .getByRole("region", { name: "Signing keys" })
      .getByRole("table", { name: "Registered signing keys" });
    await expect(
      marked.getByRole("row").filter({ hasText: "release" }),
    ).toContainText("Linked");
  });

  for (const width of [1440, 1000, 390]) {
    test(`every drawer button lies inside the panel at ${width} wide`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await mockRegistries(page, newWorld());
      await page.goto(`${BASE}?registry=h-npm`);
      const drawer = page
        .getByRole("dialog", { name: "Internal npm" })
        .or(page.getByRole("complementary", { name: "Internal npm" }));
      await expect(drawer).toBeVisible();
      // Measure after the slide-in has finished.
      await drawer.evaluate((el) =>
        Promise.all(el.getAnimations().map((a) => a.finished)),
      );
      const panel = (await drawer.boundingBox())!;
      const buttons = drawer.getByRole("button");
      const count = await buttons.count();
      expect(count).toBeGreaterThan(2);
      for (let i = 0; i < count; i++) {
        const b = await buttons.nth(i).boundingBox();
        if (!b) continue;
        expect(b.x).toBeGreaterThanOrEqual(panel.x - 0.5);
        expect(b.x + b.width).toBeLessThanOrEqual(panel.x + panel.width + 0.5);
      }
    });
  }

  test("an ecosystem without a push protocol uploads through the admin API", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?registry=h-apt`);
    const drawer = page.getByRole("complementary", { name: "Corp apt" });
    await expect(drawer).toContainText("no client publish protocol");
    await drawer.getByRole("tab", { name: "Publish" }).click();
    await expect(
      drawer.getByText(/registries\/h-apt\/apt-packages/),
    ).toBeVisible();
  });

  test("reserves a name and removes the reservation", async ({ page }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?registry=h-npm`);
    const drawer = page.getByRole("complementary", { name: "Internal npm" });
    await expect(drawer).toContainText("nothing can be published");
    await drawer.getByLabel(/^Name or prefix/).fill("@acme");
    await drawer.getByRole("button", { name: "Reserve name" }).click();
    await expect(
      page.getByText("Reserved @acme", { exact: true }),
    ).toBeVisible();
    await expect(
      drawer.getByRole("list", { name: "Reserved names" }),
    ).toContainText("@acme");
    expect(world.posts).toEqual([
      {
        path: "/api/v1/tenants/t1/registries/h-npm/reservations",
        body: { pattern: "@acme" },
      },
    ]);
    await drawer
      .getByRole("button", { name: "Delete reserved name @acme" })
      .click();
    await expect(
      page.getByText("Deleted reserved name @acme", { exact: true }),
    ).toBeVisible();
  });
});

test.describe("edit", () => {
  test("turns strict mode off and changes the retention, sending only those", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?edit=h-npm`);
    const dialog = formOf(page, "Edit Internal npm");
    await dialog.getByRole("switch", { name: /Strict mode/ }).click();
    await dialog.getByLabel(/^Retention/).fill("7");
    await dialog.getByRole("button", { name: "Save changes" }).click();
    await expect(
      page.getByText("Saved Internal npm", { exact: true }),
    ).toBeVisible();
    expect(world.patches).toEqual([
      {
        path: "/api/v1/tenants/t1/registries/h-npm",
        body: { strict_mode: false, retention_days: 7 },
      },
    ]);
  });
});

test.describe("delivery mode", () => {
  const control = (form: Locator) =>
    form.getByRole("combobox", { name: /^Delivery mode/ });

  test("create: starts on inherit and sends no key; choosing Redirect sends settings.delivery_mode", async ({
    page,
  }) => {
    const world = newWorld({ tenantSettings: { delivery_mode: "redirect" } });
    await mockRegistries(page, world);
    await page.goto(`${BASE}?new=npm`);
    const form = formOf(page, "Create hosted registry");
    await expect(control(form)).toContainText(
      "Inherit from tenant (currently: Redirect to storage) (default)",
    );
    await expect(form).toContainText("recorded in the audit log");
    await form.getByLabel(/^Slug/).fill("web");
    await form.getByRole("button", { name: "Create registry" }).click();
    await expect(page).toHaveURL(/registry=new-1/);
    expect(world.posts[0]!.body).not.toHaveProperty("settings");

    await page.goto(`${BASE}?new=npm`);
    const again = formOf(page, "Create hosted registry");
    await again.getByLabel(/^Slug/).fill("web2");
    await control(again).click();
    await page
      .getByRole("option", { name: "Redirect to storage", exact: true })
      .click();
    await again.getByRole("button", { name: "Create registry" }).click();
    await expect(page).toHaveURL(/registry=new-1/);
    expect(world.posts[1]!.body).toMatchObject({
      settings: { delivery_mode: "redirect" },
    });
  });

  test("create: a proxy-only ecosystem has the control disabled, with the reason", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?new=apk`);
    const form = formOf(page, "Create hosted registry");
    await expect(control(form)).toBeDisabled();
    await expect(form).toContainText("apk registries always stream");
  });

  test("create: storage that can't presign closes Redirect and points at Object storage", async ({
    page,
  }) => {
    await mockRegistries(
      page,
      newWorld({ bucketInfo: { can_presign: false } }),
    );
    await page.goto(`${BASE}?new=npm`);
    const form = formOf(page, "Create hosted registry");
    await expect(
      form.getByRole("link", { name: "Open object storage" }),
    ).toHaveAttribute("href", "/dashboard/registry/storage");
    await control(form).click();
    await expect(
      page.getByRole("option", { name: "Redirect to storage", exact: true }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  test("edit: the PATCH carries the settings object, and leaving the key out means inherit", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?edit=h-npm`);
    const form = formOf(page, "Edit Internal npm");
    await control(form).click();
    await page
      .getByRole("option", { name: "Redirect to storage", exact: true })
      .click();
    await form.getByRole("button", { name: "Save changes" }).click();
    await expect(page).not.toHaveURL(/edit=/);
    expect(world.patches[0]!.body).toEqual({
      settings: { delivery_mode: "redirect" },
    });

    await page.goto(`${BASE}?edit=h-npm`);
    const second = formOf(page, "Edit Internal npm");
    await expect(control(second)).toContainText("Redirect to storage");
    await control(second).click();
    await page.getByRole("option", { name: /^Inherit from tenant/ }).click();
    await second.getByRole("button", { name: "Save changes" }).click();
    await expect(page).not.toHaveURL(/edit=/);
    expect(world.patches[1]!.body).toEqual({ settings: {} });
  });

  test("edit: the server's refusal is shown on the control", async ({
    page,
  }) => {
    const world = newWorld();
    world.registries.push(
      reg({
        id: "h-alp",
        kind: "hosted",
        ecosystem: "apk",
        slug: "alpine",
        display_name: "Alpine hosted",
        strict_mode: false,
        delivery_capability: { redirect: true },
      }),
    );
    await mockRegistries(page, world);
    await page.goto(`${BASE}?edit=h-alp`);
    const form = formOf(page, "Edit Alpine hosted");
    await control(form).click();
    await page
      .getByRole("option", { name: "Redirect to storage", exact: true })
      .click();
    await form.getByRole("button", { name: "Save changes" }).click();
    await expect(form).toContainText("can't be redirect");
    await expect(control(form)).toHaveAttribute("aria-invalid", "true");
  });

  test("the drawer shows the delivery mode and where it comes from", async ({
    page,
  }) => {
    const world = newWorld();
    world.registries.find((r) => r.id === "h-npm")!.settings = {
      delivery_mode: "redirect",
    };
    world.registries.find((r) => r.id === "h-npm")!.delivery = {
      mode: "redirect",
      source: "registry",
      effective: "redirect",
    };
    await mockRegistries(page, world);
    await page.goto(`${BASE}?registry=h-npm`);
    await expect(
      page.getByRole("complementary", { name: "Internal npm" }),
    ).toContainText("Redirect to storage (set on this registry)");
  });
});

test.describe("remove, restore and purge", () => {
  test("removing is soft and explains the retention window", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Actions for Corp apt" }).click();
    await page
      .getByRole("menuitem", { name: "Remove hosted registry" })
      .click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText("restore it for 90 days");
    await expect(dialog).toContainText("slug corp stays taken");
    await dialog.getByRole("textbox").fill("Corp apt");
    await dialog
      .getByRole("button", { name: "Remove hosted registry" })
      .click();
    await expect(
      page.getByText("Removed Corp apt. You can restore it for 90 days.", {
        exact: true,
      }),
    ).toBeVisible();
    expect(world.actions).toEqual(["DELETE registry h-apt"]);
  });

  test("a removed registry is restored, or purged after a typed confirmation", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?state=removed`);
    await page.getByRole("button", { name: "Actions for Old wheels" }).click();
    await page.getByRole("menuitem", { name: "Purge content" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText(
      "Its names stay on the previously published names",
    );
    await dialog.getByRole("textbox").fill("Old wheels");
    await dialog.getByRole("button", { name: "Purge content" }).click();
    await expect(
      page.getByText("Purged Old wheels", { exact: true }),
    ).toBeVisible();
    expect(world.actions).toEqual(["POST purge h-old"]);
  });
});

test.describe("ever-hosted names", () => {
  test("lists every name with where it was first published, on its own tab", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("tab", { name: "Previously published names" }).click();
    await expect(page).toHaveURL(/tab=names/);
    await expect(names(page).getByRole("row")).toHaveCount(3);
    await expect(names(page)).toContainText("@acme/ui");
    await expect(names(page)).toContainText("Internal npm");
    await expect(
      names(page).locator('[data-slot="timestamp"]').first(),
    ).toBeVisible();
    // The registries ledger is not on screen: one self-scrolling table, not two stacked headers.
    await expect(ledger(page)).toHaveCount(0);
    await expect(
      page.locator('[data-slot="table-scroll"][data-scroll="self"]'),
    ).toHaveCount(1);
  });

  test("releases a name after a typed confirmation, and asks again when versions may remain", async ({
    page,
  }) => {
    const world = newWorld({ releaseNeedsConfirm: true });
    await mockRegistries(page, world);
    await page.goto(`${BASE}?tab=names`);
    await page.getByRole("button", { name: "Actions for @acme/ui" }).click();
    await page.getByRole("menuitem", { name: "Release name" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText("dependency confusion");
    await expect(dialog).toContainText("records the release in the audit log");
    await dialog.getByRole("textbox").fill("@acme/ui");
    await dialog.getByRole("button", { name: "Release name" }).click();
    await expect(
      dialog.getByText("Versions may still be hosted"),
    ).toBeVisible();
    await dialog.getByRole("button", { name: "Release anyway" }).click();
    await expect(
      page.getByText("Released @acme/ui", { exact: true }),
    ).toBeVisible();
    expect(world.actions).toEqual(["DELETE ever-hosted npm:@acme/ui confirm"]);
    await expect(names(page).getByRole("row")).toHaveCount(2);
  });
});

test.describe("states", () => {
  test("an empty tenant explains what hosted registries are", async ({
    page,
  }) => {
    const world = newWorld();
    world.registries = world.registries.filter((r) => r.kind !== "hosted");
    await mockRegistries(page, world);
    await page.goto(BASE);
    await expect(page.getByText("No hosted registries yet")).toBeVisible();
    await expect(
      page.getByText(/a registry Kurra owns, not a cache of an upstream/),
    ).toBeVisible();
    await page
      .getByRole("button", { name: "Create hosted registry" })
      .first()
      .click();
    await expect(page).toHaveURL(/new=npm/);
  });

  test("no bucket is a warning with a way to fix it", async ({ page }) => {
    await mockRegistries(page, newWorld({ bucket: null }));
    await page.goto(BASE);
    await expect(
      page.getByText("No object storage is configured"),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Set up object storage" }),
    ).toHaveAttribute("href", "/dashboard/registry/storage");
  });

  test("no object storage tells someone who can't change it to ask an admin", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld({ bucket: null }), { me: readOnlyMe });
    await page.goto(BASE);
    await expect(
      page.getByText("No object storage is configured"),
    ).toBeVisible();
    await expect(
      page.getByText(/Ask a tenant admin to set it up/),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Set up object storage" }),
    ).toHaveCount(0);
  });

  test("a read-only person sees everything; Create is unavailable with the reason and the names tab too", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld(), { me: readOnlyMe });
    await page.goto(BASE);
    await expect(rowFor(page, "Internal npm")).toBeVisible();
    const create = page.getByRole("button", { name: "Create hosted registry" });
    await expect(create).toHaveAttribute("aria-disabled", "true");
    await create.hover();
    await expect(page.getByRole("tooltip")).toContainText(
      "Requires the registries:admin permission.",
    );
    await expect(
      page.getByRole("tab", { name: "Previously published names" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  test("without registries:read the page says so", async ({ page }) => {
    await mockRegistries(page, newWorld(), { me: noAccessMe });
    await page.goto(BASE);
    await expect(
      page.getByText("You can't view hosted registries"),
    ).toBeVisible();
  });

  test("a failing server shows an error with retry", async ({ page }) => {
    await mockRegistries(page, newWorld({ listStatus: 500 }));
    await page.goto(BASE);
    await expect(
      page.getByText(/Couldn't load hosted registries\./),
    ).toBeVisible({ timeout: 15_000 });
    await expect(page.getByRole("button", { name: "Try again" })).toBeVisible();
  });
});

const box = async (loc: Locator) => {
  const b = await loc.boundingBox();
  if (!b) throw new Error("not visible");
  return b;
};

test.describe("layout", () => {
  test("the ledger header stays at the top of its own region while the table scrolls", async ({
    page,
  }) => {
    const world = newWorld();
    for (let i = 0; i < 80; i++)
      world.registries.push(
        reg({
          id: `bulk-${i}`,
          kind: "hosted",
          slug: `bulk-${i}`,
          display_name: `bulk-${String(i).padStart(2, "0")}`,
          strict_mode: true,
        }),
      );
    await mockRegistries(page, world);
    await page.goto(BASE);
    await expect(rowFor(page, "Internal npm")).toBeVisible();
    const scroller = page
      .locator('[data-slot="table-scroll"][data-scroll="self"]')
      .first();
    const header = ledger(page).locator("thead");
    const check = async () => {
      const s = await box(scroller);
      const h = await box(header);
      expect(Math.abs(h.y - s.y)).toBeLessThanOrEqual(1);
      const covered = await header.evaluate((el) => {
        const r = el.getBoundingClientRect();
        const hit = document.elementFromPoint(
          r.x + r.width / 2,
          r.y + r.height / 2,
        );
        return !!hit && el.contains(hit);
      });
      expect(covered).toBe(true);
    };
    await check();
    await scroller.evaluate((el) => {
      el.scrollTop = 600;
    });
    await page.waitForTimeout(200);
    await check();
  });
});
