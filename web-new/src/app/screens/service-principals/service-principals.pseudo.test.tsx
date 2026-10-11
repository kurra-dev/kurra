import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { ServicePrincipals } from "./service-principals";
import type { ServicePrincipalsSearch } from "./service-principals-state";

const AT = "2026-09-01T10:00:00Z";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "service_principals:read",
    "service_principals:write",
    "roles:read",
    "npm:pull",
    "npm:publish",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

// Fixture data: names, descriptions, ids, permission keys and the tenant name are shown as they are.
const ALLOW = [
  "platform-team",
  /^Tenant platform-team$/,
  "release",
  "nightly",
  "ci",
  "Publishes from main",
  "deploy-npm",
  /^sp\d$/,
  /^[a-z]+:[a-z_]+$/,
];

function stub() {
  const principal = (
    id: string,
    name: string,
    role: string,
    disabled = false,
  ) => ({
    id,
    tenant_id: "t1",
    name,
    role,
    disabled,
    token_count: id === "sp1" ? 1 : 0,
    created_at: AT,
    updated_at: AT,
    ...(id === "sp1" ? { description: "Publishes from main" } : {}),
  });
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p === "/api/v1/permissions")
        return json({
          data: [
            {
              key: "npm:pull",
              description: "x",
              verb_class: "pull",
              scope: "registry",
            },
            {
              key: "npm:publish",
              description: "x",
              verb_class: "publish",
              scope: "registry",
            },
          ],
        });
      if (p === "/api/v1/tenants/t1/roles")
        return json({
          data: [
            {
              id: "r1",
              name: "deploy-npm",
              is_system: false,
              permissions: ["npm:pull"],
              created_at: AT,
              updated_at: AT,
            },
          ],
        });
      if (p === "/api/v1/tenants/t1/registries")
        return json({ data: [], meta: { has_more: false } });
      if (p === "/api/v1/tenants/t1/service-principals")
        return json({
          data: [
            principal("sp1", "release", "publisher"),
            principal("sp2", "nightly", "reader", true),
          ],
          meta: { has_more: false },
        });
      if (p.endsWith("/sp1"))
        return json(principal("sp1", "release", "publisher"));
      if (p.endsWith("/sp2"))
        return json(principal("sp2", "nightly", "reader", true));
      if (p.endsWith("/sp1/tokens"))
        return json({
          data: [
            {
              id: "k1",
              tenant_id: "t1",
              name: "ci",
              role: "publisher",
              created_at: AT,
              scope: {
                permissions: ["npm:pull"],
                registry_scope: "all",
                registry_ids: [],
              },
            },
          ],
          meta: { has_more: false },
        });
      if (p.endsWith("/tokens"))
        return json({ data: [], meta: { has_more: false } });
      return json({ error: { code: "not_found", message: "no" } }, 404);
    }),
  );
}

function renderPage(start: ServicePrincipalsSearch = {}, who: Me = admin) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <ServicePrincipals search={start} onSearchChange={() => undefined} />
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
afterEach(() => {
  vi.unstubAllGlobals();
  toast.clear();
});

// The provider renders nothing until the en-XA catalogs (several hundred kilobytes) are imported, which the first test
// of the file pays for: well over findBy's default 1 second on a cold or busy run.
const slow = { timeout: 15_000 };
const SUITE = "Service principals under the pseudo-locale";

describe(SUITE, { timeout: 20_000 }, () => {
  it("has no untranslated text in the list", async () => {
    stub();
    const { container } = renderPage();
    await screen.findByText("nightly", undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the create dialog", async () => {
    stub();
    renderPage({ create: true });
    const dialog = await screen.findByRole("dialog", undefined, slow);
    await within(dialog).findByText("deploy-npm");
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text on a principal's page with its tokens", async () => {
    stub();
    const { container } = renderPage({ principal: "sp1" });
    await screen.findByText("ci", undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text on a turned off principal's page", async () => {
    stub();
    const { container } = renderPage({ principal: "sp2" });
    await screen.findByRole("heading", { level: 1, name: "nightly" }, slow);
    await screen.findByRole("table");
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text on the create token page", async () => {
    stub();
    const { container } = renderPage({ principal: "sp1", form: "token" });
    await screen.findByRole("checkbox", { name: /npm:pull/ }, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the no-access state", async () => {
    stub();
    const { container } = renderPage({}, { ...admin, permissions: [] });
    await screen.findByRole("heading", { level: 2 }, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });
});
