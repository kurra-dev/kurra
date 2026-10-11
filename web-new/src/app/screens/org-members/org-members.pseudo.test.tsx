import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { OrgMembers } from "./org-members";
import type { OrgMembersSearch } from "./org-members-state";

const AT = "2026-09-01T10:00:00Z";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "org_memberships:read",
    "org_memberships:write",
    "org_tenants:read",
    "entitlements:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

// Fixture data: emails and tenant names are shown as they are.
const ALLOW = [
  /@acme\.test$/,
  "platform-team",
  "data-eng",
  /^Organization Acme$/,
];

function stub(advancedRbac = true) {
  const person = (email: string, id: string, tenant: string) => ({
    email,
    tenants: [
      { tenant_id: "t1", tenant_name: tenant, user_id: id, role: "admin" },
    ],
  });
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p.endsWith("/entitlements"))
        return json({ advanced_rbac: advancedRbac });
      if (p.endsWith("/members"))
        return json({
          data: [
            person("ada@acme.test", "u1", "platform-team"),
            person("bob@acme.test", "u2", "data-eng"),
            person("cy@acme.test", "u3", "platform-team"),
            person("dee@acme.test", "u4", "platform-team"),
          ],
        });
      if (p.endsWith("/memberships"))
        return json({
          data: [
            {
              user_id: "u1",
              role: "owner",
              organization_id: "o1",
              created_at: AT,
            },
            {
              user_id: "u2",
              role: "auditor",
              organization_id: "o1",
              created_at: AT,
            },
          ],
        });
      return json({ error: { code: "not_found", message: "no" } }, 404);
    }),
  );
}

function renderPage(start: OrgMembersSearch = {}, who: Me = owner) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <OrgMembers search={start} onSearchChange={() => undefined} />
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
});
afterEach(() => {
  vi.unstubAllGlobals();
  toast.clear();
});

// The provider renders nothing until the en-XA catalogs (several hundred kilobytes) are imported, which the first test
// of the file pays for: well over findBy's default 1 second on a cold or busy run.
const slow = { timeout: 15_000 };
const SUITE = "Organization members under the pseudo-locale";

describe(SUITE, { timeout: 20_000 }, () => {
  it("has no untranslated text in the list", async () => {
    stub();
    const { container } = renderPage();
    await screen.findByText("bob@acme.test", undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the grant dialog, with the plan note", async () => {
    stub(false);
    renderPage({ grant: true });
    await screen.findByRole("dialog", undefined, slow);
    await screen.findByText("cy@acme.test", undefined, slow);
    expect(untranslatedText(document.body, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the change dialog for the only owner", async () => {
    stub();
    renderPage({ edit: "u1" });
    await screen.findByRole("dialog", undefined, slow);
    expect(untranslatedText(document.body, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the no-access state", async () => {
    stub();
    const { container } = renderPage({}, { ...owner, permissions: [] });
    await screen.findByRole("heading", { level: 2 }, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });
});
