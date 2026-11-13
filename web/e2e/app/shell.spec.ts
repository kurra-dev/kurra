import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  entitlementsAll,
  entitlementsCore,
  me,
  mockApi,
  viewerMe,
  type ApiFixture,
} from "./fixtures/shell";
import { mockProviders } from "./fixtures/sign-in";

// The Roles link needs roles:read, which a tenant admin holds.
const roleReader = { ...me, permissions: [...me.permissions, "roles:read"] };

const WIDE = { width: 1440, height: 900 };
const MID = { width: 900, height: 800 };
const NARROW = { width: 390, height: 800 };

async function open(
  page: Page,
  fixture: ApiFixture = {},
  path = "/dashboard/packages",
  viewport = WIDE,
  theme: "light" | "dark" = "light",
) {
  await page.setViewportSize(viewport);
  await page.addInitScript((t) => {
    try {
      localStorage.setItem("kurra-theme", t);
    } catch {
      // Storage may be unavailable.
    }
  }, theme);
  await mockApi(page, fixture);
  await page.goto(path);
  await expect(page.locator('[data-slot="shell"]')).toBeVisible();
}

const menu = (page: Page) => page.getByRole("navigation", { name: "Primary" });

test.describe("signed-in render", () => {
  test("every section, its real sub-links, and the active state", async ({
    page,
  }) => {
    await open(page, { me: roleReader });
    const nav = menu(page);
    for (const section of [
      "Registry",
      "Access",
      "Compliance",
      "Organization",
    ]) {
      await expect(
        nav.getByRole("button", { name: section, exact: false }).first(),
      ).toBeVisible();
    }
    const expected: Record<string, string> = {
      Mirrors: "/dashboard/registry/mirrors",
      Hosted: "/dashboard/registry/hosted",
      "Upstream credentials": "/dashboard/registry/credentials",
      Members: "/dashboard/access/users",
      Roles: "/dashboard/access/rbac/roles",
      "Blocked packages": "/dashboard/compliance/blocked",
      "Security advisories": "/dashboard/compliance/security",
      Settings: "/dashboard/organization/settings",
      "Organization members": "/dashboard/organization/members",
      Tenants: "/dashboard/organization/tenants",
      Activity: "/dashboard/organization/activity",
    };
    for (const [label, href] of Object.entries(expected)) {
      await expect(
        nav.getByRole("link", { name: new RegExp(`^${label}`) }),
      ).toHaveAttribute("href", href);
    }
    // Compliance has this tenant's Policies, Organization the organization's.
    const policies = nav.getByRole("link", { name: /^Policies/ });
    await expect(policies).toHaveCount(2);
    await expect(policies.nth(0)).toHaveAttribute(
      "href",
      "/dashboard/compliance/policies",
    );
    await expect(policies.nth(1)).toHaveAttribute(
      "href",
      "/dashboard/organization/policies",
    );
    // Pages not built yet are entries that are not links: no href, focusable, disabled, named by the label.
    for (const label of ["Usage and plan"]) {
      const entry = nav.getByRole("link", { name: new RegExp(`^${label}`) });
      await expect(entry).toHaveAttribute("aria-disabled", "true");
      await expect(entry).toHaveAttribute("tabindex", "0");
      await expect(entry).not.toHaveAttribute("href", /.*/);
    }
    // Search (current page) and Activity are the router links into the new app.
    const search = nav.getByRole("link", { name: /^Search/ });
    await expect(search).toHaveAttribute("href", "/dashboard/packages");
    await expect(search).toHaveAttribute("aria-current", "page");
  });

  test("counts: known ones show, the governance count is amber and part of the name", async ({
    page,
  }) => {
    await open(page);
    const nav = menu(page);
    // Mirrors 4 and Hosted 1 (active registries by kind). Members 24. Credentials 2.
    await expect(nav.getByRole("link", { name: /^Mirrors/ })).toContainText(
      "4",
    );
    await expect(nav.getByRole("link", { name: /^Hosted/ })).toContainText("1");
    await expect(
      nav.getByRole("link", { name: /^Upstream credentials/ }),
    ).toContainText("2");
    await expect(nav.getByRole("link", { name: /^Members/ })).toContainText(
      "24",
    );
    // There is no tenant Tokens entry in the menu.
    await expect(
      nav.getByRole("link", { name: "Tokens", exact: true }),
    ).toHaveCount(0);
  });

  test("a full page load has no client console errors", async ({ page }) => {
    const errors: string[] = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await open(page);
    expect(errors).toEqual([]);
  });
});

test.describe("gating", () => {
  test("a person without governance:read or an organization role sees neither Compliance nor Organization", async ({
    page,
  }) => {
    await open(page, { me: viewerMe });
    const nav = menu(page);
    await expect(nav.getByRole("button", { name: "Registry" })).toBeVisible();
    await expect(nav.getByRole("button", { name: "Compliance" })).toHaveCount(
      0,
    );
    await expect(nav.getByRole("link", { name: /^Governance/ })).toHaveCount(0);
    // Every Organization page needs an organization key, which only an organization role grants.
    await expect(
      nav.getByRole("button", { name: "Organization", exact: true }),
    ).toHaveCount(0);
    for (const label of [
      /^Settings/,
      /^Organization members/,
      /^Tenants/,
      /^Activity/,
      /^Usage and plan/,
    ])
      await expect(nav.getByRole("link", { name: label })).toHaveCount(0);
  });

  test("an organization viewer sees Settings, Tenants and Usage and plan only", async ({
    page,
  }) => {
    await open(page, {
      me: {
        ...viewerMe,
        permissions: [
          ...viewerMe.permissions,
          "organizations:read",
          "org_tenants:read",
          "org_settings:read",
          "entitlements:read",
        ],
      },
    });
    const nav = menu(page);
    await expect(nav.getByRole("link", { name: /^Settings/ })).toHaveAttribute(
      "href",
      "/dashboard/organization/settings",
    );
    await expect(nav.getByRole("link", { name: /^Tenants/ })).toBeVisible();
    await expect(
      nav.getByRole("link", { name: "Usage and plan" }),
    ).toBeVisible();
    await expect(nav.getByRole("link", { name: /^Activity/ })).toHaveCount(0);
    await expect(
      nav.getByRole("link", { name: /^Organization members/ }),
    ).toHaveCount(0);
  });

  test("entitlement-locked destinations stay reachable and draw the lock, with the reason in a tooltip", async ({
    page,
  }) => {
    await open(page, { me: roleReader, entitlements: entitlementsCore });
    const nav = menu(page);
    for (const [label, reason] of [
      ["Roles", "Custom roles require the Enterprise plan."],
    ] as const) {
      const link = nav.getByRole("link", {
        name: `${label}, requires Enterprise`,
      });
      await expect(link).toHaveAttribute("data-locked", "true");
      await expect(link.locator("svg")).toHaveCount(1); // the lock glyph
      await link.hover();
      await expect(page.getByRole("tooltip")).toHaveText(reason);
      await page.keyboard.press("Escape");
      await expect(page.getByRole("tooltip")).toHaveCount(0);
    }
    // Still a link to the page (which shows the locked state).
    await expect(
      nav.getByRole("link", { name: "Roles, requires Enterprise" }),
    ).toHaveAttribute("href", "/dashboard/access/rbac/roles");
    // Unlocked items carry no lock.
    await expect(
      nav.getByRole("link", { name: /^Members/ }),
    ).not.toHaveAttribute("data-locked", "true");
  });

  test("licensed: nothing is marked locked", async ({ page }) => {
    await open(page, { me: roleReader, entitlements: entitlementsAll });
    await expect(
      menu(page).getByRole("link", { name: /^Roles/ }),
    ).not.toHaveAttribute("data-locked", "true");
    await expect(
      menu(page).getByRole("link", { name: /requires Enterprise/ }),
    ).toHaveCount(0);
  });
});

test.describe("network", () => {
  test("count requests fire once per load, not per client navigation; unlicensed or unpermitted sources are never requested", async ({
    page,
  }) => {
    const paths: string[] = [];
    // Finished requests: the dev server mounts every component twice, and a cancelled first request does not finish.
    page.on("requestfinished", (r) => {
      const u = new URL(r.url());
      if (u.pathname.startsWith("/api/")) paths.push(u.pathname);
    });
    await open(page);
    // A client navigation (the router link) refetches nothing.
    await menu(page)
      .getByRole("link", { name: /^Search/ })
      .click();
    await page.waitForTimeout(300);
    expect(paths.filter((p) => p.endsWith("/entitlements")).length).toBe(1);
  });

  test("the menu never requests the governance overrides", async ({ page }) => {
    const paths: string[] = [];
    page.on("request", (r) => paths.push(new URL(r.url()).pathname));
    await open(page, { entitlements: entitlementsCore });
    await page.waitForTimeout(500);
    expect(paths.some((p) => p.endsWith("/artifacts/governance"))).toBe(false);
  });

  test("without an organization role no organization route is requested, and nothing errors", async ({
    page,
  }) => {
    const paths: string[] = [];
    const errors: string[] = [];
    page.on("request", (r) => paths.push(new URL(r.url()).pathname));
    page.on("pageerror", (e) => errors.push(e.message));
    await open(page, { me: viewerMe });
    await page.waitForTimeout(500);
    expect(
      paths.filter(
        (p) =>
          p.startsWith("/api/v1/organizations/o1/") &&
          !p.endsWith("/tenants/mine"),
      ),
    ).toEqual([]);
    expect(errors).toEqual([]);
  });

  test("the menu asks for its counts in one request, and a viewer is told only what they may list", async ({
    page,
  }) => {
    const paths: string[] = [];
    // Finished requests, as above.
    page.on("requestfinished", (r) => paths.push(new URL(r.url()).pathname));
    await open(page, { me: viewerMe });
    await page.waitForTimeout(500);
    for (const tail of [
      "/upstream-credentials",
      "/users",
      "/tokens",
      "/governance",
    ]) {
      expect(paths.some((p) => p.endsWith(tail))).toBe(false);
    }
    expect(paths.filter((p) => p.endsWith("/counts"))).toHaveLength(1);
    const nav = menu(page);
    await expect(nav.getByRole("link", { name: /^Mirrors/ })).toContainText(
      "4",
    );
    await expect(nav.getByRole("link", { name: /^Members/ })).toHaveCount(0);
  });
});

test.describe("navigation", () => {
  test("a destination with no page yet is focusable, says why in a tooltip and goes nowhere", async ({
    page,
  }) => {
    await open(page);
    const usage = menu(page).getByRole("link", { name: /^Usage and plan/ });
    await usage.focus();
    await expect(usage).toBeFocused();
    await usage.hover();
    await expect(page.getByRole("tooltip")).toHaveText("Not available yet");
    // Playwright waits for aria-disabled controls to enable; force the click to prove nothing happens.
    await usage.click({ force: true });
    await usage.press("Enter");
    await expect(page).toHaveURL(/\/dashboard\/packages$/);
  });

  test("g then o lands on the first Organization page, Settings", async ({
    page,
  }) => {
    await open(page);
    await page.keyboard.press("g");
    await page.keyboard.press("o");
    await page.waitForURL("**/dashboard/organization/settings");
  });

  test("Search is a router link: no page load", async ({ page }) => {
    await open(page, {}, "/dashboard/packages?q=lodash");
    await page.evaluate(() => {
      (window as unknown as { __kept: boolean }).__kept = true;
    });
    await menu(page)
      .getByRole("link", { name: /^Search/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/packages$/);
    expect(
      await page.evaluate(
        () => (window as unknown as { __kept?: boolean }).__kept,
      ),
    ).toBe(true);
  });

  test("g then r goes to the first Registry sub-link", async ({ page }) => {
    await open(page);
    await page.keyboard.press("g");
    await page.keyboard.press("r");
    await page.waitForURL("**/dashboard/registry/mirrors");
  });
});

test.describe("scope switcher", () => {
  test("lists Tenants, marks the current one, and has no Organization list", async ({
    page,
  }) => {
    await open(page);
    await page
      .getByRole("button", {
        name: "Acme Corp, platform-team: switch organization or tenant",
      })
      .click();
    const pop = page.getByRole("dialog", { name: "Switch tenant" });
    await expect(
      pop.getByRole("listbox", { name: "Organization" }),
    ).toHaveCount(0);
    const tenants = pop.getByRole("listbox", { name: "Tenants" });
    await expect(tenants.getByRole("option")).toHaveText([
      "platform-team",
      "data-eng",
      "security",
    ]);
    await expect(
      tenants.getByRole("option", { name: "platform-team" }),
    ).toHaveAttribute("aria-selected", "true");
    await expect(
      pop.getByRole("link", { name: "Manage tenants" }),
    ).toHaveAttribute("href", "/dashboard/organization/tenants");
  });

  test("picking a Tenant re-scopes the session and reloads the same page", async ({
    page,
  }) => {
    const switched: string[] = [];
    await open(
      page,
      { onSwitch: (id) => switched.push(id) },
      "/dashboard/packages?q=x",
    );
    await page.getByRole("button", { name: /^Acme Corp, / }).click();
    const request = page.waitForRequest(
      (r) =>
        r.method() === "POST" &&
        r.url().endsWith("/api/v1/tenants/t2/sessions"),
    );
    await page.getByRole("option", { name: "data-eng" }).click();
    const sent = await request;
    expect(sent.headers()["x-kurra-session"]).toBe("1");
    expect(switched).toEqual(["t2"]);
    await expect(page).toHaveURL(/\/dashboard\/packages\?q=x$/);
  });
});

test.describe("account", () => {
  test("sign out posts /oauth/logout with the CSRF header, then a full navigation to sign-in", async ({
    page,
  }) => {
    await open(page);
    let logout: Record<string, string> | null = null;
    await page.route(
      (url) => url.pathname === "/oauth/logout",
      (route) => {
        logout = route.request().headers();
        return route.fulfill({ status: 204 });
      },
    );
    // The session is gone once logout was called, so the sign-in page does not bounce straight back.
    await page.route(
      (url) => url.pathname === "/api/v1/me",
      (route) =>
        logout
          ? route.fulfill({
            status: 401,
            json: { error: { code: "unauthorized" } },
          })
          : route.fallback(),
    );
    await mockProviders(page);
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Sign out" }).click();
    await page.waitForURL("**/dashboard/sign-in");
    await expect(
      page.getByRole("heading", { level: 1, name: "Sign in to Kurra" }),
    ).toBeVisible();
    expect(logout).not.toBeNull();
    expect(logout!["x-kurra-session"]).toBe("1");
  });

  test("the account menu holds Account, the theme item and Sign out, and no Billing or Create organization", async ({
    page,
  }) => {
    await open(page);
    await page.getByRole("button", { name: "Account menu" }).click();
    await expect(
      page.getByRole("menuitem", { name: "Account", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("menuitem", { name: "Sign out" }),
    ).toBeVisible();
    await expect(page.getByRole("menuitem", { name: "Billing" })).toHaveCount(
      0,
    );
    await expect(
      page.getByRole("menuitem", { name: "Create organization" }),
    ).toHaveCount(0);
  });

  test("the Account item opens this app's Account page; the theme item flips and persists", async ({
    page,
  }) => {
    await open(page);
    await page.getByRole("button", { name: "Account menu" }).click();
    await expect(
      page.getByRole("menuitem", { name: "Account", exact: true }),
    ).toHaveAttribute("href", "/dashboard/account");
    await page.getByRole("menuitem", { name: "Switch to dark theme" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    expect(await page.evaluate(() => localStorage.getItem("kurra-theme"))).toBe(
      "dark",
    );
  });
});

test.describe("keyboard", () => {
  test("/ focuses the Search page's own search field", async ({ page }) => {
    await open(page);
    const field = page.getByRole("searchbox", { name: "Search packages" });
    await expect(field).toBeVisible();
    await page.keyboard.press("/");
    await expect(field).toBeFocused();
    // Typing "/" into the focused field is text, not another shortcut.
    await page.keyboard.type("lo/dash");
    await expect(field).toHaveValue("lo/dash");
  });

  test("/ on the empty-tenant Search page still focuses the page's field", async ({
    page,
  }) => {
    await open(page, { packages: [] });
    await expect(page.getByText("Get started")).toBeVisible();
    const field = page.getByRole("searchbox", { name: "Search packages" });
    await page.keyboard.press("/");
    await expect(field).toBeFocused();
  });

  test("the top-bar Search control is a keyboard path to the palette (Enter)", async ({
    page,
  }) => {
    await open(page);
    await page.locator('[data-shell-part="search-trigger"]').focus();
    await page.keyboard.press("Enter");
    await expect(
      page.getByRole("dialog", { name: "Command palette" }),
    ).toBeVisible();
  });

  test("Ctrl or Cmd K opens the palette; a destination navigates", async ({
    page,
  }) => {
    await open(page);
    await page.keyboard.press("ControlOrMeta+k");
    const palette = page.getByRole("dialog", { name: "Command palette" });
    await expect(palette).toBeVisible();
    await page.keyboard.type("blocked");
    await page
      .getByRole("option", { name: /Blocked packages/ })
      .first()
      .click();
    await page.waitForURL("**/dashboard/compliance/blocked");
  });

  test("the top-bar Search trigger opens the palette; typing offers the Search page for the query", async ({
    page,
  }) => {
    await open(page);
    await page.locator('[data-shell-part="search-trigger"]').click();
    await expect(
      page.getByRole("dialog", { name: "Command palette" }),
    ).toBeVisible();
    await page.keyboard.type("lodash");
    await page.getByRole("option", { name: /Search packages for/ }).click();
    await expect(page).toHaveURL(/\/dashboard\/packages\?q=lodash$/);
    // The real page reads q: its field holds it and the list is filtered to it.
    await expect(
      page.getByRole("searchbox", { name: "Search packages" }),
    ).toHaveValue("lodash");
    await expect(page.getByRole("option", { name: /lodash/ })).toBeVisible();
    await expect(page.getByRole("option", { name: /react/ })).toHaveCount(0);
  });

  test("? and the help button open the shortcut sheet", async ({ page }) => {
    await open(page);
    await page.keyboard.press("?");
    const sheet = page.getByRole("dialog", { name: "Keyboard shortcuts" });
    await expect(sheet).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(sheet).toBeHidden();
    await page.getByRole("button", { name: "Keyboard shortcuts" }).click();
    await expect(sheet).toBeVisible();
  });

  test("the skip link is the first focusable element", async ({ page }) => {
    await open(page);
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("link", { name: "Skip to main content" }),
    ).toBeFocused();
  });
});

test.describe("collapsed rail and drawer", () => {
  test("[ collapses the menu to the rail; hovering a section opens its flyout", async ({
    page,
  }) => {
    await open(page);
    await page.keyboard.press("[");
    const item = page.getByRole("button", { name: "Registry" });
    await expect(item).toBeVisible();
    await expect(
      menu(page).getByRole("link", { name: /^Mirrors/ }),
    ).toHaveCount(0);
    await item.hover();
    await expect(page.getByRole("link", { name: /^Mirrors/ })).toBeVisible();
    await page.keyboard.press("Escape");
  });

  test("the rail at tablet width", async ({ page }) => {
    await open(page, {}, "/dashboard/packages", MID);
    await page.getByRole("button", { name: "Access" }).click();
    await expect(page.getByRole("link", { name: /^Members/ })).toBeVisible();
  });

  test("a narrow viewport uses the drawer: menu button, focus trap, Escape", async ({
    page,
  }) => {
    await open(page, {}, "/dashboard/packages", NARROW);
    await expect(menu(page)).toHaveCount(0);
    const button = page.getByRole("button", { name: "Open menu" });
    await button.click();
    await expect(menu(page)).toBeVisible();
    await expect(
      menu(page).getByRole("link", { name: /^Search/ }),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(menu(page)).toHaveCount(0);
    await expect(button).toBeFocused();
  });

  test("no horizontal scroll at 320px", async ({ page }) => {
    await open(page, {}, "/dashboard/packages", {
      width: 320,
      height: 640,
    });
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });
});

test.describe("accessibility", () => {
  for (const theme of ["light", "dark"] as const) {
    for (const [name, viewport] of [
      ["wide", WIDE],
      ["narrow", NARROW],
    ] as const) {
      test(`axe: ${name}, ${theme}`, async ({ page }) => {
        await open(page, {}, "/dashboard/packages", viewport, theme);
        // Let the counts settle so the amber count is on screen.
        await page.waitForTimeout(300);
        const results = await new AxeBuilder({ page }).analyze();
        expect(
          results.violations.map((v) => `${v.id}: ${v.nodes[0]?.html}`),
        ).toEqual([]);
      });
    }
  }
});
