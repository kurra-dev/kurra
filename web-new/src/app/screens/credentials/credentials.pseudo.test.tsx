// Registry > Upstream credentials under the pseudo-locale: any English left in the page, drawer or dialogs bypassed the catalog.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import {
  AT,
  failure,
  reg,
  stubRegistriesApi,
  type RegistryWorld,
} from "../registry-common/registries-stub";
import { Credentials } from "./credentials";
import type { CredentialsSearch } from "./credentials-state";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["credentials:read", "credentials:write", "registries:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const nobody: Me = { ...admin, permissions: ["registries:read"] };

// Fixture data, the three type names and the sentence the server returns for a verification (English by design).
const allow = [
  /^(hub-login|ghcr-token|cargo-key|ci-bot|platform-team)$/,
  /^(Docker Hub|Corp npm|Old index)$/,
  /^(Basic|Bearer|Raw|npm|PyPI|Docker)$/,
  /^Docker Hub pulls$/,
  /^The upstream accepted the credential\.$/,
  // The filter menu is shared with another screen and has its own copy.
  /^Any$/,
];

const CREDS = [
  {
    id: "cr1",
    tenant_id: "t1",
    name: "hub-login",
    description: "Docker Hub pulls",
    scheme: "basic" as const,
    username: "ci-bot",
    created_at: AT,
    updated_at: AT,
    secret_rotated_at: AT,
    last_used_at: AT,
  },
  {
    id: "cr2",
    tenant_id: "t1",
    name: "ghcr-token",
    scheme: "bearer" as const,
    created_at: AT,
    updated_at: AT,
    secret_rotated_at: AT,
  },
  {
    id: "cr3",
    tenant_id: "t1",
    name: "cargo-key",
    scheme: "raw" as const,
    created_at: AT,
    updated_at: AT,
    secret_rotated_at: AT,
  },
];

const registries = () => [
  reg({
    id: "hub",
    ecosystem: "docker",
    display_name: "Docker Hub",
    slug: "hub",
    upstream_url: "https://registry-1.docker.io",
    upstream_credential_id: "cr1",
  }),
  reg({
    id: "corp",
    display_name: "Corp npm",
    slug: "corp",
    upstream_url: "https://npm.corp.example",
    upstream_credential_id: "cr1",
  }),
  reg({
    id: "old",
    ecosystem: "pypi",
    display_name: "Old index",
    slug: "old-index",
    upstream_url: "https://pypi.example.com",
    upstream_credential_id: "cr2",
    state: "removed",
    deleted_at: new Date(Date.now() - 2 * 86_400_000).toISOString(),
  }),
];

const world = (over: Partial<RegistryWorld> = {}): RegistryWorld => ({
  registries: registries(),
  credentials: CREDS.map((c) => ({ ...c })),
  credsNew: true,
  ...over,
});

function Harness({ me, start }: { me: Me; start: CredentialsSearch }) {
  const [search, setSearch] = useState<CredentialsSearch>(start);
  return (
    <AuthProvider me={me}>
      <Credentials
        search={search}
        mirrorsPath="/dashboard/registry/mirrors"
        onSearchChange={(patch) => setSearch((prev) => ({ ...prev, ...patch }))}
      />
    </AuthProvider>
  );
}

function renderPage(me: Me = admin, start: CredentialsSearch = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <Harness me={me} start={start} />
    </QueryClientProvider>,
    { toast: true, locale: "en-XA" },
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

const slot = (root: ParentNode, name: string) =>
  root.querySelector(`[data-slot="${name}"]`);

/** The details panel, once the mirrors that use the upstream credential have loaded. */
async function openDrawer(id: string, expectText: string) {
  const user = renderPage(admin, { credential: id }).user;
  const drawer = await screen.findByRole("dialog");
  await waitFor(() => expect(drawer).toHaveTextContent(expectText));
  return { user, drawer };
}

const footerButton = (drawer: HTMLElement, index: number) =>
  slot(drawer, "drawer-footer")!.querySelectorAll("button")[
    index
  ] as HTMLElement;

describe("upstream credentials under the pseudo-locale", () => {
  it("renders the list, toolbar and row text from the catalog", async () => {
    stubRegistriesApi(world());
    const { container } = renderPage();
    await waitFor(() => expect(container).toHaveTextContent("Corp npm"));
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the row menu from the catalog", async () => {
    stubRegistriesApi(world());
    const { user, container } = renderPage();
    await waitFor(() => expect(container).toHaveTextContent("Corp npm"));
    await user.click(
      container.querySelector(
        '[role=row] button[aria-haspopup="menu"]',
      ) as HTMLElement,
    );
    await screen.findByRole("menu");
    expect(untranslatedText(document.body, { allow })).toEqual([]);
  });

  it("renders the first-use empty state from the catalog", async () => {
    stubRegistriesApi(world({ credentials: [], registries: [] }));
    const { container } = renderPage();
    await waitFor(() => expect(slot(container, "empty-state")).not.toBeNull());
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the no-permission state from the catalog", async () => {
    stubRegistriesApi(world());
    const { container } = renderPage(nobody);
    await waitFor(() => expect(slot(container, "empty-state")).not.toBeNull());
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the load error from the catalog", async () => {
    stubRegistriesApi(world({ credsStatus: 500 }));
    const { container } = renderPage();
    await waitFor(() => expect(slot(container, "table-error")).not.toBeNull(), {
      timeout: 5000,
    });
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the details panel and a verification result from the catalog", async () => {
    stubRegistriesApi(world());
    const { user, drawer } = await openDrawer("cr1", "Corp npm");
    expect(untranslatedText(drawer, { allow })).toEqual([]);
    await user.click(
      slot(drawer, "credential-verify")!.querySelector(
        '[data-slot="button"]',
      ) as HTMLElement,
    );
    await waitFor(() =>
      expect(drawer).toHaveTextContent("The upstream accepted the credential."),
    );
    expect(untranslatedText(drawer, { allow })).toEqual([]);
  });

  it("renders a failed verification from the catalog", async () => {
    stubRegistriesApi(
      world({
        verifyAnswer: () => failure(404, "not_found", "raw server text"),
      }),
    );
    const { user, drawer } = await openDrawer("cr1", "Corp npm");
    const verify = slot(drawer, "credential-verify")!;
    await user.click(
      verify.querySelector('[data-slot="button"]') as HTMLElement,
    );
    await waitFor(() => expect(slot(verify, "inline-alert")).not.toBeNull());
    expect(drawer).not.toHaveTextContent("raw server text");
    expect(untranslatedText(drawer, { allow })).toEqual([]);
  });

  it("renders the add dialog from the catalog", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { new: "add" });
    const dialog = await screen.findByRole("dialog");
    expect(untranslatedText(dialog, { allow })).toEqual([]);
  });

  it("renders the add dialog errors from the catalog", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "add" });
    const dialog = await screen.findByRole("dialog");
    const submit = dialog.querySelector(
      '[data-slot="button"][data-variant="primary"]',
    ) as HTMLElement;
    await user.click(submit);
    await waitFor(() => expect(dialog.textContent).toMatch(/\p{L}/u));
    expect(untranslatedText(dialog, { allow })).toEqual([]);
  });

  it("renders the edit dialog from the catalog", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { edit: "cr2" });
    const dialog = await screen.findByRole("dialog");
    expect(untranslatedText(dialog, { allow })).toEqual([]);
  });

  it("renders the rotate dialog from the catalog", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { rotate: "cr1" });
    const dialog = await screen.findByRole("dialog");
    await waitFor(() => expect(dialog).toHaveTextContent("2"));
    expect(untranslatedText(dialog, { allow })).toEqual([]);
  });

  it("renders the delete confirmation from the catalog", async () => {
    stubRegistriesApi(world());
    const { user, drawer } = await openDrawer("cr3", "Raw");
    await user.click(footerButton(drawer, 0));
    const confirm = await screen.findByRole("alertdialog");
    expect(untranslatedText(confirm, { allow })).toEqual([]);
  });

  it("renders the blocked delete dialog from the catalog", async () => {
    stubRegistriesApi(world());
    const { user, drawer } = await openDrawer("cr1", "Corp npm");
    await user.click(footerButton(drawer, 0));
    const blocked = await waitFor(() => {
      const found = [...document.querySelectorAll("[role=dialog]")].filter(
        (d) => d !== drawer,
      );
      expect(found).toHaveLength(1);
      return found[0] as HTMLElement;
    });
    expect(untranslatedText(blocked, { allow })).toEqual([]);
  });
});
