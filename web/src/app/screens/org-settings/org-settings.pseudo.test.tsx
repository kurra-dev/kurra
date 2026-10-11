import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { OrgSettings } from "./org-settings";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "organizations:read",
    "organizations:write",
    "org_settings:read",
    "org_settings:write",
    "entitlements:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

// Fixture data: the organization's name and id are shown as they are.
const ALLOW = [/^Acme$/, /^o1$/];

function stub(plan: Record<string, unknown> = {}) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p.endsWith("/entitlements"))
        return json({
          edition: "enterprise",
          workload_identity: true,
          ...plan,
        });
      if (p.endsWith("/settings"))
        return json({
          token_max_lifetime_days: 30,
          workload_identity_token_ttl_seconds: 600,
        });
      if (p === "/api/v1/organizations/o1")
        return json({
          id: "o1",
          name: "Acme",
          max_tenants: 0,
          max_members: 0,
          created_at: "2026-03-14T10:00:00Z",
        });
      return json({ error: { code: "not_found", message: "no" } }, 404);
    }),
  );
}

function renderPage(who: Me = owner) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <OrgSettings />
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

// The provider renders nothing until the en-XA catalogs are imported, which the first test of the file pays for.
const slow = { timeout: 15_000 };
const SUITE = "Organization settings under the pseudo-locale";

describe(SUITE, { timeout: 20_000 }, () => {
  it("has no untranslated text in the sections", async () => {
    stub();
    const { container } = renderPage();
    await screen.findByRole("textbox", undefined, slow);
    await screen.findAllByRole("textbox", undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text with the workload identity row locked", async () => {
    stub({ workload_identity: false });
    const { container } = renderPage();
    await screen.findAllByRole("textbox", undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the no-access state", async () => {
    stub();
    const { container } = renderPage({ ...owner, permissions: [] });
    await screen.findByRole("heading", { level: 2 }, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });
});
