import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Locator, type Page } from "@playwright/test";

import {
  anchoredPopup,
  openAnchoredAndExpect,
} from "./fixtures/anchored-popup";
import {
  formOf,
  mockRegistries,
  newWorld,
  noAccessMe,
  readOnlyMe,
  reg,
} from "./fixtures/registries";

const BASE = "/dashboard/registry/mirrors";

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
  page.getByRole("table", { name: "Mirrors", exact: true });
const rowFor = (page: Page, name: string) =>
  ledger(page)
    .getByRole("row")
    .filter({ has: page.getByRole("link", { name, exact: true }) });

test.describe("page", () => {
  test("is reached from the Registry menu and lists the active mirrors of every ecosystem", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto("/dashboard/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Mirrors/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/registry\/mirrors$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Mirrors" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Mirrors | Kurra");
    // Header row plus the three active mirrors: not the hosted ones, not the removed one.
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    const hub = rowFor(page, "Docker Hub");
    await expect(hub).toContainText("hub.registry.acme.test");
    await expect(hub).toContainText("registry-1.docker.io");
    await expect(hub).toContainText("hub-login (Basic, ci-bot)");
    await expect(rowFor(page, "Debian")).toContainText("/apt/debian/");
    await expect(rowFor(page, "npm")).toContainText("Default");
  });

  test("search and the ecosystem filter live in the URL and survive a reload", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    await page
      .getByRole("searchbox", { name: "Search mirrors" })
      .fill("debian");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=debian/);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await page.reload();
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await expect(
      page.getByRole("searchbox", { name: "Search mirrors" }),
    ).toHaveValue("debian");
  });

  test("the Show filter reveals removed mirrors, with the time left to restore them", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?state=removed`);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await expect(rowFor(page, "Old index")).toContainText("28 days left");
  });

  test("sorting writes the URL and orders the rows", async ({ page }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?sort=name&dir=desc`);
    await expect(ledger(page).getByRole("row").nth(1)).toContainText("npm");
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mockRegistries(page, newWorld());
      await page.goto(BASE);
      await expect(rowFor(page, "Docker Hub")).toBeVisible();
      await expectNoAxeViolations(page);

      // The Add form: six controls, so a page in place of the list.
      await page.getByRole("button", { name: "Add mirror" }).click();
      await expect(
        page.getByRole("heading", { level: 1, name: "Add mirror" }),
      ).toBeVisible();
      await expect(formOf(page, "Add mirror")).toBeVisible();
      await expectNoAxeViolations(page);

      // A mirror's drawer (the non-modal inspector at this width), with its allowlist.
      await page.goto(`${BASE}?mirror=deb`);
      await expect(
        page.getByRole("complementary", { name: "Debian" }),
      ).toBeVisible();
      await expect(page.getByText("10.0.0.0/8", { exact: true })).toBeVisible();
      await expectNoAxeViolations(page);

      // The Edit form.
      await page.goto(`${BASE}?edit=hub`);
      await expect(
        page.getByRole("heading", { level: 1, name: "Edit Docker Hub" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("a mirror's drawer", () => {
  test("opens from the name, has its own URL, and closes back to the list", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("link", { name: "Docker Hub", exact: true }).click();
    await expect(page).toHaveURL(/mirror=hub/);
    const drawer = page.getByRole("complementary", { name: "Docker Hub" });
    await expect(drawer).toContainText("https://hub.registry.acme.test");
    await expect(drawer).toContainText("hub-login (Basic, ci-bot)");
    await expect(drawer).toContainText("Restorable for 30 days after removal");
    await expect(
      drawer.locator('[data-slot="timestamp"]').first(),
    ).toBeVisible();
    await expect(drawer.getByText(/docker login hub\.registry/)).toBeVisible();
    // The header X is the only close control: the footer carries actions only.
    await expect(drawer.getByRole("button", { name: "Close" })).toHaveCount(1);
    await drawer.getByRole("button", { name: "Close" }).click();
    await expect(page).not.toHaveURL(/mirror=/);
    await expect(drawer).toHaveCount(0);
  });

  test("closes on a press outside, not inside, and Escape returns focus to the row", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(BASE);
    const link = page.getByRole("link", { name: "Docker Hub", exact: true });
    await link.click();
    await expect(page).toHaveURL(/mirror=hub/);
    const drawer = page.getByRole("complementary", { name: "Docker Hub" });
    await expect(drawer).toBeVisible();
    // Inside: not a dismissal.
    await drawer.getByRole("heading", { name: "Docker Hub" }).click();
    await expect(drawer).toBeVisible();
    // Outside, on the page behind.
    await page.getByRole("heading", { level: 1, name: "Mirrors" }).click();
    await expect(drawer).toHaveCount(0);
    await expect(page).not.toHaveURL(/mirror=/);
    await expect(link).toBeFocused();

    await link.click();
    await expect(drawer).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveCount(0);
    await expect(page).not.toHaveURL(/mirror=/);
    await expect(link).toBeFocused();
  });

  test("a press on another row's link switches the panel; Edit opens the form page in place of the list", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("link", { name: "Docker Hub", exact: true }).click();
    const hub = page.getByRole("complementary", { name: "Docker Hub" });
    await expect(hub).toBeVisible();
    await hub.getByRole("button", { name: "Edit mirror" }).click();
    await expect(page).toHaveURL(/edit=hub/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Edit Docker Hub" }),
    ).toBeVisible();
    await expect(hub).toHaveCount(0);
    await formOf(page, "Edit Docker Hub")
      .getByRole("button", { name: "Cancel" })
      .click();
    await expect(page).not.toHaveURL(/edit=/);
    await expect(ledger(page)).toBeVisible();

    await page.getByRole("link", { name: "Docker Hub", exact: true }).click();
    await expect(hub).toBeVisible();
    await page.getByRole("link", { name: "Debian", exact: true }).click();
    await expect(page).toHaveURL(/mirror=deb/);
    await expect(
      page.getByRole("complementary", { name: "Debian" }),
    ).toBeVisible();
    await expect(hub).toHaveCount(0);
  });

  for (const width of [1440, 1000, 390]) {
    test(`every drawer button lies inside the panel at ${width} wide`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await mockRegistries(page, newWorld());
      await page.goto(`${BASE}?mirror=hub`);
      const drawer = page
        .getByRole("dialog", { name: "Docker Hub" })
        .or(page.getByRole("complementary", { name: "Docker Hub" }));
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

  test("a link to a mirror that does not exist says so", async ({ page }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?mirror=nope`);
    await expect(page.getByText("Couldn't find that mirror")).toBeVisible();
  });

  test("the drawer lists the client IP ranges and the Edit page adds and removes one", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?mirror=deb`);
    const drawer = page.getByRole("complementary", { name: "Debian" });
    await expect(
      drawer.getByRole("list", { name: "Client IP ranges" }),
    ).toContainText("10.0.0.0/8");
    await expect(drawer.getByLabel(/^CIDR range/)).toHaveCount(0);
    await page.goto(`${BASE}?edit=deb`);
    const section = page.getByRole("region", { name: "Client IP ranges" });
    await expect(
      section.getByRole("list", { name: "Client IP ranges" }),
    ).toContainText("10.0.0.0/8");
    await section.getByRole("button", { name: "Add range" }).click();
    const dialog = page.getByRole("dialog", { name: "Add a client IP range" });
    await dialog.getByLabel(/^CIDR range/).fill("192.168.0.0/16");
    await dialog.getByRole("button", { name: "Add range" }).click();
    await expect(
      page.getByText("Added 192.168.0.0/16", { exact: true }),
    ).toBeVisible();
    expect(world.posts).toEqual([
      {
        path: "/api/v1/tenants/t1/registries/deb/access/allowlist",
        body: { cidr: "192.168.0.0/16" },
      },
    ]);
    await section.getByRole("button", { name: "Remove 10.0.0.0/8" }).click();
    await expect(
      page.getByText("Removed 10.0.0.0/8", { exact: true }),
    ).toBeVisible();
    expect(world.actions).toContain("DELETE allowlist 10.0.0.0/8");
  });
});

test.describe("add", () => {
  test("adds an npm mirror on the unified endpoint, then shows its drawer", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Add mirror" }).click();
    await expect(page).toHaveURL(/new=npm/);
    const dialog = formOf(page, "Add mirror");
    await dialog.getByLabel(/^Name/).fill("Corp npm");
    await dialog.getByLabel(/^Slug/).fill("corp-npm");
    await expect(dialog.getByText(/\/npm\/corp-npm\//)).toBeVisible();
    await dialog.getByLabel(/^Upstream URL/).fill("https://npm.corp.example");
    await dialog.getByRole("button", { name: "Add mirror" }).click();
    await expect(
      page.getByText("Added mirror Corp npm", { exact: true }),
    ).toBeVisible();
    await expect(page).toHaveURL(/mirror=new-1/);
    expect(world.posts).toEqual([
      {
        path: "/api/v1/tenants/t1/registries",
        body: {
          ecosystem: "npm",
          kind: "mirror",
          slug: "corp-npm",
          display_name: "Corp npm",
          upstream_url: "https://npm.corp.example",
        },
      },
    ]);
    await expect(
      page.getByRole("complementary", { name: "Corp npm" }),
    ).toBeVisible();
  });

  test("the ecosystem choice decides the address: Docker is served on its own host", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?new=docker`);
    const dialog = formOf(page, "Add mirror");
    // A host-addressed ecosystem asks for the platform hostname in place of the slug.
    await dialog.getByLabel(/^Platform hostname/).fill("quay");
    await expect(
      dialog.getByText(/https:\/\/quay\.<base domain>/),
    ).toBeVisible();
  });

  test("a server refusal of a private address shows on the field and keeps the form", async ({
    page,
  }) => {
    const world = newWorld({
      postError: {
        status: 422,
        code: "validation_error",
        message: "upstream_url must be a public, resolvable host",
        details: [
          {
            field: "upstream_url",
            message:
              "must be a public, resolvable host: not loopback, link-local, or a private address",
          },
        ],
      },
    });
    await mockRegistries(page, world);
    await page.goto(`${BASE}?new=npm`);
    const dialog = formOf(page, "Add mirror");
    await dialog.getByLabel(/^Slug/).fill("internal");
    await dialog.getByLabel(/^Upstream URL/).fill("http://10.0.0.5:4873");
    await dialog.getByRole("button", { name: "Add mirror" }).click();
    await expect(
      dialog.getByText(/can only reach public addresses/),
    ).toBeVisible();
    await expect(dialog.getByLabel(/^Upstream URL/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    await expect(dialog.getByLabel(/^Slug/)).toHaveValue("internal");
  });

  test("a bad slug is refused on the field before anything is sent", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?new=npm`);
    const dialog = formOf(page, "Add mirror");
    await dialog.getByLabel(/^Slug/).fill("Bad Slug");
    await dialog.getByLabel(/^Upstream URL/).fill("https://npm.example");
    await dialog.getByRole("button", { name: "Add mirror" }).click();
    await expect(
      dialog.getByText(/lowercase letters, digits and hyphens/).first(),
    ).toBeVisible();
    expect(world.posts).toHaveLength(0);
  });
});

test.describe("edit", () => {
  test("changes only the fields that changed", async ({ page }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Actions for Debian" }).click();
    await page.getByRole("menuitem", { name: "Edit mirror" }).click();
    await expect(page).toHaveURL(/edit=deb/);
    const dialog = formOf(page, "Edit Debian");
    await expect(
      dialog.getByRole("button", { name: "Save changes" }),
    ).toHaveAttribute("aria-disabled", "true");
    await dialog.getByLabel(/^Name/).fill("Debian stable");
    await dialog.getByRole("button", { name: "Save changes" }).click();
    await expect(
      page.getByText("Saved Debian stable", { exact: true }),
    ).toBeVisible();
    expect(world.patches).toEqual([
      {
        path: "/api/v1/tenants/t1/registries/deb",
        body: { display_name: "Debian stable" },
      },
    ]);
    await expect(page).not.toHaveURL(/edit=/);
  });
});

test.describe("popups inside the form", () => {
  test("the Delivery mode select stays anchored and Escape closes only the popup", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?new=npm`);
    const form = formOf(page, "Add mirror");
    await openAnchoredAndExpect(
      page,
      form.getByRole("combobox", { name: /^Delivery mode/ }),
      form,
    );
    await page.keyboard.press("Escape");
    await expect(anchoredPopup(page)).toHaveCount(0);
    await expect(form).toBeVisible();
  });
});

test.describe("delivery mode", () => {
  const control = (form: Locator) =>
    form.getByRole("combobox", { name: /^Delivery mode/ });

  test("add: starts on inherit, names the tenant's mode, and sends no key for it", async ({
    page,
  }) => {
    const world = newWorld({ tenantSettings: { delivery_mode: "redirect" } });
    await mockRegistries(page, world);
    await page.goto(`${BASE}?new=npm`);
    const form = formOf(page, "Add mirror");
    await expect(control(form)).toContainText(
      "Inherit from tenant (currently: Redirect to storage) (default)",
    );
    await expect(form).toContainText("via the public endpoint");
    await form.getByLabel(/^Slug/).fill("corp-npm");
    await form.getByLabel(/^Upstream URL/).fill("https://npm.corp.example");
    await form.getByRole("button", { name: "Add mirror" }).click();
    await expect(page).toHaveURL(/mirror=new-1/);
    expect(world.posts).toHaveLength(1);
    expect(world.posts[0]!.body).not.toHaveProperty("settings");
  });

  test("add: choosing Redirect to storage sends settings.delivery_mode", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?new=npm`);
    const form = formOf(page, "Add mirror");
    await form.getByLabel(/^Slug/).fill("corp-npm");
    await form.getByLabel(/^Upstream URL/).fill("https://npm.corp.example");
    await control(form).click();
    await page
      .getByRole("option", { name: "Redirect to storage", exact: true })
      .click();
    await form.getByRole("button", { name: "Add mirror" }).click();
    await expect(page).toHaveURL(/mirror=new-1/);
    expect(world.posts[0]!.body).toMatchObject({
      settings: { delivery_mode: "redirect" },
    });
    await expect(
      page.getByRole("complementary", { name: "corp-npm" }),
    ).toContainText("Redirect to storage (set on this registry)");
  });

  test("add: a proxy-only ecosystem has the control disabled, with the reason", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?new=apk`);
    const form = formOf(page, "Add mirror");
    await expect(control(form)).toBeDisabled();
    await expect(form).toContainText(
      "This registry always streams through Kurra.",
    );
    await expect(form).toContainText("apk registries always stream");
  });

  test("add: classic Helm only proxies; choosing OCI Helm opens the control", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?new=helm`);
    const form = formOf(page, "Add mirror");
    await expect(control(form)).toBeDisabled();
    await form.getByRole("combobox", { name: /^Ecosystem/ }).click();
    await page.getByRole("option", { name: "Helm (OCI images)" }).click();
    await expect(control(form)).toBeEnabled();
  });

  test("add: storage that can't presign closes Redirect and points at Object storage", async ({
    page,
  }) => {
    await mockRegistries(
      page,
      newWorld({ bucketInfo: { can_presign: false } }),
    );
    await page.goto(`${BASE}?new=npm`);
    const form = formOf(page, "Add mirror");
    await expect(form).toContainText("bucket has no public endpoint");
    await expect(
      form.getByRole("link", { name: "Open object storage" }),
    ).toHaveAttribute("href", "/dashboard/registry/storage");
    await control(form).click();
    await expect(
      page.getByRole("option", { name: "Redirect to storage", exact: true }),
    ).toHaveAttribute("aria-disabled", "true");
    await expect(
      page.getByRole("option", { name: "Proxy through Kurra", exact: true }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  test("add: an ecosystem's delivery warning shows under the control", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(`${BASE}?new=nuget`);
    await expect(formOf(page, "Add mirror")).toContainText(
      "their integrity rests on trusting the bucket",
    );
  });

  test("edit: changing the mode sends the settings object, and the drawer shows it", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?edit=npmjs`);
    const form = formOf(page, "Edit npm");
    await expect(control(form)).toContainText("Inherit from tenant");
    await control(form).click();
    await page
      .getByRole("option", { name: "Redirect to storage", exact: true })
      .click();
    await form.getByRole("button", { name: "Save changes" }).click();
    await expect(page).not.toHaveURL(/edit=/);
    expect(world.patches).toEqual([
      {
        path: "/api/v1/tenants/t1/registries/npmjs",
        body: { settings: { delivery_mode: "redirect" } },
      },
    ]);
    await page.goto(`${BASE}?mirror=npmjs`);
    await expect(
      page.getByRole("complementary", { name: "npm" }),
    ).toContainText("Redirect to storage (set on this registry)");
  });

  test("edit: going back to inherit removes the key", async ({ page }) => {
    const world = newWorld();
    world.registries.find((r) => r.id === "npmjs")!.settings = {
      delivery_mode: "redirect",
      keep: "me",
    };
    await mockRegistries(page, world);
    await page.goto(`${BASE}?edit=npmjs`);
    const form = formOf(page, "Edit npm");
    await expect(control(form)).toContainText("Redirect to storage");
    await control(form).click();
    await page.getByRole("option", { name: /^Inherit from tenant/ }).click();
    await form.getByRole("button", { name: "Save changes" }).click();
    await expect(page).not.toHaveURL(/edit=/);
    // keep is not a setting of an npm mirror, so the save leaves it out.
    expect(world.patches[0]!.body).toEqual({ settings: {} });
  });

  test("edit: the server's refusal is shown on the control and keeps the form", async ({
    page,
  }) => {
    const world = newWorld();
    // The registry says redirect is possible; the server knows better and refuses.
    world.registries.push(
      reg({
        id: "alp",
        ecosystem: "apk",
        slug: "alpine",
        display_name: "Alpine",
        upstream_url: "https://dl-cdn.alpinelinux.org/alpine",
        delivery_capability: { redirect: true },
      }),
    );
    await mockRegistries(page, world);
    await page.goto(`${BASE}?edit=alp`);
    const form = formOf(page, "Edit Alpine");
    await control(form).click();
    await page
      .getByRole("option", { name: "Redirect to storage", exact: true })
      .click();
    await form.getByRole("button", { name: "Save changes" }).click();
    await expect(form).toContainText("can't be redirect");
    await expect(control(form)).toHaveAttribute("aria-invalid", "true");
    await expect(page).toHaveURL(/edit=alp/);
  });

  test("a registry whose redirect falls back to proxy says why in its drawer", async ({
    page,
  }) => {
    const world = newWorld();
    world.registries.find((r) => r.id === "npmjs")!.delivery = {
      mode: "redirect",
      source: "registry",
      effective: "proxy",
      reason: "The tenant's storage can't create presigned URLs.",
    };
    await mockRegistries(page, world);
    await page.goto(`${BASE}?mirror=npmjs`);
    const drawer = page.getByRole("complementary", { name: "npm" });
    await expect(drawer).toContainText("Downloads stream through Kurra now.");
    await expect(drawer).toContainText("can't create presigned URLs");
  });
});

test.describe("no object storage", () => {
  test("warns that nothing can be fetched, with a link to Object storage for someone who can set it up", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld({ bucket: null }));
    await page.goto(BASE);
    await expect(
      page.getByText("No object storage is configured"),
    ).toBeVisible();
    await expect(
      page.getByText(/Nothing can be fetched or published/),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Set up object storage" }),
    ).toHaveAttribute("href", "/dashboard/registry/storage");
  });

  test("tells everyone else to ask an admin, without a link", async ({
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
});

test.describe("remove, restore and purge", () => {
  test("removing is soft: asks for the name, states the restore window, and removes", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Actions for Docker Hub" }).click();
    await page.getByRole("menuitem", { name: "Remove mirror" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText("restore it for 30 days");
    await expect(dialog).toContainText("slug hub stays taken");
    await expect(dialog).not.toContainText("Name matches");
    const confirm = dialog.getByRole("button", { name: "Remove mirror" });
    await expect(confirm).toHaveAttribute("aria-disabled", "true");
    await dialog.getByRole("textbox").fill("Docker Hub");
    await expect(confirm).not.toHaveAttribute("aria-disabled", "true");
    await confirm.click();
    await expect(
      page.getByText("Removed Docker Hub. You can restore it for 30 days.", {
        exact: true,
      }),
    ).toBeVisible();
    expect(world.actions).toEqual(["DELETE registry hub"]);
    await expect(
      ledger(page).getByRole("link", { name: "Docker Hub" }),
    ).toHaveCount(0);
  });

  test("a removed mirror is restored from its row", async ({ page }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?state=removed`);
    await page.getByRole("button", { name: "Actions for Old index" }).click();
    await page.getByRole("menuitem", { name: "Restore mirror" }).click();
    await expect(
      page.getByText("Restored Old index", { exact: true }),
    ).toBeVisible();
    expect(world.actions).toEqual(["POST restore old"]);
  });

  test("purging asks for the name and says it cannot be undone", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRegistries(page, world);
    await page.goto(`${BASE}?state=removed`);
    await page.getByRole("button", { name: "Actions for Old index" }).click();
    await page.getByRole("menuitem", { name: "Purge content" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText("You can't undo this.");
    await dialog.getByRole("textbox").fill("Old index");
    await dialog.getByRole("button", { name: "Purge content" }).click();
    await expect(
      page.getByText("Purged Old index", { exact: true }),
    ).toBeVisible();
    expect(world.actions).toEqual(["POST purge old"]);
  });
});

test.describe("states", () => {
  test("a read-only person sees everything; Add and Remove are unavailable with the reason", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld(), { me: readOnlyMe });
    await page.goto(BASE);
    await expect(rowFor(page, "Docker Hub")).toBeVisible();
    const add = page.getByRole("button", { name: "Add mirror" });
    await expect(add).toHaveAttribute("aria-disabled", "true");
    await add.hover();
    await expect(page.getByRole("tooltip")).toContainText(
      "Needs the registries:admin permission.",
    );
  });

  test("without registries:read the page says so", async ({ page }) => {
    await mockRegistries(page, newWorld(), { me: noAccessMe });
    await page.goto(BASE);
    await expect(page.getByText("You can't view mirrors")).toBeVisible();
  });

  test("an empty tenant shows the first-use state", async ({ page }) => {
    const world = newWorld();
    world.registries = world.registries.filter((r) => r.kind !== "mirror");
    await mockRegistries(page, world);
    await page.goto(BASE);
    await expect(page.getByText("No mirrors yet")).toBeVisible();
    await page.getByRole("button", { name: "Add mirror" }).first().click();
    await expect(page).toHaveURL(/new=npm/);
  });

  test("a failing server shows an error with retry", async ({ page }) => {
    await mockRegistries(page, newWorld({ listStatus: 500 }));
    await page.goto(BASE);
    await expect(page.getByText(/^Couldn't load mirrors\. /)).toBeVisible({
      timeout: 15_000,
    });
    await expect(
      page.getByRole("button", { name: /Try again$/ }),
    ).toBeVisible();
  });
});

const box = async (loc: import("@playwright/test").Locator) => {
  const b = await loc.boundingBox();
  if (!b) throw new Error("not visible");
  return b;
};

test.describe("layout", () => {
  test("the ecosystem filter's chevron is vertically centred in its trigger", async ({
    page,
  }) => {
    await mockRegistries(page, newWorld());
    await page.goto(BASE);
    await expect(rowFor(page, "Docker Hub")).toBeVisible();
    const gap = await page.evaluate(() => {
      const icon = document.querySelector('[data-slot="multi-select-icon"]');
      const host = icon?.parentElement;
      if (!icon || !host) return null;
      const i = icon.getBoundingClientRect();
      const h = host.getBoundingClientRect();
      return i.y + i.height / 2 - (h.y + h.height / 2);
    });
    expect(gap).not.toBeNull();
    expect(Math.abs(gap ?? 99)).toBeLessThanOrEqual(1);
  });

  test("the status column is an icon per row, never clipped, with the words in its name and tooltip", async ({
    page,
  }) => {
    const world = newWorld();
    world.registries.find((r) => r.id === "hub")!.warnings = [
      "Pulls from Docker Hub are anonymous",
    ];
    await mockRegistries(page, world);
    await page.goto(BASE);
    const hub = rowFor(page, "Docker Hub");
    const icon = hub.locator('[data-slot="registry-status"]');
    await expect(
      ledger(page).getByRole("columnheader", { name: "Status" }),
    ).toBeAttached();
    const clipped = await icon.evaluate((el) => {
      const cell = el.closest("[role=cell]") as HTMLElement;
      const a = el.getBoundingClientRect();
      const c = cell.getBoundingClientRect();
      return (
        a.left < c.left - 1 ||
        a.right > c.right + 1 ||
        cell.scrollWidth > cell.clientWidth + 1
      );
    });
    expect(clipped).toBe(false);
    await icon.hover();
    await expect(page.getByRole("tooltip")).toContainText(
      "Active. Pulls from Docker Hub are anonymous",
    );
  });

  test("the ledger header stays at the top of its own region while the table scrolls, and it is the only self-scrolling table", async ({
    page,
  }) => {
    const world = newWorld();
    for (let i = 0; i < 80; i++)
      world.registries.push(
        reg({
          id: `bulk-${i}`,
          slug: `bulk-${i}`,
          display_name: `bulk-${String(i).padStart(2, "0")}`,
          upstream_url: "https://registry.example.com",
        }),
      );
    await mockRegistries(page, world);
    await page.goto(BASE);
    await expect(rowFor(page, "Docker Hub")).toBeVisible();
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
    await page.mouse.move(700, 800);
    await page.mouse.wheel(0, 300);
    await page.waitForTimeout(300);
    await check();
    await expect(
      page.locator('[data-slot="table-scroll"][data-scroll="self"]'),
    ).toHaveCount(1);
  });

  for (const [height, taller] of [
    [720, false],
    [1600, true],
  ] as const) {
    test(`the ledger is ${taller ? "taller than" : "no taller than"} 36rem on a ${height}px-high window`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1440, height });
      const world = newWorld();
      for (let i = 0; i < 80; i++)
        world.registries.push(
          reg({
            id: `bulk-${i}`,
            slug: `bulk-${i}`,
            display_name: `bulk-${String(i).padStart(2, "0")}`,
            upstream_url: "https://registry.example.com",
          }),
        );
      await mockRegistries(page, world);
      await page.goto(BASE);
      await expect(rowFor(page, "Docker Hub")).toBeVisible();
      const s = await box(
        page.locator('[data-slot="table-scroll"][data-scroll="self"]').first(),
      );
      // 36rem is 576px; the bounded region grows with the window and never shrinks below that.
      if (taller) expect(s.height).toBeGreaterThan(700);
      else expect(s.height).toBeLessThanOrEqual(577);
    });
  }
});
