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
  tenant: { id: "t1", name: "platform-team", slug: "p" },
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

  it("localizes the empty and no-bucket states", async () => {
    stubRegistriesApi(
      world({
        registries: [],
        bucket: null,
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

  it("localizes the details panel, which only shows the registry", async () => {
    stubRegistriesApi(world({ reservations: [] }));
    search({ registry: "h-npm" });
    const drawer = await screen.findByRole("dialog");
    await waitFor(() =>
      expect(drawer.textContent).toMatch(/kurra\.example\.com|npm\/internal/),
    );
    expect(untranslatedText(drawer, { allow })).toEqual([]);
  });

  it("localizes the signing keys page", async () => {
    stubRegistriesApi(
      world({
        signingKeys: [
          {
            id: "k1",
            tenant_id: "t1",
            registry_id: "h-npm",
            key_type: "openpgp",
            label: "release",
            public_key: "",
            fingerprint: "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
            key_id: "CF4EC4E63970F1E1",
            algorithm: "RSA",
            bits: 4096,
            created_at_key: "2026-03-01T10:00:00Z",
            expires_at_key: null,
            added_by: "u1",
            added_at: "2026-03-01T10:00:00Z",
            revoked_at: null,
          },
        ],
      }),
    );
    const { container } = search({ edit: "h-npm", key: "k1" });
    await screen.findByText("release");
    // The keys are a section of the Edit page, below its form.
    const section = container
      .querySelector<HTMLElement>("#registry-signing-keys")
      ?.closest("section");
    expect(section).toBeTruthy();
    expect(
      untranslatedText(section!, {
        allow: [...allow, "release", "RSA 4096", "CF4EC4E63970F1E1"],
      }),
    ).toEqual([]);
  });

  const reserved = {
    id: "r1",
    tenant_id: "t1",
    registry_id: "h-npm",
    ecosystem: "npm",
    pattern: "@acme",
    normalized_pattern: "@acme",
    created_at: "2026-03-01T10:00:00Z",
    created_by: "u1",
    tenant_only: false,
  };

  it("localizes the reserved names section of the Edit page", async () => {
    stubRegistriesApi(world({ reservations: [reserved], signingKeys: [] }));
    const { container } = search({ edit: "h-npm" });
    await screen.findByText("@acme");
    const section = container
      .querySelector<HTMLElement>("#hosted-reservations")!
      .closest("section")!;
    expect(untranslatedText(section, { allow: [...allow, "@acme"] })).toEqual(
      [],
    );
  });

  it("localizes the dialog that reserves a name", async () => {
    stubRegistriesApi(world({ reservations: [], signingKeys: [] }));
    const { user, container } = search({ edit: "h-npm" });
    await waitFor(() =>
      expect(container.querySelector("#hosted-reservations")).not.toBeNull(),
    );
    const section = container
      .querySelector<HTMLElement>("#hosted-reservations")!
      .closest("section")!;
    // The button at the section's heading opens the dialog.
    await user.click(await within(section).findByRole("button"));
    const dialog = await screen.findByRole("dialog");
    expect(untranslatedText(dialog, { allow })).toEqual([]);
  });

  it("localizes the dialog that registers a signing key", async () => {
    stubRegistriesApi(world({ signingKeys: [] }));
    const { user, container } = search({ edit: "h-npm" });
    await waitFor(() =>
      expect(container.querySelector("#registry-signing-keys")).not.toBeNull(),
    );
    const section = container
      .querySelector<HTMLElement>("#registry-signing-keys")!
      .closest("section")!;
    // The button above the table, "Register key", opens the dialog.
    await user.click(
      await within(section).findByRole("button", { name: /ķēŷ/ }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(untranslatedText(dialog, { allow })).toEqual([]);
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
