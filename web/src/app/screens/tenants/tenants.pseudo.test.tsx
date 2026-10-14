import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { Tenants } from "./tenants";
import type { TenantsSearch } from "./tenants-state";
import { newWorld, stubTenantsApi, tenant } from "./tenants-stub";

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["org_tenants:read", "org_tenants:write", "entitlements:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

// Fixture data: tenant names, slugs, emails and the organization are shown as they are.
const ALLOW = [
  /@acme\.test$/,
  /^(platform-team|data-eng|security|legacy)(-0a1b2c3d)?$/,
  /^(Organization )?Acme$/,
  /^(platform-team|data-eng|security|legacy), (platform-team|data-eng|security|legacy)-0a1b2c3d$/,
];

function renderPage(start: TenantsSearch = {}, who: Me = owner) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <Tenants search={start} onSearchChange={() => undefined} />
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

// The provider renders nothing until the en-XA catalogs are imported, which the first test of the file pays for.
const slow = { timeout: 15_000 };
const SUITE = "Tenants under the pseudo-locale";

describe(SUITE, { timeout: 20_000 }, () => {
  it("has no untranslated text in the list, with the limit", async () => {
    stubTenantsApi(newWorld({ organizationMax: 5 }));
    const { container } = renderPage();
    await screen.findByText("data-eng", undefined, slow);
    await screen.findAllByText(/5/, undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the inspector", async () => {
    stubTenantsApi(newWorld({ organizationMax: 5 }));
    renderPage({ tenant: "t3" });
    await screen.findByRole("dialog", undefined, slow);
    await screen.findAllByText(/security-0a1b2c3d/, undefined, slow);
    expect(untranslatedText(document.body, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the add, rename and give access dialogs", async () => {
    stubTenantsApi(newWorld());
    const add = renderPage({ new: "add" });
    await screen.findByRole("dialog", undefined, slow);
    expect(untranslatedText(document.body, { allow: ALLOW })).toEqual([]);
    add.unmount();

    const rename = renderPage({ rename: "t2" });
    await screen.findByRole("dialog", undefined, slow);
    await screen.findByDisplayValue("data-eng", undefined, slow);
    expect(untranslatedText(document.body, { allow: ALLOW })).toEqual([]);
    rename.unmount();

    renderPage({ grant: "t2" });
    await screen.findByRole("dialog", undefined, slow);
    await screen.findByText("cy@acme.test", undefined, slow);
    expect(untranslatedText(document.body, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text for a purging tenant or in the purge dialog", async () => {
    const removed = tenant("t9", "legacy");
    stubTenantsApi(newWorld({ removed: [removed], purging: ["t9"] }));
    const drawer = renderPage({ tenant: "t9", removed: "show" });
    await screen.findByRole("dialog", undefined, slow);
    await screen.findAllByText(/legacy-0a1b2c3d/, undefined, slow);
    expect(untranslatedText(document.body, { allow: ALLOW })).toEqual([]);
    drawer.unmount();

    renderPage({ purge: "t9", removed: "show" });
    await screen.findByRole("alertdialog", undefined, slow);
    expect(untranslatedText(document.body, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the no-access state", async () => {
    stubTenantsApi(newWorld());
    const { container } = renderPage({}, { ...owner, permissions: [] });
    await screen.findByRole("heading", { level: 2 }, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });
});
