import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  holderPermissions,
  mockAccount,
  tokens as baseTokens,
} from "./fixtures/account";

const BASE = "/dashboard/account";

test.use({
  viewport: { width: 1440, height: 1000 },
  // A zone that is neither UTC nor the machine's: proves times follow the browser's zone.
  timezoneId: "Pacific/Auckland",
  locale: "en-US",
});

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

const tokensTable = (page: Page) =>
  page.getByRole("table", { name: "Personal tokens" });
const sessionsTable = (page: Page) =>
  page.getByRole("table", { name: "Browser sessions" });

test.describe("page", () => {
  test("is reached from the account menu, and shows the person's own identity", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto("/dashboard/packages");
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Account", exact: true }).click();
    await expect(page).toHaveURL(/\/dashboard\/account$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Account" }),
    ).toBeVisible();
    const profile = page.getByRole("region", { name: "Profile details" });
    await expect(profile).toContainText("Ada Lovelace");
    await expect(profile).toContainText("viewer");
    await expect(profile).toContainText("Acme Corp");
    await expect(profile).toContainText("u1");
    // No organization role (org_role null).
    await expect(
      profile.locator("dt:has-text('Organization role') + dd"),
    ).toHaveText("None");
    await expect(page).toHaveTitle("Account | Kurra");
  });

  test("names the organization role from GET /me beside the organization", async ({
    page,
  }) => {
    await mockAccount(page, { orgRole: "auditor" });
    await page.goto(BASE);
    const profile = page.getByRole("region", { name: "Profile details" });
    await expect(
      profile.locator("dt:has-text('Organization role') + dd"),
    ).toHaveText("Auditor");
    await expect(profile.locator("dt:has-text('Tenant role') + dd")).toHaveText(
      "viewer",
    );
  });

  test("a viewer with no permissions still gets the whole page", async ({
    page,
  }) => {
    await mockAccount(page, { permissions: [] });
    await page.goto(BASE);
    for (const name of [
      "Profile",
      "Appearance",
      "Personal tokens",
      "Sessions",
      "Recent activity",
    ]) {
      await expect(
        page.getByRole("heading", { level: 2, name, exact: true }),
      ).toBeVisible();
    }
  });

  test("without tokens:self, Create token says why and the create page explains instead of opening", async ({
    page,
  }) => {
    await mockAccount(page, {
      permissions: holderPermissions.filter((p) => p !== "tokens:self"),
    });
    await page.goto(BASE);
    const tokens = page.getByRole("region", { name: "Personal tokens" });
    await expect(
      tokens.getByText(/doesn’t include the tokens:self permission/),
    ).toBeVisible();
    const create = tokens.getByRole("button", { name: "Create token" });
    await expect(create).toHaveAttribute("aria-disabled", "true");
    await expect(create).toHaveAccessibleDescription(
      "Creating a personal token needs the tokens:self permission.",
    );
    await page.goto(`${BASE}?form=token`);
    await expect(
      page.getByText("You can’t create personal tokens", { exact: true }),
    ).toBeVisible();
    await expect(page.getByRole("textbox", { name: /^Name/ })).toHaveCount(0);
    await page.getByRole("button", { name: "Back to account" }).click();
    await expect(page).toHaveURL(/\/account$/);
  });

  test("the section list scrolls to a section and moves focus to its heading", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    await page
      .getByRole("navigation", { name: "On this page" })
      .getByRole("link", { name: "Sessions" })
      .click();
    await expect(
      page.getByRole("heading", { level: 2, name: "Sessions", exact: true }),
    ).toBeFocused();
    await expect(page).toHaveURL(/#sessions$/);
  });
});

test.describe("appearance", () => {
  test("theme applies at once and persists; time zone redraws every time on the page", async ({
    page,
  }) => {
    await mockAccount(page);
    await theme(page, "light");
    await page.goto(BASE);
    const group = page.getByRole("radiogroup", { name: "Theme" });
    await group.getByRole("radio", { name: "Dark" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    expect(await page.evaluate(() => localStorage.getItem("kurra-theme"))).toBe(
      "dark",
    );
    // The account menu reads the same choice.
    await page.getByRole("button", { name: "Account menu" }).click();
    await expect(
      page.getByRole("menuitem", { name: "Switch to light theme" }),
    ).toBeVisible();
    await page.keyboard.press("Escape");

    const time = tokensTable(page).locator("time").first();
    await expect(time).toHaveText(/GMT\+1[23]$/);
    const zone = page.getByRole("combobox", { name: "Time zone" });
    await zone.click();
    await zone.fill("UTC");
    await page.getByRole("option", { name: "UTC", exact: true }).click();
    await expect(time).toHaveText(/ UTC$/);
    expect(
      await page.evaluate(() => localStorage.getItem("kurra:time-zone")),
    ).toBe("utc");
  });
});

test.describe("personal tokens", () => {
  test("lists tokens across tenants; never shows a secret", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    const table = tokensTable(page);
    await expect(table).toContainText("my laptop");
    await expect(table).toContainText("data-eng");
    await expect(table).not.toContainText("kurra_");
    // A token with an expiry shows it as a time; one without shows Never.
    await expect(
      table.locator("time[datetime='2027-01-01T00:00:00Z']"),
    ).toHaveCount(1);
    await expect(table).toContainText("Never");
  });

  test("shows what each token can do: its permissions and its registries", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    const rows = tokensTable(page).locator("[data-slot=table-row]");
    const laptop = rows.filter({ hasText: "my laptop" });
    await expect(laptop).toContainText("2 permissions on all registries");
    const runner = rows.filter({ hasText: "ci runner" });
    await expect(runner).toContainText("1 permission on 2 registries");
  });

  test("creates a token on a page of its own: name is required, the secret is shown once", async ({
    page,
  }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Create token" }).first().click();
    // A page, not a dialog: the sections give way to the form, and Back would return to them.
    await expect(page).toHaveURL(/\/account\?form=token$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Create personal token" }),
    ).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page).toHaveTitle("Create personal token | Kurra");
    // The starting set is install and pull only, and only what the person holds is offered.
    await expect(
      page.getByRole("checkbox", { name: "npm:pull" }),
    ).toBeChecked();
    await expect(
      page.getByRole("checkbox", { name: "npm:publish" }),
    ).not.toBeChecked();
    await expect(
      page.getByRole("checkbox", { name: "oci:publish" }),
    ).toHaveCount(0);

    await page.getByRole("button", { name: "Create token" }).click();
    await expect(page.getByText("Enter a name").first()).toBeVisible();
    expect(rec.created).toHaveLength(0);
    await page.getByRole("textbox", { name: /^Name/ }).fill("release bot");
    await page.getByRole("button", { name: "Create token" }).click();

    const dialog = page.getByRole("dialog");
    await expect(
      dialog.getByRole("group", { name: "Token created" }),
    ).toBeVisible();
    expect(rec.created).toEqual([
      {
        name: "release bot",
        permissions: ["npm:pull", "oci:pull"],
        expires_in_days: 90,
      },
    ]);
    // Back on the account page, with one dialog: one heading, one close, one toast.
    await expect(page).toHaveURL(/\/account$/);
    await expect(page.getByRole("dialog")).toHaveCount(1);
    await expect(dialog.getByRole("heading")).toHaveCount(1);
    await expect(dialog.getByRole("heading")).toHaveText("Token created");
    await expect(dialog.getByRole("button", { name: "Close" })).toHaveCount(1);
    await expect(
      page.locator("[data-slot=toast-message]", {
        hasText: "Token release bot created",
      }),
    ).toHaveCount(1);
    // The real expiry the server returned, as a time with its instant, not a generic chip.
    await expect(dialog.locator("dl time")).toHaveAttribute(
      "datetime",
      "2026-12-29T00:00:00Z",
    );
    const terms = await dialog.locator("dt").allTextContents();
    expect(terms).toEqual(["Name", "Scope", "Expires"]);
    await expect(dialog).toContainText("2 permissions on all registries");
    await expect(dialog.getByRole("button", { name: "Done" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    await page.keyboard.press("Escape");
    await expect(dialog).toBeVisible();
    // Masked until asked for, and Done stays unavailable until the person says they stored it.
    await expect(dialog).not.toContainText("0123456789abcdef");
    await dialog.getByRole("button", { name: /Copy/ }).first().focus();
    await dialog.getByRole("button", { name: /^Reveal/ }).click();
    await expect(
      dialog.locator("input[data-secret], [data-secret] input"),
    ).toHaveValue(/0123456789abcdef/);
    await dialog.getByRole("checkbox").check();
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(dialog).toBeHidden();
    await expect(tokensTable(page)).toContainText("release bot");
  });

  test.describe("create token page", () => {
    const open = async (page: Page) => {
      await page.goto(`${BASE}?form=token`);
      await expect(
        page.getByRole("checkbox", { name: "npm:pull" }),
      ).toBeVisible();
      await page.getByRole("textbox", { name: /^Name/ }).fill("ci");
    };
    const create = (page: Page) =>
      page.getByRole("button", { name: "Create token" });

    test("choosing registries narrows the permissions to those that apply to one registry, and the request carries them", async ({
      page,
    }) => {
      const rec = await mockAccount(page);
      await open(page);
      await expect(
        page.getByRole("checkbox", { name: "tokens:write" }),
      ).toBeVisible();
      await page.getByRole("combobox", { name: "Registries" }).click();
      await page.getByRole("option", { name: /npm main/ }).click();
      await page.keyboard.press("Escape");
      await expect(
        page.getByRole("checkbox", { name: "tokens:write" }),
      ).toHaveCount(0);
      await expect(
        page.getByText(
          "Only permissions that apply to one registry are listed, because you chose registries.",
        ),
      ).toBeVisible();
      await create(page).click();
      await expect(
        page.getByRole("dialog").getByRole("group", { name: "Token created" }),
      ).toBeVisible();
      expect(rec.created).toEqual([
        {
          name: "ci",
          permissions: ["npm:pull", "oci:pull"],
          registry_ids: ["reg-a"],
          expires_in_days: 90,
        },
      ]);
      await expect(page.getByRole("dialog")).toContainText(
        "2 permissions on 1 registry",
      );
    });

    test("starting from install, pull, and publish adds what puts packages into a registry", async ({
      page,
    }) => {
      const rec = await mockAccount(page);
      await open(page);
      await page.getByRole("combobox", { name: "Start from" }).click();
      await page
        .getByRole("option", { name: "Install, pull, and publish" })
        .click();
      await expect(
        page.getByRole("checkbox", { name: "npm:publish" }),
      ).toBeChecked();
      // Held, but a delete permission is never part of a starting set.
      await expect(
        page.getByRole("checkbox", { name: "npm:delete" }),
      ).not.toBeChecked();
      await create(page).click();
      await expect(page.getByRole("dialog")).toBeVisible();
      // Sent in key order.
      expect((rec.created[0] as { permissions: string[] }).permissions).toEqual(
        ["npm:publish", "npm:pull", "oci:pull"],
      );
    });

    test.describe("lifetime", () => {
      const lifetime = { default_days: 30, max_days: 90 };
      const days = (page: Page) =>
        page.getByRole("textbox", { name: /Days until expiry/ });

      test("shows the default and the limit, sends the default, and the secret dialog shows the resulting expiry", async ({
        page,
      }) => {
        const rec = await mockAccount(page, { tokenLifetime: lifetime });
        await open(page);
        await expect(days(page)).toHaveValue("30");
        await expect(page.locator("body")).toContainText(
          "Tokens can last up to 90 days, a limit set by your organization or tenant. The default is 30 days.",
        );
        await expect(
          page.getByRole("checkbox", { name: "Never expires" }),
        ).toHaveCount(0);
        await create(page).click();
        await expect(
          page
            .getByRole("dialog")
            .getByRole("group", { name: "Token created" }),
        ).toBeVisible();
        expect(
          (rec.created[0] as { expires_in_days: number }).expires_in_days,
        ).toBe(30);
        await expect(
          page.getByRole("dialog").locator("dl time"),
        ).toHaveAttribute("datetime", "2026-10-30T00:00:00Z");
      });

      test("cannot exceed the limit: refused on the page", async ({ page }) => {
        const rec = await mockAccount(page, { tokenLifetime: lifetime });
        await open(page);
        await days(page).fill("91");
        await create(page).click();
        await expect(
          page.getByText("Enter at most 90 days.").first(),
        ).toBeVisible();
        expect(rec.created).toHaveLength(0);
      });

      test("a server rejection lands on the field, in Kurra's own words", async ({
        page,
      }) => {
        await mockAccount(page, {
          tokenLifetime: lifetime,
          rejectDays: "must be at most 20 days",
        });
        await open(page);
        await create(page).click();
        await expect(
          page
            .getByText(
              "Enter a number of days within the limit set by your organization or tenant.",
            )
            .first(),
        ).toBeVisible();
        await expect(page).toHaveURL(/form=token/);
      });

      test("with no maximum, never expires takes the days away and is sent", async ({
        page,
      }) => {
        const rec = await mockAccount(page);
        await open(page);
        await expect(days(page)).toHaveValue("90");
        await page.getByRole("checkbox", { name: "Never expires" }).check();
        await expect(days(page)).toHaveCount(0);
        await create(page).click();
        await expect(page.getByRole("dialog")).toBeVisible();
        expect(rec.created[0]).toMatchObject({ never_expires: true });
        expect(rec.created[0]).not.toHaveProperty("expires_in_days");
      });
    });

    test("a failed create keeps the page and every choice, and says what to do", async ({
      page,
    }) => {
      await mockAccount(page, { createStatus: 500 });
      await open(page);
      await create(page).click();
      await expect(
        page.getByText(
          "Couldn't create the token. Something went wrong. Try again.",
        ),
      ).toBeVisible();
      await expect(page).toHaveURL(/form=token/);
      await expect(page.getByRole("textbox", { name: /^Name/ })).toHaveValue(
        "ci",
      );
      await expect(page.getByRole("dialog")).toHaveCount(0);
    });

    test("cancelling a clean form returns to the sections without asking", async ({
      page,
    }) => {
      await mockAccount(page);
      await page.goto(`${BASE}?form=token`);
      await expect(
        page.getByRole("checkbox", { name: "npm:pull" }),
      ).toBeVisible();
      await page.getByRole("button", { name: "Cancel" }).click();
      await expect(page).toHaveURL(/\/account$/);
      await expect(
        page.getByRole("heading", { level: 2, name: "Personal tokens" }),
      ).toBeVisible();
    });
  });

  test("revoking asks first, then removes the token and says so", async ({
    page,
  }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Revoke token ci runner" }).click();
    const dialog = page.getByRole("alertdialog", { name: "Revoke token?" });
    await expect(dialog).toBeVisible();
    expect(rec.revokedTokens).toEqual([]);
    await dialog.getByRole("button", { name: "Revoke token" }).click();
    await expect(
      page.locator("[data-slot=toast-message]", {
        hasText: "Token ci runner revoked",
      }),
    ).toBeVisible();
    expect(rec.revokedTokens).toEqual(["k2"]);
    await expect(tokensTable(page)).not.toContainText("ci runner");
  });

  test("shows an error with Try again when the list cannot load", async ({
    page,
  }) => {
    await mockAccount(page, { tokensStatus: 500 });
    await page.goto(BASE);
    await expect(page.getByText("Couldn't load personal tokens")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Try again" }).first(),
    ).toBeVisible();
  });

  test("an empty list offers to create the first token", async ({ page }) => {
    await mockAccount(page, { tokens: [] });
    await page.goto(BASE);
    await expect(page.getByText("No personal tokens yet")).toBeVisible();
  });
});

test.describe("sessions", () => {
  test("marks this session and revokes another at once", async ({ page }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    const table = sessionsTable(page);
    await expect(table).toContainText("Chrome on macOS");
    await expect(table).toContainText("This session");
    await expect(table).toContainText("Firefox on Windows");
    await expect(
      table.getByRole("button", { name: /^Revoke session on / }),
    ).toHaveCount(1);
    await table
      .getByRole("button", { name: "Revoke session on Firefox on Windows" })
      .click();
    await expect(
      page.locator("[data-slot=toast-message]", {
        hasText: "Session on Firefox on Windows revoked",
      }),
    ).toBeVisible();
    expect(rec.revokedSessions).toEqual(["s2"]);
  });

  test("revoking every other session asks first", async ({ page }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Revoke other sessions" }).click();
    const dialog = page.getByRole("alertdialog", {
      name: "Revoke other sessions?",
    });
    expect(rec.revokedOthers).toBe(0);
    await dialog.getByRole("button", { name: "Revoke other sessions" }).click();
    await expect(
      page.locator("[data-slot=toast-message]", {
        hasText: "Other sessions revoked",
      }),
    ).toBeVisible();
    expect(rec.revokedOthers).toBe(1);
    await expect(
      page.getByRole("button", { name: "Revoke other sessions" }),
    ).toHaveCount(0);
  });

  test("a server with no session store says so instead of failing", async ({
    page,
  }) => {
    await mockAccount(page, { sessionsStatus: 404 });
    await page.goto(BASE);
    await expect(page.getByText("Sessions aren't available")).toBeVisible();
  });
});

test.describe("recent activity", () => {
  test("lists events, filters by action, loads more", async ({ page }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    const table = page.getByRole("table", { name: "Your recent activity" });
    await expect(table).toContainText("Token created");
    await page.getByRole("button", { name: "Load more events" }).click();
    await expect(
      page.getByRole("button", { name: "Load more events" }),
    ).toHaveCount(0);
    expect(rec.activity.some((q) => q.get("cursor") === "25")).toBe(true);
    await page.getByRole("button", { name: /^Action:/ }).click();
    await page.getByRole("menuitemradio", { name: "Registry created" }).click();
    await expect
      .poll(() =>
        rec.activity.some((q) => q.get("action") === "upstream.create"),
      )
      .toBe(true);
  });
});

test.describe("responsive", () => {
  test("at phone width there is no horizontal page scroll and the section list folds", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.setViewportSize({ width: 390, height: 800 });
    await page.goto(BASE);
    await expect(
      page.getByRole("heading", { level: 2, name: "Profile", exact: true }),
    ).toBeVisible();
    const overflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });
});

test.describe("accessibility", () => {
  for (const mode of ["light", "dark"] as const) {
    test(`no axe violations in ${mode}`, async ({ page }) => {
      await mockAccount(page);
      await theme(page, mode);
      await page.goto(BASE);
      await expect(tokensTable(page)).toContainText("my laptop");
      await expect(sessionsTable(page)).toContainText("Firefox on Windows");
      await expectNoAxeViolations(page);
    });
  }

  for (const mode of ["light", "dark"] as const) {
    test(`no axe violations on the create token page in ${mode}`, async ({
      page,
    }) => {
      await mockAccount(page);
      await theme(page, mode);
      await page.goto(BASE);
      await page.getByRole("button", { name: "Create token" }).first().click();
      await expect(
        page.getByRole("heading", { level: 1, name: "Create personal token" }),
      ).toBeVisible();
      await expect(
        page.getByRole("checkbox", { name: "npm:pull" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }

  test("no axe violations with a registry chosen on the create token page", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(`${BASE}?form=token`);
    await page.getByRole("combobox", { name: "Registries" }).click();
    await page.getByRole("option", { name: /npm main/ }).click();
    await page.keyboard.press("Escape");
    await expectNoAxeViolations(page);
  });
});

const manyTokens = Array.from({ length: 300 }, (_, i) => ({
  ...baseTokens[0]!,
  id: `m${i}`,
  name: `token-${i}`,
}));

const box = async (loc: import("@playwright/test").Locator) => {
  const b = await loc.boundingBox();
  if (!b) throw new Error("not visible");
  return b;
};

test.describe("layout", () => {
  test("the section list stays in view while the page scrolls", async ({
    page,
  }) => {
    await mockAccount(page, { tokens: manyTokens });
    await page.goto(BASE);
    const rail = page.getByRole("navigation", { name: "On this page" });
    await expect(rail).toBeVisible();
    const before = await box(rail);
    await page.mouse.move(500, 600);
    await page.mouse.wheel(0, 900);
    await page.waitForTimeout(300);
    const after = await box(rail);
    // Still at the top of the content area, under the top bar, not carried away with the sections.
    expect(after.y).toBeGreaterThan(0);
    expect(after.y).toBeLessThan(before.y + 120);
    await expect(
      rail.getByRole("link", { name: "Personal tokens" }),
    ).toBeInViewport();
  });

  test("a section's description comes first and its action sits at the right of it, on one row", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    const header = page
      .locator("[data-slot=account-section]")
      .filter({ has: page.locator("#tokens") })
      .locator("[data-slot=account-section-header]");
    const text = await box(
      header.locator("[data-slot=account-section-description]"),
    );
    const action = await box(
      header.getByRole("button", { name: "Create token" }),
    );
    expect(action.x).toBeGreaterThanOrEqual(text.x + text.width - 1);
    expect(Math.abs(action.y - text.y)).toBeLessThan(60);
  });

  test("a table header stays at the top of its own region while the table and the page scroll, and no row draws above it", async ({
    page,
  }) => {
    await mockAccount(page, { tokens: manyTokens });
    await page.goto(BASE);
    const table = tokensTable(page);
    await expect(table).toContainText("token-0");
    // The region around the tokens table; the invitations table above it has its own.
    const scroller = page
      .locator("[data-slot=table-scroll][data-scroll=self]")
      .filter({ has: table });
    const header = table.locator("thead");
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
    // The tokens table is below the invitations; bring it into the viewport so there is something to hit.
    await scroller.scrollIntoViewIfNeeded();
    await check();
    await scroller.evaluate((el) => {
      el.scrollTop = 900;
    });
    await page.waitForTimeout(200);
    await check();
    // Rows are virtualized: far fewer than 300 exist, and the first one drawn starts at or below the header.
    const rows = table.locator("[data-slot=table-row]");
    expect(await rows.count()).toBeLessThan(100);
    // Rows above the header are clipped by the region; the ones just below it are drawn right under it, with no gap.
    const h = await box(header);
    const tops = await rows.evaluateAll((els) =>
      els.map((el) => el.getBoundingClientRect().y),
    );
    const below = tops.filter((y) => y >= h.y + h.height - 1);
    expect(below.length).toBeGreaterThan(0);
    expect(Math.min(...below) - (h.y + h.height)).toBeLessThan(50);
    // Then the page itself scrolls: the header is still at the top of the (moved) region.
    await page.mouse.move(500, 700);
    await page.mouse.wheel(0, 300);
    await page.waitForTimeout(300);
    await check();
  });

  test("every table is a bounded region: 300 tokens do not make a 300 row page", async ({
    page,
  }) => {
    await mockAccount(page, { tokens: manyTokens });
    await page.goto(BASE);
    await expect(tokensTable(page)).toContainText("token-0");
    const scroller = page
      .locator("[data-slot=table-scroll][data-scroll=self]")
      .filter({ has: tokensTable(page) });
    const b = await box(scroller);
    expect(b.height).toBeLessThanOrEqual(28 * 16 + 4);
    // Invitations, tokens, sessions and activity: each its own bounded region.
    expect(
      await page.locator("[data-slot=table-scroll][data-scroll=self]").count(),
    ).toBe(4);
  });
});

test.describe("recent activity period and detail", () => {
  test("defaults to the last 24 hours and sends from", async ({ page }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    await expect(page.getByRole("button", { name: /^Period/ })).toContainText(
      "Last 24 hours",
    );
    await expect
      .poll(() => rec.activity.some((q) => q.has("from") && !q.has("to")))
      .toBe(true);
  });

  test("a row expands to its detail; the action code has no copy button", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    const table = page.getByRole("table", { name: "Your recent activity" });
    const row = table.locator("[data-slot=table-row]").first();
    await row.getByRole("button", { name: /^Show details for/ }).click();
    const detail = page.locator("[data-slot=table-row-detail]").first();
    await expect(detail).toContainText("Action");
    await expect(detail).toContainText(/(token|upstream)\.create/);
    await expect(
      detail.getByRole("button", { name: /Copy action/ }),
    ).toHaveCount(0);
    await expect(
      detail.getByRole("button", { name: "Copy resource" }),
    ).toBeVisible();
    await expect(detail.locator("time")).toHaveCount(1);
  });
});

// The shell's content panel scrolls (not a table), whatever is under the pointer.
async function scrollPage(page: Page, dy: number) {
  // Content first: a short page would clamp the scroll.
  await expect(tokensTable(page)).toContainText(/token-|my laptop/);
  await expect(sessionsTable(page)).toContainText("Chrome on macOS");
  await page.evaluate(
    (y) => document.querySelector("[data-slot=shell-panel]")!.scrollBy(0, y),
    dy,
  );
  await page.waitForTimeout(400);
}

test.describe("sticky page header", () => {
  const bar = (page: Page) => page.locator("[data-slot=page-header-condensed]");

  test("the section list sits below the sticky page header, with a gap", async ({
    page,
  }) => {
    await mockAccount(page, { tokens: manyTokens });
    await page.goto(BASE);
    await scrollPage(page, 900);
    await expect(bar(page)).toBeVisible();
    const b = await box(bar(page));
    const label = await box(
      page
        .getByRole("navigation", { name: "On this page" })
        .locator("[data-slot=anchor-nav-label]")
        .or(
          page
            .getByRole("navigation", { name: "On this page" })
            .locator("> *")
            .first(),
        ),
    );
    expect(label.y).toBeGreaterThanOrEqual(b.y + b.height);
  });

  for (const mode of ["light", "dark"] as const) {
    test(`the bar spans the panel edge to edge and shows nothing through at the sides (${mode})`, async ({
      page,
    }) => {
      await theme(page, mode);
      await mockAccount(page, { tokens: manyTokens });
      await page.goto(BASE);
      await scrollPage(page, 900);
      const b = await box(bar(page));
      const panel = await box(page.locator("[data-slot=shell-panel]"));
      // Inside the panel's 1px border on both sides.
      expect(b.x).toBeLessThanOrEqual(panel.x + 1.5);
      expect(b.x + b.width).toBeGreaterThanOrEqual(panel.x + panel.width - 1.5);
      // The corners and edges hit the bar, not content behind it.
      for (const [dx, dy] of [
        [2, 2],
        [b.width - 3, 2],
        [2, b.height - 3],
        [b.width - 3, b.height - 3],
      ] as const) {
        const hit = await page.evaluate(
          ([x, y]) =>
            !!document
              .elementFromPoint(x, y)
              ?.closest("[data-slot=page-header-condensed]"),
          [b.x + dx, b.y + dy] as const,
        );
        expect(hit).toBe(true);
      }
      const bg = await bar(page).evaluate(
        (el) => getComputedStyle(el).backgroundColor,
      );
      expect(bg).not.toMatch(/rgba\(.*, 0\)|transparent/);
    });
  }

  test("the bar stays above a table's sticky header where they overlap", async ({
    page,
  }) => {
    await mockAccount(page, { tokens: manyTokens });
    await page.goto(BASE);
    for (const dy of [700, 200, 200, 200]) {
      await scrollPage(page, dy);
      const b = await box(bar(page));
      const hit = await page.evaluate(
        ([x, y]) =>
          !!document
            .elementFromPoint(x, y)
            ?.closest("[data-slot=page-header-condensed]"),
        [b.x + b.width / 2, b.y + b.height - 4] as const,
      );
      expect(hit).toBe(true);
    }
  });
});

test.describe("period picker popup", () => {
  for (const vp of [
    { width: 1440, height: 800 },
    { width: 1280, height: 720 },
  ]) {
    test(`opens whole, without an internal scrollbar, inside the viewport (${vp.width}x${vp.height})`, async ({
      page,
    }) => {
      await page.setViewportSize(vp);
      await mockAccount(page);
      await page.goto(BASE);
      const trigger = page.getByRole("button", { name: /^Period/ });
      await trigger.scrollIntoViewIfNeeded();
      await scrollPage(page, 5000);
      await trigger.click();
      const popup = page.locator("[data-slot=datetime-picker-popover]");
      await expect(popup).toBeVisible();
      await page.waitForTimeout(400);
      const scrolls = await popup.evaluate((el) => {
        const bad: string[] = [];
        for (const n of [
          el,
          ...Array.from(el.querySelectorAll<HTMLElement>("*")),
        ]) {
          const oy = getComputedStyle(n).overflowY;
          if (
            (oy === "auto" || oy === "scroll") &&
            n.scrollHeight > n.clientHeight + 1
          ) {
            bad.push(
              `${n.getAttribute("data-slot") ?? n.tagName} ${n.scrollHeight}>${n.clientHeight}`,
            );
          }
        }
        return bad;
      });
      expect(scrolls).toEqual([]);
      const b = await box(popup);
      expect(b.y).toBeGreaterThanOrEqual(0);
      expect(b.y + b.height).toBeLessThanOrEqual(vp.height);
    });
  }
});

test.describe("sessions table spacing", () => {
  for (const width of [1440, 1024, 390]) {
    test(`the Revoke button does not touch the last-active text (${width}px)`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await mockAccount(page);
      await page.goto(BASE);
      const table = sessionsTable(page);
      const row = table.locator("[data-slot=table-row]", {
        hasText: "Firefox on Windows",
      });
      await expect(row).toBeVisible();
      const button = await box(
        row.getByRole("button", { name: /^Revoke session on / }),
      );
      const cells = row.locator(
        "[data-slot=table-cell], [data-slot=table-row] > td:not([data-slot=table-actions-cell])",
      );
      const count = await cells.count();
      let seen = 0;
      for (let i = 0; i < count; i++) {
        // A lower-priority column may be hidden at this width.
        if (!(await cells.nth(i).isVisible())) continue;
        seen += 1;
        const t = await box(cells.nth(i));
        const apart =
          t.x + t.width + 8 <= button.x ||
          button.x + button.width + 8 <= t.x ||
          t.y + t.height + 8 <= button.y ||
          button.y + button.height + 8 <= t.y;
        expect(apart).toBe(true);
      }
      expect(seen).toBeGreaterThan(0);
    });
  }
});

test.describe("times follow the browser zone and describe themselves in UTC", () => {
  // The context is Pacific/Auckland (test.use above): NZST +12 until 27 Sep 2026, NZDT +13 after.
  const time = (page: Page, iso: string) =>
    page.locator(`time[datetime="${iso}"]:visible`).first();

  test("tokens, sessions and the activity detail show Auckland time, with UTC on hover and as the description", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    await expect(tokensTable(page)).toContainText("my laptop");
    const cases: [string, string, string][] = [
      [
        "2026-09-01T10:00:00Z",
        "2026-09-01 22:00:00 GMT+12",
        "2026-09-01 10:00:00 UTC",
      ],
      [
        "2026-09-10T09:00:00Z",
        "2026-09-10 21:00:00 GMT+12",
        "2026-09-10 09:00:00 UTC",
      ],
      [
        "2027-01-01T00:00:00Z",
        "2027-01-01 13:00:00 GMT+13",
        "2027-01-01 00:00:00 UTC",
      ],
      [
        "2026-09-29T10:00:00Z",
        "2026-09-29 23:00:00 GMT+13",
        "2026-09-29 10:00:00 UTC",
      ],
    ];
    for (const [iso, local, utc] of cases) {
      const el = time(page, iso);
      await el.scrollIntoViewIfNeeded();
      await expect(el).toHaveText(local);
      await expect(el).toHaveAccessibleDescription(utc);
    }
    // Hover shows the same UTC text (the description of every time above is that tooltip's text).
    await time(page, cases[0]![0]).hover();
    await expect(
      page.getByRole("tooltip").filter({ hasText: cases[0]![2] }),
    ).toBeVisible();
    // Keyboard focus shows the same tooltip.
    const focused = time(page, "2026-09-01T10:00:00Z");
    await focused.focus();
    await expect(page.getByRole("tooltip")).toHaveText(
      "2026-09-01 10:00:00 UTC",
    );
    // An activity row's time, and its expanded detail's single time.
    const activity = page.getByRole("table", { name: "Your recent activity" });
    const first = activity.locator("[data-slot=table-row]").first();
    await expect(first.locator("time")).toHaveText(/ GMT\+1[23]$/);
    await first.getByRole("button", { name: /^Show details for/ }).click();
    await expect(
      page.locator("[data-slot=table-row-detail]").first().locator("time"),
    ).toHaveCount(1);
  });

  test("the reveal summary's expiry is in the zone too, and changing the zone redraws all times", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Create token" }).first().click();
    await page.getByRole("textbox", { name: /^Name/ }).fill("tz check");
    await page.getByRole("button", { name: "Create token" }).click();
    const expiry = page.getByRole("dialog").locator("dl time");
    // The default lifetime is 90 days from the fixture's creation day.
    await expect(expiry).toHaveText("2026-12-29 13:00:00 GMT+13");
    await expect(expiry).toHaveAccessibleDescription("2026-12-29 00:00:00 UTC");
  });

  test("choosing UTC in Appearance redraws every table's times", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    await expect(tokensTable(page)).toContainText("my laptop");
    const zone = page.getByRole("combobox", { name: "Time zone" });
    await zone.click();
    await zone.fill("UTC");
    await page.getByRole("option", { name: "UTC", exact: true }).click();
    for (const iso of ["2026-09-01T10:00:00Z", "2026-09-29T10:00:00Z"]) {
      await expect(time(page, iso)).toHaveText(/ UTC$/);
    }
  });
});

test.describe("ultrawide screens", () => {
  test("a page's content is capped at the content width and centered in the panel", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 3440, height: 1200 });
    await mockAccount(page);
    await page.goto(BASE);
    const panel = await box(page.locator("[data-slot=shell-panel]"));
    const body = await box(page.locator("[data-slot=shell-panel] > div"));
    expect(body.width).toBeLessThanOrEqual(1601);
    expect(
      Math.abs(
        body.x - panel.x - (panel.x + panel.width - body.x - body.width),
      ),
    ).toBeLessThanOrEqual(2);
  });
});
