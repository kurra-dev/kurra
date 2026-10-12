import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { PackageBrowser, type PackageBrowserProps } from "./package-browser";

vi.mock("../package-detail", () => ({
  PackageDetailPane: () => null,
}));

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "registries:read",
    "service_principals:read",
    "bucket:read",
    "registries:admin",
    "service_principals:write",
    "org_tenants:read",
  ],
  tenant: { id: "t1", name: "Acme", slug: "acme", max_upstreams: 5 },
  organization: { id: "o1", name: "Org" },
  org_role: null,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

// Fixture data and the product names of ecosystems, none of which are translated. "Acme" is the tenant name.
const allow = [
  /^lodash$/,
  /^requests$/,
  /^Acme$/,
  /^(npm|PyPI|Maven|Go|Cargo|NuGet|Docker|Helm|Terraform|apt|Composer|RPM|RubyGems|Alpine apk)$/,
  /^ecosystem:\w+$/,
  // Screen reader prefix the list adds before a row, naming its ecosystem.
  /^[\w ]+:$/,
  // Ecosystem tile names that the tile component owns and spells with a parenthesis.
  /^Alpine \(apk\)$/,
  // Text from the search field, which is shared and has its own catalog.
  /^(Filters|Clear search|Remove ecosystem:\w+)$/,
];

function stubApi(
  world: { packages?: unknown[]; fail?: boolean; bucket404?: boolean } = {},
) {
  const { packages = [] } = world;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const url = new URL(input, "http://x");
      if (url.pathname.endsWith("/artifacts")) {
        return world.fail
          ? json({ error: { code: "internal_error", message: "boom" } }, 500)
          : json({ data: packages, meta: { has_more: false } });
      }
      if (url.pathname.endsWith("/registries"))
        return json({ data: [], meta: { has_more: false } });
      if (url.pathname.endsWith("/counts")) return json({ tokens: 0 });
      if (url.pathname.endsWith("/bucket"))
        return world.bucket404
          ? json({ error: { code: "not_found", message: "none" } }, 404)
          : json({ bucket: "b" });
      return json({}, 404);
    }),
  );
}

function renderBrowser(props: PackageBrowserProps = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <PackageBrowser {...props} />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA" },
  );
}

const rows = [
  {
    ecosystem: "npm",
    name: "lodash",
    version_count: 3,
    last_accessed_at: new Date().toISOString(),
    download_count: 1,
  },
  {
    ecosystem: "pypi",
    name: "requests",
    version_count: 1,
    last_accessed_at: new Date(Date.now() - 3 * 3_600_000).toISOString(),
    download_count: 1,
  },
];

afterEach(() => vi.unstubAllGlobals());

describe("package browser under the pseudo-locale", () => {
  it("renders the landing prompt and ecosystem choices from the catalog", async () => {
    stubApi({ packages: rows });
    const { container } = renderBrowser();
    await screen.findByRole("button", { name: /npm/ });
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders results, the count and the row text from the catalog", async () => {
    stubApi({ packages: rows });
    const { container } = renderBrowser({ query: "l ecosystem:npm" });
    await screen.findByRole("option", { name: /lodash/ });
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the no-results state from the catalog", async () => {
    stubApi({ packages: [] });
    const { container } = renderBrowser({ query: "nothing" });
    await vi.waitFor(() =>
      expect(
        container.querySelector('[data-slot="list-empty"]'),
      ).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the load error from the catalog", async () => {
    stubApi({ fail: true });
    const { container } = renderBrowser({ query: "x" });
    await vi.waitFor(
      () =>
        expect(
          container.querySelector('[data-slot="list-error"]'),
        ).not.toBeNull(),
      { timeout: 3000 },
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the missing bucket warning from the catalog", async () => {
    stubApi({ packages: [], bucket404: true });
    const { container } = renderBrowser();
    // Only the warning is checked: the checklist beside it belongs to a shared component.
    const warning = await vi.waitFor(() => {
      const found = container.querySelector('[data-slot="inline-alert"]');
      expect(found).not.toBeNull();
      return found!;
    });
    expect(untranslatedText(warning, { allow })).toEqual([]);
  });
});
