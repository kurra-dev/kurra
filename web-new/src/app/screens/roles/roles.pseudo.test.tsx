import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { PermissionInfo, RoleRecord } from "../../lib/types-roles";
import { Roles } from "./roles";

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "roles:read",
    "roles:write",
    "users:read",
    "artifacts:read",
    "entitlements:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};

const CATALOG: PermissionInfo[] = [
  {
    key: "artifacts:read",
    description: "Browse cached packages",
    verb_class: "read",
    scope: "tenant",
    registry_scoped: false,
  },
  {
    key: "tokens:write",
    description: "Create tokens for others",
    verb_class: "write",
    scope: "tenant",
    registry_scoped: false,
  },
];
const at = "2026-03-01T10:00:00Z";
const role = (over: Partial<RoleRecord> & { id: string; name: string }) => ({
  is_system: false,
  permissions: [],
  created_at: at,
  updated_at: at,
  ...over,
});
const ROLES: RoleRecord[] = [
  role({
    id: "r-admin",
    name: "admin",
    is_system: true,
    permissions: ["artifacts:read", "tokens:write"],
  }),
  role({ id: "r-bot", name: "Deploy bot", permissions: ["artifacts:read"] }),
];

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

// Fixture data: role and tenant names, permission keys and their catalog sentences come from the server.
const ALLOW = [
  "platform-team",
  "Deploy bot",
  /^Tenant platform-team$/,
  "Browse cached packages",
  "Create tokens for others",
  /^Browse cached packages /,
  /^Create tokens for others /,
];

function stub(world: { entitled?: boolean } = {}) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p === "/api/v1/organizations/o1/entitlements")
        return json({ custom_roles: world.entitled ?? true });
      if (p === "/api/v1/permissions") return json({ data: CATALOG });
      if (p === "/api/v1/tenants/t1/users")
        return json({ data: [], meta: { has_more: false } });
      if (p === "/api/v1/tenants/t1/roles") return json({ data: ROLES });
      return json({}, 404);
    }),
  );
}

function renderRoles(search: Parameters<typeof Roles>[0]["search"] = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <Roles search={search} onSearchChange={() => undefined} />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA", toast: true },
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
afterEach(() => vi.unstubAllGlobals());

describe("Roles under the pseudo-locale", () => {
  it("has no untranslated text in the list and detail", async () => {
    stub();
    const { container } = renderRoles();
    await screen.findAllByRole("listbox");
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="role-detail"]'),
      ).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the plan-locked state", async () => {
    stub({ entitled: false });
    const { container } = renderRoles();
    await waitFor(() =>
      expect(container.querySelector('[data-variant="locked"]')).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the create form", async () => {
    stub();
    const { container } = renderRoles({ form: "new" });
    const form = await waitFor(() => {
      const el = document.querySelector('form[data-variant="page"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(within(form).getAllByRole("checkbox").length).toBeGreaterThan(0);
    // Cancel comes from the shared create and edit form, which is not migrated yet.
    expect(
      untranslatedText(container, { allow: [...ALLOW, "Cancel"] }),
    ).toEqual([]);
  });

  it("has no untranslated text in the delete confirmation", async () => {
    stub();
    const { container, user } = renderRoles({ role: "r-bot" });
    await screen.findAllByRole("listbox");
    const detail = await waitFor(() => {
      const el = container.querySelector('[data-slot="role-detail"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    // The menu and the dialog render in a portal, so they are checked from the document body.
    await user.click(
      detail.querySelector("button[aria-haspopup]") as HTMLElement,
    );
    const item = await screen.findByRole("menuitem");
    expect(untranslatedText(document.body, { allow: ALLOW })).toEqual([]);
    await user.click(item);
    const dialog = await screen.findByRole("alertdialog");
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
  });
});
