import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../../lib/auth";
import type { Me } from "../../../lib/types";
import { Sso } from "./sso";

const AT = "2026-03-14T10:00:00Z";
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "org_tenants:read",
    "org_settings:read",
    "entitlements:read",
    "sso_connections:read",
    "sso_connections:write",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

const connection = {
  id: "c1",
  organization_id: "o1",
  protocol: "oidc",
  name: "Okta",
  enabled: true,
  status: "active",
  oidc_issuer: "https://idp.example.com",
  oidc_client_id: "client",
  oidc_scopes: ["openid", "groups"],
  has_client_secret: true,
  login_url: "https://kurra.example/sso/c1/login",
  callback_url: "https://kurra.example/sso/c1/oidc/callback",
  created_at: AT,
  updated_at: AT,
};

// Fixture data and protocol terms shown as they are.
const ALLOW = [
  /^Acme$/,
  /^Okta$/,
  /^c1$/,
  /^https?:\/\//,
  /^client$/,
  /^openid groups$/,
];

function stub(edition?: string) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p === "/api/v1/organizations/o1/entitlements" && edition)
        return json({ max_mirrors: 0, sso: true, edition });
      if (p.endsWith("/sso-connections") && edition)
        return json({ data: [{ ...connection, managed: true }] });
      if (p.endsWith("/org-role-rules"))
        return json({
          data: [{ attribute: "groups", value: "admins", org_role: "owner" }],
        });
      if (p.endsWith("/sso-connections")) return json({ data: [connection] });
      return json({ error: { code: "not_found", message: "no" } }, 404);
    }),
  );
}

function Harness({ initial }: { initial: Record<string, string> }) {
  const [search, setSearch] =
    useState<Record<string, string | undefined>>(initial);
  return (
    <Sso
      sectionId="sso"
      onDirtyChange={() => undefined}
      search={search}
      onSearchChange={(patch) => setSearch((prev) => ({ ...prev, ...patch }))}
    />
  );
}

function renderSso(initial: Record<string, string> = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={owner}>
        <Harness initial={initial} />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA", toast: true },
  );
}

beforeEach(() => {
  const observer = class {
    observe() {}
    unobserve() {}
    disconnect() {}
    takeRecords() {
      return [];
    }
  };
  vi.stubGlobal("ResizeObserver", observer);
  vi.stubGlobal("IntersectionObserver", observer);
});
afterEach(() => {
  vi.unstubAllGlobals();
});

// The provider renders nothing until the en-XA catalogs are imported, which the first test of the file pays for.
const slow = { timeout: 15_000 };

describe("Single sign-on under the pseudo-locale", { timeout: 20_000 }, () => {
  it("has no untranslated text in the list", async () => {
    stub();
    const { container } = renderSso();
    await screen.findByRole("table", undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the inspector", async () => {
    stub();
    renderSso({ sso: "c1" });
    const drawer = await screen.findByRole("dialog", undefined, slow);
    await within(drawer).findByText(connection.login_url, {}, slow);
    expect(untranslatedText(drawer, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text when the config file owns single sign-on", async () => {
    stub("enterprise");
    const { container } = renderSso({ sso: "c1" });
    const drawer = await screen.findByRole("dialog", undefined, slow);
    await within(drawer).findByText(connection.login_url, {}, slow);
    await within(drawer).findByRole("listitem", undefined, slow);
    await vi.waitFor(() =>
      expect(
        container.querySelector("[data-slot=sso-config-managed]"),
      ).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
    expect(untranslatedText(drawer, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the add dialogs", async () => {
    stub();
    renderSso({ ssoNew: "saml" });
    const dialog = await screen.findByRole("dialog", undefined, slow);
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
  });
});
