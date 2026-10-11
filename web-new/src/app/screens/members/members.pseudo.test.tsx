import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { TenantUser } from "../../lib/types-members";
import type { RoleRecord } from "../../lib/types-roles";
import { Members } from "./members";
import type { MembersSearch } from "./members-state";

const AT = "2026-03-01T10:00:00Z";
const RECENT = new Date(Date.now() - 2 * 86_400_000).toISOString();

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "users:read",
    "users:write",
    "sessions:revoke",
    "tokens:read",
    "roles:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};

const member = (
  id: string,
  email: string,
  role: string,
  extra: Partial<TenantUser> = {},
): TenantUser => ({
  id,
  email,
  role,
  organization_id: "o1",
  created_at: AT,
  status: "active",
  token_count: 1,
  session_count: 1,
  last_active_at: RECENT,
  last_login_at: RECENT,
  auth_providers: ["github"],
  ...extra,
});

const role = (id: string, name: string, system: boolean): RoleRecord => ({
  id,
  name,
  is_system: system,
  permissions: [],
  created_at: AT,
  updated_at: AT,
});

// Fixture data: role names, display names, browser summaries and token names come from the server.
const ALLOW = [
  "platform-team",
  "Deploy bot",
  "Ada Lovelace",
  "Chrome on macOS",
  /^Tenant platform-team$/,
  /^ci-deploy \(/,
];

function stub(opts: { enhanced: boolean; invites?: boolean }) {
  const users = [
    member("u1", "ada@acme.test", "admin", {
      display_name: "Ada Lovelace",
      login: "ada-gh",
    }),
    member("u2", "bob@acme.test", "publisher"),
    member("u3", "cy@acme.test", "Deploy bot", {
      status: "pending",
      last_active_at: undefined,
      last_login_at: undefined,
      auth_providers: undefined,
    }),
  ];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://x");
      const method = init?.method ?? "GET";
      const p = url.pathname;
      if (p === "/api/v1/organizations/o1/entitlements")
        return json({
          custom_roles: true,
          max_members: opts.enhanced ? 10 : 0,
          member_count: opts.enhanced ? 3 : 0,
        });
      if (p === "/api/v1/tenants/t1/roles")
        return json({
          data: [
            role("r-admin", "admin", true),
            role("r-publisher", "publisher", true),
            role("r-reader", "reader", true),
            role("r-bot", "Deploy bot", false),
          ],
        });
      if (p === "/api/v1/tenants/t1/users" && method === "GET")
        return json({
          data: opts.enhanced
            ? users
            : users.map((u) => ({
                id: u.id,
                email: u.email,
                role: u.role,
                created_at: u.created_at,
                last_active_at: u.last_active_at,
              })),
          meta: opts.enhanced
            ? { total: users.length, has_more: false }
            : { has_more: false },
        });
      if (/\/users\/[^/]+\/sessions$/.test(p) && method === "GET")
        return json({
          data: [
            {
              id: "s1",
              created_at: AT,
              last_seen_at: RECENT,
              user_agent: "x",
              user_agent_summary: "Chrome on macOS",
              is_current: true,
            },
          ],
        });
      if (p === "/api/v1/tenants/t1/invites")
        return json(
          opts.invites === false
            ? []
            : [
                {
                  id: "i1",
                  tenant_id: "t1",
                  github_login: "octocat",
                  role: "publisher",
                  invited_by: "u1",
                  invited_by_email: "ada@acme.test",
                  expires_at: new Date(
                    Date.now() + 5 * 86_400_000,
                  ).toISOString(),
                  expired: false,
                  created_at: AT,
                },
                {
                  id: "i2",
                  tenant_id: "t1",
                  github_login: "old-login",
                  role: "reader",
                  expires_at: "2026-01-01T00:00:00Z",
                  expired: true,
                  created_at: AT,
                },
              ],
        );
      if (p === "/api/v1/tenants/t1/tokens")
        return json({
          data: [
            {
              id: "k1",
              name: "ci-deploy",
              role: "publisher",
              created_at: AT,
              created_by: "u2",
            },
          ],
          meta: { has_more: false },
        });
      return json({ error: { code: "not_found", message: "no" } }, 404);
    }),
  );
}

function renderPage(start: MembersSearch = {}, who: Me = me, locale = "en-XA") {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <Members
          search={start}
          rolesPath="/dashboard/access/rbac/roles"
          tokensPath="/dashboard/access/tokens"
          onSearchChange={() => undefined}
        />
      </AuthProvider>
    </QueryClientProvider>,
    { locale, toast: true },
  );
}

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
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
  toast.clear();
});

// The provider renders nothing until the en-XA catalogs (several hundred kilobytes) are imported, which the first test
// of the file pays for: well over findBy's default 1 second on a cold or busy run.
const slow = { timeout: 15_000 };
const SUITE = "Members under the pseudo-locale";

const loaded = async () => {
  await screen.findByText("bob@acme.test", undefined, slow);
};

describe(SUITE, { timeout: 20_000 }, () => {
  it("has no untranslated text in the list and the invites, on a newer server", async () => {
    stub({ enhanced: true });
    const { container } = renderPage();
    await loaded();
    await screen.findByText("octocat");
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the list, on an older server", async () => {
    stub({ enhanced: false });
    const { container } = renderPage();
    await loaded();
    await screen.findByText("octocat");
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the first-use state", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const p = new URL(input, "http://x").pathname;
        if (p.endsWith("/users"))
          return json({ data: [], meta: { has_more: false } });
        if (p.endsWith("/invites")) return json([]);
        if (p.endsWith("/roles")) return json({ data: [] });
        return json({ custom_roles: false });
      }),
    );
    const { container } = renderPage();
    await waitFor(
      () =>
        expect(
          container.querySelector('[data-variant="first-use"]'),
        ).not.toBeNull(),
      slow,
    );
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the no-permission state", async () => {
    stub({ enhanced: true });
    const { container } = renderPage(
      {},
      { ...me, permissions: ["tokens:read"] },
    );
    await waitFor(
      () =>
        expect(
          container.querySelector('[data-variant="no-permission"]'),
        ).not.toBeNull(),
      slow,
    );
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the error state", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const p = new URL(input, "http://x").pathname;
        if (p.endsWith("/invites"))
          return json({ error: { code: "internal_error", message: "x" } }, 500);
        if (p.endsWith("/users"))
          return json({ error: { code: "internal_error", message: "x" } }, 500);
        return json({ custom_roles: false });
      }),
    );
    const { container } = renderPage();
    // The list and the invites each fail, and each shows its own message and a retry.
    await waitFor(
      () =>
        expect(
          container.querySelectorAll('[role="alert"], [data-status="error"]')
            .length,
        ).toBeGreaterThan(0),
      slow,
    );
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the member drawer", async () => {
    stub({ enhanced: true });
    renderPage({ member: "u2" });
    const drawer = await screen.findByRole(
      "dialog",
      { name: /bob@acme.test/ },
      slow,
    );
    await within(drawer).findByText("Chrome on macOS");
    await within(drawer).findByText(/^ci-deploy \(/);
    expect(untranslatedText(drawer, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the drawer on an older server", async () => {
    stub({ enhanced: false });
    renderPage({ member: "u2" });
    const drawer = await screen.findByRole(
      "dialog",
      { name: /bob@acme.test/ },
      slow,
    );
    await within(drawer).findByText(/^ci-deploy \(/);
    expect(untranslatedText(drawer, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the add dialog, in both modes", async () => {
    stub({ enhanced: true });
    const { user } = renderPage({ new: "github" });
    const dialog = await screen.findByRole("dialog", undefined, slow);
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
    const radios = within(dialog).getAllByRole("radio");
    await user.click(radios[1]!);
    await within(dialog).findByRole("textbox");
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the change role dialog", async () => {
    stub({ enhanced: true });
    renderPage({ edit: "u2" });
    const dialog = await screen.findByRole("dialog", undefined, slow);
    await within(dialog).findByRole("combobox");
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the remove and revoke dialogs", async () => {
    stub({ enhanced: false });
    const { user } = renderPage({ member: "u2" });
    const drawer = await screen.findByRole(
      "dialog",
      { name: /bob@acme.test/ },
      slow,
    );
    const buttons = within(drawer).getAllByRole("button");
    // The drawer footer holds Remove member, Revoke sessions and Change role, in that order.
    const footer = buttons.filter(
      (b) => b.getAttribute("aria-haspopup") === "dialog",
    );
    await user.click(footer[0]!);
    const remove = await screen.findByRole("alertdialog");
    expect(untranslatedText(remove, { allow: ALLOW })).toEqual([]);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    await user.click(footer[1]!);
    const revoke = await screen.findByRole("alertdialog");
    expect(untranslatedText(revoke, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the revoke invite dialog", async () => {
    stub({ enhanced: true });
    const { user } = renderPage();
    await screen.findByText("octocat", undefined, slow);
    const row = screen
      .getByText("octocat")
      .closest("[role=row]") as HTMLElement;
    await user.click(within(row).getByRole("button"));
    await user.click(await screen.findByRole("menuitem"));
    const dialog = await screen.findByRole("alertdialog");
    expect(
      untranslatedText(dialog, { allow: [...ALLOW, /^octocat$/] }),
    ).toEqual([]);
  });
});
