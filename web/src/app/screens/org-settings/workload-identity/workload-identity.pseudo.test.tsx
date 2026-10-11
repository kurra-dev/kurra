import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../../lib/auth";
import type { Me } from "../../../lib/types";
import { WorkloadIdentity } from "./workload-identity";

const AT = "2026-09-01T10:00:00Z";
const ID = "11111111-aaaa-4aaa-8aaa-111111111111";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "workload_identity:read",
    "workload_identity:write",
    "service_principals:read",
    "service_principals:write",
    "org_settings:read",
    "artifacts:read",
    "npm:pull",
    "npm:publish",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

// Data the server sends, shown as it is: the platform's own names and fixture identifiers.
const ALLOW = [
  /^(Acme|o1|GitHub Actions|Repository|Ref|Environment|release)$/,
  /^(my-org\/api|platform-team|ada@acme\.test)$/,
];

const provider = {
  id: "github_actions",
  display_name: "GitHub Actions",
  issuer: "https://token.actions.githubusercontent.com",
  issuer_is_pattern: false,
  audience: "https://kurra.example",
  repository: {
    label: "Repository",
    claim: "repository",
    example: "my-org/my-repo",
  },
  ref: { label: "Ref", claim: "ref", example: "refs/heads/main" },
  environment: {
    label: "Environment",
    claim: "environment",
    example: "production",
  },
  immutable_ids: true,
  example_subject: "repo:my-org/my-repo:ref:refs/heads/main",
};
const policy = {
  id: ID,
  organization_id: "o1",
  provider: "github_actions",
  repository: "my-org/api",
  ref: "refs/heads/main",
  environment: "",
  tenant_id: "t1",
  tenant_name: "platform-team",
  service_principal_id: "sp1",
  service_principal_name: "release",
  service_principal_deleted: false,
  permissions: ["npm:pull"],
  registry_scope: "all",
  registry_ids: [],
  created_by: "u1",
  created_by_email: "ada@acme.test",
  created_at: AT,
  repository_id: "",
  repository_owner_id: "",
};

function stub(policies: unknown[] = [policy], listStatus = 200) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const p = new URL(input, "http://x").pathname;
      if (p.endsWith("/providers")) return json({ data: [provider] });
      if (p.endsWith("/trust-policies")) {
        if (listStatus !== 200)
          return json(
            { error: { code: "forbidden", message: "no" } },
            listStatus,
          );
        return json({
          data: policies,
          meta: { has_more: false, total: policies.length },
        });
      }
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
      if (p === "/api/v1/tenants/t1/service-principals")
        return json({
          data: [
            {
              id: "sp1",
              tenant_id: "t1",
              name: "release",
              role: "publisher",
              disabled: false,
              token_count: 0,
              created_at: AT,
              updated_at: AT,
            },
          ],
          meta: { has_more: false },
        });
      if (p.endsWith("/settings")) return json({});
      if (p.endsWith("/registries"))
        return json({ data: [], meta: { has_more: false } });
      return json({ error: { code: "not_found", message: "no" } }, 404);
    }),
  );
}

function renderSection(search: Record<string, string> = {}, who: Me = owner) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <WorkloadIdentity
          sectionId="workload-identity"
          onDirtyChange={() => {}}
          search={search}
          onSearchChange={() => {}}
        />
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
const SUITE = "Workload identity under the pseudo-locale";

describe(SUITE, { timeout: 20_000 }, () => {
  it("has no untranslated text in the ledger", async () => {
    stub();
    const { container } = renderSection();
    await screen.findByText("my-org/api", undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the empty state and the read-only state", async () => {
    stub([]);
    const first = renderSection();
    await screen.findAllByRole("button", undefined, slow);
    await screen.findByRole("table", undefined, slow);
    expect(untranslatedText(first.container, { allow: ALLOW })).toEqual([]);
    first.unmount();
    stub([]);
    const second = renderSection(
      {},
      { ...owner, permissions: ["workload_identity:read"] },
    );
    await screen.findByRole("table", undefined, slow);
    expect(untranslatedText(second.container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text when the list is refused", async () => {
    stub([], 403);
    const { container } = renderSection();
    await screen.findByRole("heading", undefined, slow);
    expect(untranslatedText(container, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the inspector", async () => {
    stub();
    renderSection({ wiPolicy: ID });
    const drawer = await screen.findByRole("dialog", undefined, slow);
    await screen.findByText(/https:\/\/kurra\.example/, undefined, slow);
    expect(untranslatedText(drawer, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the add form", async () => {
    stub();
    renderSection({ wiNew: "add" });
    const form = await screen.findByRole("dialog", undefined, slow);
    await screen.findAllByRole("combobox", undefined, slow);
    expect(untranslatedText(form, { allow: ALLOW })).toEqual([]);
  });

  it("has no untranslated text in the delete confirmation", async () => {
    stub();
    renderSection({ wiDelete: ID });
    const dialog = await screen.findByRole("alertdialog", undefined, slow);
    expect(untranslatedText(dialog, { allow: ALLOW })).toEqual([]);
  });
});
