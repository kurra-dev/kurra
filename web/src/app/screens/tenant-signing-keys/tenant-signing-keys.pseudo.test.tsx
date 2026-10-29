import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import {
  AT,
  reg,
  stubRegistriesApi,
  type RegistryWorld,
} from "../registry-common/registries-stub";
import { TenantSigningKeys } from "./tenant-signing-keys";
import type { TenantSigningKeysSearch } from "./tenant-keys-state";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["registries:read", "registries:admin"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const reader: Me = { ...admin, permissions: ["registries:read"] };

const FINGERPRINT = "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1";

function world(over: Partial<RegistryWorld> = {}): RegistryWorld {
  const key = (id: string, registry: string, revoked: string | null) => ({
    id,
    tenant_id: "t1",
    registry_id: registry,
    key_type: "openpgp",
    label: "release",
    public_key: "",
    fingerprint: FINGERPRINT,
    key_id: "CF4EC4E63970F1E1",
    algorithm: "RSA",
    bits: 4096,
    created_at_key: AT,
    expires_at_key: null,
    added_by: "u1",
    added_at: AT,
    revoked_at: revoked,
  });
  return {
    registries: [
      reg({
        id: "h-maven",
        ecosystem: "maven",
        kind: "hosted",
        display_name: "Internal Maven",
      }),
      reg({ id: "m-apt", ecosystem: "apt", display_name: "Debian" }),
    ],
    signingKeys: [
      key("k1", "h-maven", null),
      key("k2", "m-apt", "2026-10-01T00:00:00Z"),
    ],
    ...over,
  };
}

// Fixture data is not copy: registry names, the key's name, id and fingerprint, and the algorithm.
const allow: (string | RegExp)[] = [
  "Internal Maven",
  "Debian",
  "platform-team",
  "release",
  "RSA 4096",
  "CF4EC4E63970F1E1",
  FINGERPRINT,
  /^Internal Maven, Maven$/,
  /^Debian, apt$/,
  "Maven",
  "apt",
  // Owned by other modules: the alert icon labels and the status text.
  /^(Information|Warning):$/,
];

function screenWith(me: Me, w: RegistryWorld, search: TenantSigningKeysSearch) {
  stubRegistriesApi(w);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <TenantSigningKeys search={search} onSearchChange={() => undefined} />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA" },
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

describe("Tenant signing keys under the pseudo-locale", () => {
  it("localizes the list", async () => {
    const { container } = screenWith(admin, world(), {});
    await screen.findByRole("table", {}, { timeout: 5000 });
    await screen.findByText("release", {}, { timeout: 5000 });
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("localizes the empty state", async () => {
    const { container } = screenWith(admin, world({ signingKeys: [] }), {});
    await screen.findByRole("table");
    await waitFor(() =>
      expect(container.querySelector("[data-slot=empty-state]")).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("localizes the search box, its chip and the no-match state", async () => {
    const { container } = screenWith(admin, world(), { q: "zzz" });
    await waitFor(
      () =>
        expect(
          container.querySelector("[data-slot=empty-state]"),
        ).not.toBeNull(),
      { timeout: 5000 },
    );
    expect(untranslatedText(container, { allow: [...allow, /zzz/] })).toEqual(
      [],
    );
  });

  it("localizes the drawer of a key", async () => {
    screenWith(admin, world(), { key: FINGERPRINT });
    const drawer = await screen.findByRole("dialog");
    await within(drawer).findByRole("list");
    expect(untranslatedText(drawer, { allow })).toEqual([]);
  });

  it("localizes the permission state", async () => {
    const { container } = screenWith(reader, world(), {});
    await waitFor(() =>
      expect(container.querySelector("[data-slot=empty-state]")).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });
});
