import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import {
  reg,
  stubRegistriesApi,
  type RegistryWorld,
} from "../registry-common/registries-stub";
import { Hosted } from "./hosted";
import type { HostedSearch } from "./hosted-state";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "registries:read",
    "registries:admin",
    "registries:hard_delete",
    "bucket:read",
    "entitlements:read",
    "org_tenants:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const nobody: Me = { ...admin, permissions: ["artifacts:read"] };

const hosted = (over: Partial<Parameters<typeof reg>[0]> & { id: string }) =>
  reg({ kind: "hosted", strict_mode: true, ...over });

function world(over: Partial<RegistryWorld> = {}): RegistryWorld {
  return {
    registries: [
      hosted({
        id: "h-npm",
        ecosystem: "npm",
        display_name: "Internal npm",
        slug: "internal",
      }),
      hosted({
        id: "h-old",
        ecosystem: "pypi",
        display_name: "Old wheels",
        slug: "old-wheels",
        state: "removed",
        deleted_at: new Date(Date.now() - 3 * 86_400_000).toISOString(),
      }),
    ],
    everHosted: [
      {
        tenant_id: "t1",
        ecosystem: "npm",
        name: "@acme/ui",
        first_published_at: "2026-02-01T09:00:00Z",
        first_registry_id: "h-npm",
      },
    ],
    ...over,
  };
}

// Fixture data, package names and code samples are not copy. Text from the shared registry components is localized
// with that module, so it is allowed here until then.
const allow: (string | RegExp)[] = [
  "Internal npm",
  "Old wheels",
  "platform-team",
  /^Internal npm, npm$/,
  /^Old wheels, PyPI$/,
  /^@acme\/ui, npm$/,
  /^Actions for /,
  /^(npm|yarn|pnpm|twine|pip|mvn|dotnet|cargo|gem|docker|curl) /,
  /^Copy address of Internal npm$/,
  "PyPI",
  // Owned by other modules: the shared filter list, the alert icon labels, the status text and the client snippet tabs.
  "Any",
  "Active",
  /^(Information|Warning):$/,
  /^Removed\. \d+ days left to restore\.$/,
  /^(Configure|Publish|Install|Configure, code|Wrap lines|Wrap|More actions|Copy Configure)$/,
];

const search = (start: HostedSearch) => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={admin}>
        <Hosted
          search={start}
          onSearchChange={() => undefined}
          storageHref="/dashboard/registry/storage"
        />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA", toast: true },
  );
};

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

describe("Hosted under the pseudo-locale", () => {
  it("localizes the list, filters and storage notice", async () => {
    stubRegistriesApi(world({ bucket: "acme-kurra" }));
    const { container } = search({});
    await screen.findByRole("table");
    await screen.findByText("Internal npm");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("localizes the empty, locked and no-bucket states", async () => {
    stubRegistriesApi(
      world({
        registries: [],
        bucket: null,
        entitlements: { hosted_registry: false },
      }),
    );
    const { container } = search({});
    await screen.findByRole("table");
    await waitFor(() =>
      expect(container.querySelector("[data-slot=empty-state]")).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("localizes the delivery mode on the Create page, with storage that can't presign", async () => {
    stubRegistriesApi(
      world({
        bucketInfo: { can_presign: false },
        tenantSettings: { delivery_mode: "redirect" },
      }),
    );
    const { container } = search({ new: "npm" });
    const form = await waitFor(() => {
      const found = container.querySelector<HTMLElement>(
        'form[data-variant="page"]',
      );
      expect(found).not.toBeNull();
      return found!;
    });
    await waitFor(() =>
      expect(form.textContent).toMatch(/ĥàńĝ|ƥŕēśĩĝńēď|ũŕĺś/),
    );
    // The ecosystem choices the page lists are product names.
    expect(
      untranslatedText(container, {
        allow: [
          ...allow,
          "Maven",
          "NuGet",
          "Go",
          "Cargo",
          "RubyGems",
          "Composer",
          "Terraform",
          "Alpine (apk)",
        ],
      }),
    ).toEqual([]);
  });

  it("localizes the Edit page and the delivery fact in the drawer", async () => {
    stubRegistriesApi(
      world({
        registries: [
          hosted({
            id: "h-docker",
            ecosystem: "docker",
            display_name: "Internal npm",
            slug: "images",
            delivery: {
              mode: "redirect",
              source: "tenant",
              effective: "proxy",
              reason: "kurra can't presign.",
            },
          }),
        ],
      }),
    );
    const page = search({ edit: "h-docker" });
    await waitFor(() =>
      expect(
        page.container.querySelector('form[data-variant="page"]'),
      ).not.toBeNull(),
    );
    // The capability's warning is the server's own sentence, English only.
    expect(
      untranslatedText(page.container, {
        allow: [
          ...allow,
          "Clients must reach the storage endpoint for layers.",
        ],
      }),
    ).toEqual([]);
    page.unmount();
    const drawer = search({ registry: "h-docker" });
    const panel = await screen.findByRole("dialog");
    await waitFor(() =>
      expect(panel.textContent).toMatch(/kurra can't presign/),
    );
    expect(
      untranslatedText(drawer.container, {
        allow: [...allow, "kurra can't presign.", "Docker"],
      }),
    ).toEqual([]);
  });

  it("localizes the permission state", async () => {
    stubRegistriesApi(world());
    const client = new QueryClient();
    const { container } = renderWithProviders(
      <QueryClientProvider client={client}>
        <AuthProvider me={nobody}>
          <Hosted
            search={{}}
            onSearchChange={() => undefined}
            storageHref="/dashboard/registry/storage"
          />
        </AuthProvider>
      </QueryClientProvider>,
      { locale: "en-XA" },
    );
    await waitFor(() =>
      expect(container.querySelector("[data-slot=empty-state]")).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("localizes the details panel with reserved names", async () => {
    stubRegistriesApi(world({ reservations: [] }));
    search({ registry: "h-npm" });
    const drawer = await screen.findByRole("dialog");
    await waitFor(() =>
      expect(
        within(drawer).queryByText(/Loading/i) === null ||
          within(drawer).queryByRole("form") !== null,
      ).toBe(true),
    );
    await within(drawer).findByRole("form");
    expect(untranslatedText(drawer, { allow })).toEqual([]);
  });

  it("localizes the details panel of a removed registry", async () => {
    stubRegistriesApi(world());
    search({ registry: "h-old", state: "removed" });
    const drawer = await screen.findByRole("dialog");
    expect(untranslatedText(drawer, { allow })).toEqual([]);
  });

  it("localizes previously published names and the release dialog", async () => {
    stubRegistriesApi(world());
    const { container, user } = search({ tab: "names" });
    const table = await screen.findByRole("table");
    const row = await within(table).findByText("@acme/ui");
    expect(untranslatedText(container, { allow })).toEqual([]);
    await user.click(
      within(row.closest("[role=row]") as HTMLElement).getByRole("button", {
        name: /@acme\/ui/,
      }),
    );
    await user.click(await screen.findByRole("menuitem"));
    const dialog = await screen.findByRole("alertdialog");
    expect(untranslatedText(dialog, { allow })).toEqual([]);
  });
});
