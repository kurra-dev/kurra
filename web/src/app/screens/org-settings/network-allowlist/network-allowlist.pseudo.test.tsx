import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../../lib/auth";
import type { Me } from "../../../lib/types";
import { NetworkAllowlist } from "./network-allowlist";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "org_settings:read",
    "entitlements:read",
    "network_allowlist:read",
    "network_allowlist:write",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

// Fixture data and network values: shown as they are.
const ALLOW = [
  /^Acme$/,
  /^10\.20\.0\.0\/16$/,
  /^registry\.corp\.example$/,
  /^Ada Lovelace$/,
  /^Internal Artifactory$/,
];

function stub(entries: unknown[]) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p.endsWith("/entitlements"))
        return json({ edition: "enterprise", private_network_allowlist: true });
      if (p.endsWith("/network-allowlist"))
        return json({
          data: entries,
          meta: { total: entries.length, limit: 100 },
        });
      return json({ error: { code: "not_found", message: "no" } }, 404);
    }),
  );
}

function renderSection() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={owner}>
        <NetworkAllowlist
          sectionId="network-allowlist"
          onDirtyChange={() => {}}
          search={{}}
          onSearchChange={() => {}}
        />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA", toast: true },
  );
}

const entries = [
  {
    id: "e1",
    organization_id: "o1",
    prefix: "10.20.0.0/16",
    description: "Internal Artifactory",
    created_by: "u9",
    created_by_name: "Ada Lovelace",
    created_at: "2026-03-14T10:00:00Z",
  },
  {
    id: "e2",
    organization_id: "o1",
    prefix: "registry.corp.example",
    description: "",
    created_by: "",
    created_by_name: "",
    created_at: "2026-03-14T10:00:00Z",
  },
];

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
const SUITE = "Network allowlist under the pseudo-locale";

describe(SUITE, { timeout: 20_000 }, () => {
  it("has no untranslated text in the list", async () => {
    stub(entries);
    const { container } = renderSection();
    await screen.findByText(/10\.20\.0\.0\/16/, undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text when empty", async () => {
    stub([]);
    const { container } = renderSection();
    await screen.findByRole("table", undefined, slow);
    await screen.findAllByRole("button", undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the add dialog, with its errors", async () => {
    stub(entries);
    const { user, container } = renderSection();
    await screen.findByText(/10\.20\.0\.0\/16/, undefined, slow);
    await user.click(
      container.querySelector<HTMLElement>('[data-variant="primary"]')!,
    );
    const dialog = await screen.findByRole("dialog", undefined, slow);
    await user.type(within(dialog).getAllByRole("textbox")[0]!, "8.8.8.0/24");
    await user.click(
      within(dialog)
        .getAllByRole("button")
        .find((b) => b.getAttribute("type") === "submit")!,
    );
    await waitFor(() =>
      expect(within(dialog).getAllByRole("textbox")[0]).toHaveAttribute(
        "aria-invalid",
        "true",
      ),
    );
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the remove confirmation", async () => {
    stub(entries);
    const { user } = renderSection();
    const table = await screen.findByRole("table", undefined, slow);
    await screen.findByText(/10\.20\.0\.0\/16/, undefined, slow);
    await user.click(
      within(table).getAllByRole("button", {
        name: /^.*10\.20\.0\.0\/16$/,
      })[0]!,
    );
    await user.click(await screen.findByRole("menuitem"));
    const dialog = await screen.findByRole("alertdialog", undefined, slow);
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
  });
});
