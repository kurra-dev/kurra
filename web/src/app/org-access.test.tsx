// Organization access through the whole app: the frame, the menu and the organization pages read the caller's
// organization keys from /me and never call an organization route without them.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { I18nProvider } from "@/lib/i18n";
import { renderWithProviders } from "@/test/render";
import { mockResizeObserver } from "@/test/resize-observer";

import type { Me } from "./lib/types";
import { createAppRouter } from "./router";

// The organization keys of each organization role; tenant roles hold none.
const VIEWER_KEYS = [
  "organizations:read",
  "org_tenants:read",
  "org_settings:read",
  "entitlements:read",
];
const AUDITOR_KEYS = [
  ...VIEWER_KEYS,
  "org_memberships:read",
  "sso_connections:read",
  "network_allowlist:read",
  "org_workload_identity:read",
  "org_audit:read",
];
const OWNER_KEYS = [
  ...AUDITOR_KEYS,
  "organizations:write",
  "org_tenants:write",
  "org_settings:write",
  "org_memberships:write",
];

// A tenant admin: every tenant key this test touches, no organization role.
const TENANT_ADMIN = [
  "artifacts:read",
  "registries:read",
  "governance:read",
  "settings:read",
  "settings:write",
  "users:read",
  "users:write",
];

const me = (permissions: string[]): Me => ({
  user_id: "u1",
  role: "admin",
  permissions,
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme Corp" },
  org_role: null,
  name: "Ada Lovelace",
});

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

// What each organization route needs, as the server checks it.
const ORG_ROUTES: [RegExp, string, () => unknown][] = [
  [
    /\/entitlements$/,
    "entitlements:read",
    () => ({ advanced_rbac: true, advisory_block: true }),
  ],
  [
    /\/tenants$/,
    "org_tenants:read",
    () => ({
      data: [
        {
          id: "t1",
          organization_id: "o1",
          name: "platform-team",
          settings: {},
        },
      ],
    }),
  ],
  [
    /\/members$/,
    "org_tenants:read",
    () => ({
      data: [
        {
          email: "ada@acme.test",
          tenants: [
            {
              tenant_id: "t1",
              tenant_name: "platform-team",
              user_id: "u1",
              role: "admin",
            },
          ],
        },
        {
          email: "bob@acme.test",
          tenants: [
            {
              tenant_id: "t1",
              tenant_name: "platform-team",
              user_id: "u2",
              role: "reader",
            },
          ],
        },
      ],
    }),
  ],
  [
    /\/memberships$/,
    "org_memberships:read",
    () => ({
      data: [
        {
          user_id: "u1",
          role: "owner",
          organization_id: "o1",
          created_at: "2026-09-01T10:00:00Z",
        },
      ],
    }),
  ],
  [/\/settings$/, "org_settings:read", () => ({})],
  [
    /\/activity$/,
    "org_audit:read",
    () => ({
      data: [],
      meta: { has_more: false, available_actions: [], multi_filter: true },
    }),
  ],
];

const requested: string[] = [];

function stubBackend(caller: Me) {
  requested.length = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      requested.push(p);
      if (p === "/api/v1/me") return json(caller);
      if (p.endsWith("/tenants/mine"))
        return json({
          data: [{ id: "t1", organization_id: "o1", name: "platform-team" }],
        });
      if (p.startsWith("/api/v1/organizations/o1/")) {
        const route = ORG_ROUTES.find(([re]) => re.test(p));
        if (!route)
          return json({ error: { code: "not_found", message: p } }, 404);
        const [, key, body] = route;
        return caller.permissions.includes(key)
          ? json(body())
          : json({ error: { code: "forbidden", message: "forbidden" } }, 403);
      }
      if (p === "/api/v1/tenants/t1/settings")
        return json({ effective: {}, own: {} });
      return json({ data: [] });
    }),
  );
}

/** Organization routes the page asked for, other than the tenant switcher's own list. */
const orgCalls = () =>
  requested.filter(
    (p) =>
      p.startsWith("/api/v1/organizations/o1/") && !p.endsWith("/tenants/mine"),
  );

function renderAt(path: string) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const router = createAppRouter(
    client,
    createMemoryHistory({ initialEntries: [path] }),
  );
  return renderWithProviders(
    <I18nProvider locale="en" syncDocument={false}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nProvider>,
    { providers: false },
  );
}

const nav = () => screen.findAllByRole("navigation", { name: "Primary" });
const heading = (name: string | RegExp) =>
  screen.findByRole("heading", { name }, { timeout: 4000 });

beforeEach(() => {
  window.scrollTo = vi.fn();
  mockResizeObserver();
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
      takeRecords() {
        return [];
      }
    },
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("a tenant admin with no organization role", () => {
  it("gets a working frame with no Organization section, and no organization calls", async () => {
    stubBackend(me(TENANT_ADMIN));
    renderAt("/dashboard/packages");
    const [menu] = await nav();
    await within(menu!).findByRole("button", { name: /Registry/ });
    expect(
      within(menu!).queryByRole("button", { name: /Organization/ }),
    ).toBeNull();
    await waitFor(() =>
      expect(requested).toContain("/api/v1/organizations/o1/tenants/mine"),
    );
    expect(orgCalls()).toEqual([]);
    expect(requested).not.toContain("/api/v1/organizations");
  });

  it("Activity: the no-access state that says where organization access comes from, and no calls", async () => {
    stubBackend(me(TENANT_ADMIN));
    renderAt("/dashboard/organization/activity");
    await heading("You need access to view activity");
    expect(
      screen.getByText(/An organization owner can grant one/),
    ).toBeInTheDocument();
    expect(orgCalls()).toEqual([]);
  });

  it("Organization members: the no-access state, and no calls", async () => {
    stubBackend(me(TENANT_ADMIN));
    renderAt("/dashboard/organization/members");
    await heading("You need access to view organization members");
    expect(
      screen.getByText(/Organization access comes from an organization role/),
    ).toBeInTheDocument();
    expect(orgCalls()).toEqual([]);
  });

  it("Organization policies: the no-access state, and no calls", async () => {
    stubBackend(me(TENANT_ADMIN));
    renderAt("/dashboard/organization/policies");
    await heading("You need access to view organization policies");
    expect(
      screen.getByText(/An organization owner can grant one/),
    ).toBeInTheDocument();
    expect(orgCalls()).toEqual([]);
  });

  it("an old organization-level Policies link opens Organization > Policies", async () => {
    stubBackend(me(TENANT_ADMIN));
    renderAt("/dashboard/compliance/policies?level=organization");
    await heading("You need access to view organization policies");
    expect(orgCalls()).toEqual([]);
  });
});

describe("organization roles", () => {
  it("a viewer sees organization settings read-only", async () => {
    stubBackend(me([...TENANT_ADMIN, ...VIEWER_KEYS]));
    renderAt("/dashboard/organization/policies");
    await heading("Ecosystem access");
    const go = screen
      .getAllByText("Go access", { exact: true })
      .map((n) => n.closest("[data-setting]"))
      .find((n) => n !== null) as HTMLElement;
    expect(go).toHaveAttribute("data-unavailable");
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
    expect(orgCalls()).toContain("/api/v1/organizations/o1/settings");
    // Viewers hold no org_audit:read or org_memberships:read: those pages are never asked for.
    expect(orgCalls()).not.toContain("/api/v1/organizations/o1/activity");
    expect(orgCalls()).not.toContain("/api/v1/organizations/o1/memberships");
  });

  it("a viewer's menu has Tenants and Usage and plan, not Activity or Organization members", async () => {
    stubBackend(me([...TENANT_ADMIN, ...VIEWER_KEYS]));
    renderAt("/dashboard/packages");
    const [menu] = await nav();
    await within(menu!).findByRole("link", { name: /^Tenants/ });
    expect(within(menu!).queryByRole("link", { name: /^Activity/ })).toBeNull();
    expect(
      within(menu!).queryByRole("link", { name: /^Organization members/ }),
    ).toBeNull();
  });

  it("an auditor sees organization activity", async () => {
    stubBackend(me([...TENANT_ADMIN, ...AUDITOR_KEYS]));
    renderAt("/dashboard/organization/activity");
    await heading("Activity");
    await waitFor(() =>
      expect(orgCalls()).toContain("/api/v1/organizations/o1/activity"),
    );
    expect(screen.queryByText("You need access to view activity")).toBeNull();
  });

  it("an owner reaches Organization members from the menu and sees the roles", async () => {
    stubBackend(me([...TENANT_ADMIN, ...OWNER_KEYS]));
    renderAt("/dashboard/organization/members");
    await heading("Organization members");
    const [menu] = await nav();
    expect(
      within(menu!).getByRole("link", { name: /^Organization members/ }),
    ).toHaveAttribute("href", "/dashboard/organization/members");
    expect(await screen.findByText("ada@acme.test")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Grant role" }),
    ).not.toHaveAttribute("aria-disabled");
  });
});
