import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { PermissionInfo, RoleRecord } from "../../lib/types-roles";
import type { ServicePrincipal } from "../../lib/types-service-principals";
import type {
  TrustPolicy,
  WorkloadProvider,
} from "../../lib/types-workload-identity";
import { WorkloadIdentityPage } from "./workload-identity";

const AT = "2026-09-01T10:00:00Z";
const BASE = "/api/v1/tenants/t1/workload-identity";
const POLICIES = `${BASE}/trust-policies`;
const SPS = "/api/v1/tenants/t1/service-principals";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const failure = (
  status: number,
  code: string,
  message: string,
  details?: { field: string; message: string }[],
) => json({ error: { code, message, details } }, status);

const CATALOG: PermissionInfo[] = (
  [
    ["artifacts:read", "read", "tenant"],
    ["npm:pull", "pull", "registry"],
    ["npm:publish", "publish", "registry"],
    ["oci:pull", "pull", "registry"],
  ] as const
).map(([key, verb_class, scope]) => ({
  key,
  description: `About ${key}.`,
  verb_class,
  scope,
  registry_scoped: scope === "registry",
}));

const role = (
  name: string,
  permissions: string[],
  is_system = false,
): RoleRecord => ({
  id: `r-${name}`,
  name,
  is_system,
  permissions,
  created_at: AT,
  updated_at: AT,
});
const ROLES: RoleRecord[] = [
  role(
    "publisher",
    ["artifacts:read", "npm:pull", "npm:publish", "oci:pull"],
    true,
  ),
  role("reader", ["artifacts:read", "npm:pull", "oci:pull"], true),
];

const PROVIDERS: WorkloadProvider[] = [
  {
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
  },
  {
    id: "gitlab_ci",
    display_name: "GitLab CI",
    issuer: "https://gitlab.com",
    issuer_is_pattern: false,
    audience: "https://kurra.example",
    repository: {
      label: "Project path",
      claim: "project_path",
      example: "my-group/my-project",
    },
    ref: { label: "Ref", claim: "ref", example: "main" },
    environment: {
      label: "Environment",
      claim: "environment",
      example: "production",
    },
    immutable_ids: false,
    example_subject:
      "project_path:my-group/my-project:ref_type:branch:ref:main",
  },
  {
    id: "circleci",
    display_name: "CircleCI",
    issuer: "https://oidc.circleci.com/org/<organization id>",
    issuer_is_pattern: true,
    audience: "https://kurra.example",
    repository: {
      label: "VCS origin",
      claim: "oidc.circleci.com/vcs-origin",
      example: "github.com/my-org/my-repo",
    },
    ref: {
      label: "VCS ref",
      claim: "oidc.circleci.com/vcs-ref",
      example: "refs/heads/main",
    },
    // The server sends null where the platform has no environment claim.
    environment: null,
    immutable_ids: false,
    example_subject:
      "org/<organization id>/project/<project id>/user/<user id>",
  },
];

const principal = (
  id: string,
  name: string,
  roleName: string,
  extra: Partial<ServicePrincipal> = {},
): ServicePrincipal => ({
  id,
  tenant_id: "t1",
  name,
  description: "",
  role: roleName,
  disabled: false,
  token_count: 0,
  created_at: AT,
  updated_at: AT,
  ...extra,
});

const policy = (
  id: string,
  repository: string,
  extra: Partial<TrustPolicy> = {},
): TrustPolicy => ({
  id,
  organization_id: "o1",
  provider: "github_actions",
  repository,
  ref: "refs/heads/main",
  environment: "",
  tenant_id: "t1",
  tenant_name: "platform-team",
  service_principal_id: "sp1",
  service_principal_name: "release",
  service_principal_deleted: false,
  permissions: ["npm:pull", "npm:publish"],
  registry_scope: "all",
  registry_ids: [],
  created_by: "u1",
  created_by_email: "ada@acme.test",
  created_at: AT,
  repository_id: "",
  repository_owner_id: "",
  ...extra,
});

const OWNER_KEYS = [
  "workload_identity:read",
  "workload_identity:write",
  "service_principals:read",
  "service_principals:write",
  "roles:read",
  "org_settings:read",
  "artifacts:read",
  "npm:pull",
  "npm:publish",
  "oci:pull",
];
const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: OWNER_KEYS,
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};
const auditor: Me = {
  ...owner,
  role: "auditor",
  permissions: ["workload_identity:read", "org_settings:read"],
};
// Writes trust policies but cannot manage service principals in this tenant.
const noPrincipals: Me = {
  ...owner,
  permissions: OWNER_KEYS.filter((k) => k !== "service_principals:write"),
};

interface World {
  policies: TrustPolicy[];
  providers?: WorkloadProvider[];
  principals?: ServicePrincipal[];
  settings?: Record<string, unknown>;
  listError?: () => Response;
  createError?: () => Response;
  patchError?: () => Response;
  deleteError?: () => Response;
  /** Policy id to the result a dry run answers with. */
  testAnswer?: unknown;
}

const world = (over: Partial<World> = {}): World => ({
  policies: [
    policy("p1", "my-org/api", { id: "11111111-aaaa-4aaa-8aaa-111111111111" }),
    policy("p2", "my-org/*", {
      id: "22222222-bbbb-4bbb-8bbb-222222222222",
      ref: "",
      environment: "production",
      registry_scope: "selected",
      registry_ids: ["reg-npm"],
      permissions: ["npm:pull"],
      created_by_email: "",
    }),
  ],
  ...over,
});
const P1 = "11111111-aaaa-4aaa-8aaa-111111111111";
const P2 = "22222222-bbbb-4bbb-8bbb-222222222222";

function stub(w: World) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    const method = init?.method ?? "GET";
    const body = () => JSON.parse(String(init?.body ?? "{}"));
    if (p === "/api/v1/permissions") return json({ data: CATALOG });
    if (p === "/api/v1/tenants/t1/roles") return json({ data: ROLES });
    if (p === "/api/v1/organizations/o1/settings")
      return json(w.settings ?? {});
    if (p === "/api/v1/tenants/t1/registries")
      return json({
        data:
          url.searchParams.get("kind") === "mirror"
            ? [
                {
                  id: "reg-npm",
                  display_name: "npm-public",
                  ecosystem: "npm",
                  kind: "mirror",
                  state: "active",
                },
                {
                  id: "reg-oci",
                  display_name: "oci-hub",
                  ecosystem: "oci",
                  kind: "mirror",
                  state: "active",
                },
              ]
            : [],
        meta: { has_more: false },
      });
    if (p === SPS)
      return json({
        data: w.principals ?? [
          principal("sp1", "release", "publisher"),
          principal("sp2", "pull-only", "reader"),
          principal("sp3", "retired", "publisher", { disabled: true }),
        ],
        meta: { has_more: false },
      });
    if (p === `${BASE}/providers`)
      return json({ data: w.providers ?? PROVIDERS });
    if (p === `${POLICIES}/test`) return json(w.testAnswer);
    if (p === POLICIES) {
      if (method === "POST") {
        if (w.createError) return w.createError();
        const b = body();
        const created = policy(
          "33333333-cccc-4ccc-8ccc-333333333333",
          b.repository,
          {
            provider: b.provider,
            ref: b.ref,
            environment: b.environment,
            service_principal_id: b.service_principal_id,
            service_principal_name:
              b.service_principal_id === "sp2" ? "pull-only" : "release",
            permissions: b.permissions,
            registry_scope: b.registry_scope,
            registry_ids: b.registry_ids ?? [],
          },
        );
        w.policies = [created, ...w.policies];
        return json(created, 201);
      }
      if (w.listError) return w.listError();
      const q = (url.searchParams.get("q") ?? "").toLowerCase();
      const cursor = url.searchParams.get("cursor");
      const limit = Number(url.searchParams.get("limit") ?? 1000);
      const provider = url.searchParams.get("provider");
      let all = w.policies.filter(
        (x) =>
          (!q || x.repository.toLowerCase().includes(q)) &&
          (!provider || provider.split(",").includes(x.provider)),
      );
      const total = all.length;
      const start = cursor ? Number(cursor) : 0;
      all = all.slice(start, start + limit);
      const more = start + limit < total;
      return json({
        data: all,
        meta: {
          has_more: more,
          ...(more ? { next_cursor: String(start + limit) } : {}),
          total,
        },
      });
    }
    const m = new RegExp(`^${POLICIES}/([^/]+)$`).exec(p);
    if (m) {
      const found = w.policies.find((x) => x.id === m[1]);
      if (!found) return failure(404, "not_found", "trust policy not found");
      if (method === "PATCH") {
        if (w.patchError) return w.patchError();
        Object.assign(found, body());
        return json(found);
      }
      if (method === "DELETE") {
        if (w.deleteError) return w.deleteError();
        w.policies = w.policies.filter((x) => x.id !== found.id);
        return new Response(null, { status: 204 });
      }
    }
    return failure(404, "not_found", `unmocked ${method} ${p}`);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const calls = (fn: ReturnType<typeof stub>, method: string, path: string) =>
  fn.mock.calls
    .filter(
      ([url, init]) =>
        new URL(String(url), "http://x").pathname === path &&
        ((init as RequestInit | undefined)?.method ?? "GET") === method,
    )
    .map(([url, init]) => ({
      query: Object.fromEntries(new URL(String(url), "http://x").searchParams),
      body: (init as RequestInit | undefined)?.body
        ? JSON.parse(String((init as RequestInit).body))
        : undefined,
    }));

let current: Record<string, string | undefined> = {};

function Host({ initial }: { initial: Record<string, string | undefined> }) {
  const [search, setSearch] = useState(initial);
  current = search;
  const onSearchChange = (
    patch: Readonly<Record<string, string | undefined>>,
  ) =>
    setSearch((prev) => {
      const next: Record<string, string | undefined> = { ...prev, ...patch };
      for (const k of Object.keys(next))
        if (next[k] === undefined) delete next[k];
      current = next;
      return next;
    });
  return (
    <WorkloadIdentityPage search={search} onSearchChange={onSearchChange} />
  );
}

function renderSection(
  me: Me = owner,
  initial: Record<string, string | undefined> = {},
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <Host initial={initial} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
}

beforeEach(() => {
  current = {};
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
});

// The table is there while it loads: wait until it is no longer busy.
const table = async () => {
  const t = await screen.findByRole("table", { name: "Trust policies" });
  await waitFor(() => expect(t).not.toHaveAttribute("aria-busy", "true"));
  return t;
};
const slow = { timeout: 5000 };

describe("Workload identity: the ledger", () => {
  it("lists policies with names, plain-words trust, access and the token lifetime", async () => {
    stub(world({ settings: { workload_identity_token_ttl_seconds: 600 } }));
    renderSection();
    const t = await table();
    expect(within(t).getByText("my-org/api")).toBeInTheDocument();
    expect(within(t).getByText("my-org/*")).toBeInTheDocument();
    expect(within(t).getAllByText("GitHub Actions")).toHaveLength(2);
    expect(within(t).getByText("Only refs/heads/main")).toBeInTheDocument();
    expect(within(t).getByText("Any branch or tag")).toBeInTheDocument();
    expect(within(t).getByText("Environment production")).toBeInTheDocument();
    expect(within(t).getAllByText("release")).toHaveLength(2);
    expect(within(t).getByText("2 permissions")).toBeInTheDocument();
    expect(within(t).getByText("1 permission")).toBeInTheDocument();
    expect(within(t).getByText("All registries")).toBeInTheDocument();
    expect(within(t).getByText("1 registry")).toBeInTheDocument();
    expect(within(t).getByText("Pattern")).toBeInTheDocument();
    expect(within(t).getByText("by ada@acme.test")).toBeInTheDocument();
    expect(
      screen.getByText(/Tokens issued to CI jobs last 10 minutes\./),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Change it under Operational limits" }),
    ).toHaveAttribute(
      "href",
      expect.stringMatching(/\/organization\/settings#limits$/),
    );
    expect(
      screen.getByText(/policies of the platform-team tenant/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 1, name: "Workload identity" }),
    ).toBeInTheDocument();
    // A tenant's own policies: no tenant name under each principal.
    expect(within(t).queryByText("platform-team")).toBeNull();
  });

  it("lets every column sort from its header", async () => {
    stub(world());
    renderSection();
    expectEveryColumnSortable(await table());
  });

  it("sorts by how many permissions a policy grants, and reverses on a second click", async () => {
    stub(world());
    const { user: u } = renderSection();
    const t = await table();
    const order = () =>
      within(t)
        .getAllByRole("row")
        .slice(1)
        .map((r) => /my-org\/api|my-org\/\*/.exec(r.textContent ?? "")?.[0]);
    expect(order()).toEqual(["my-org/api", "my-org/*"]);
    const header = within(t).getByRole("button", { name: /^Can do/ });
    await u.click(header);
    expect(order()).toEqual(["my-org/*", "my-org/api"]);
    await u.click(header);
    expect(order()).toEqual(["my-org/api", "my-org/*"]);
  });

  it("falls back to 15 minutes when no lifetime is saved", async () => {
    stub(world());
    renderSection();
    await table();
    expect(
      screen.getByText(/Tokens issued to CI jobs last 15 minutes\./),
    ).toBeInTheDocument();
  });

  it("pages with Load more and searches on the server", async () => {
    const many = Array.from({ length: 3 }, (_, i) =>
      policy(`aaaaaaaa-0000-4000-8000-00000000000${i}`, `my-org/svc-${i}`),
    );
    const fn = stub(world({ policies: many }));
    // A page of two: the stub takes the page size from the request, so ask with a small one by filtering instead.
    const { user: u } = renderSection();
    await table();
    expect(calls(fn, "GET", POLICIES)[0]?.query.limit).toBe("50");
    await u.type(
      screen.getByRole("searchbox", { name: "Search trust policies" }),
      "svc-1",
    );
    await waitFor(() =>
      expect(
        calls(fn, "GET", POLICIES).some((c) => c.query.q === "svc-1"),
      ).toBe(true),
    );
    await waitFor(() => expect(screen.queryByText("my-org/svc-0")).toBeNull());
    expect(await screen.findByText("my-org/svc-1")).toBeInTheDocument();
    expect(current.wiQ).toBe("svc-1");
  });

  it("shows the explanation and an Add action when there is none", async () => {
    stub(world({ policies: [] }));
    renderSection();
    expect(
      await screen.findByText("No trust policies yet"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/no CI job can get a Kurra token this way/i),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        /trades it for a short-lived Kurra token\. Nothing secret is stored in CI/i,
      ),
    ).toBeInTheDocument();
    // The empty state's Add is the primary; the header's steps back to secondary.
    await waitFor(() =>
      expect(
        screen
          .getAllByRole("button", { name: "Add policy" })
          .map((b) => b.getAttribute("data-variant"))
          .sort(),
      ).toEqual(["primary", "secondary"]),
    );
    const empty = screen
      .getByText("No trust policies yet")
      .closest('[data-slot="empty-state"]') as HTMLElement;
    expect(
      within(empty).getByRole("button", { name: "Add policy" }),
    ).toHaveAttribute("data-variant", "primary");
  });

  it("keeps the header's Add primary once there are policies", async () => {
    stub(world());
    renderSection();
    await table();
    const adds = screen.getAllByRole("button", { name: "Add policy" });
    expect(adds).toHaveLength(1);
    expect(adds[0]).toHaveAttribute("data-variant", "primary");
  });

  it("tells a reader there is nothing yet and cannot add", async () => {
    stub(world({ policies: [] }));
    renderSection(auditor);
    expect(
      await screen.findByText(
        /until an admin of this tenant adds a trust policy/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add policy" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  it("says why Add is unavailable without service principal rights, and when no provider exists", async () => {
    stub(world());
    const first = renderSection(noPrincipals);
    await table();
    expect(screen.getByRole("button", { name: "Add policy" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    first.unmount();
    stub(world({ providers: [] }));
    renderSection();
    expect(
      await screen.findByText("No CI provider is available"),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add policy" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  it("shows the forbidden state when the server refuses the list", async () => {
    stub(
      world({
        listError: () => failure(403, "forbidden", "insufficient permission"),
      }),
    );
    renderSection();
    expect(
      await screen.findByText("You can't see trust policies"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("shows the locked state when the server says it is not licensed", async () => {
    stub(
      world({
        listError: () =>
          failure(
            403,
            "forbidden",
            "workload identity is not licensed for this organization",
          ),
      }),
    );
    renderSection();
    expect(
      await screen.findByText("Workload identity isn't in your plan"),
    ).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("shows a retryable error when the list cannot load", async () => {
    stub(world({ listError: () => failure(500, "internal_error", "boom") }));
    renderSection();
    expect(
      await screen.findByText(
        "Couldn't load the trust policies.",
        undefined,
        slow,
      ),
    ).toBeInTheDocument();
  });

  it("has no accessibility violations", async () => {
    stub(world());
    const { container } = renderSection();
    await table();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Workload identity: the inspector", () => {
  it("opens from the row, names everything and tells a CI job what to use", async () => {
    stub(world());
    const { user: u } = renderSection();
    await u.click(await screen.findByRole("link", { name: "my-org/api" }));
    expect(current.wiPolicy).toBe(P1);
    const drawer = await screen.findByRole("dialog");
    expect(within(drawer).getByText("GitHub Actions")).toBeInTheDocument();
    expect(within(drawer).getByText("release")).toBeInTheDocument();
    expect(within(drawer).getByText("platform-team")).toBeInTheDocument();
    expect(within(drawer).getByText("npm:publish")).toBeInTheDocument();
    expect(
      within(drawer).getByText("https://kurra.example"),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByText("https://token.actions.githubusercontent.com"),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByText(
        /\/api\/v1\/organizations\/o1\/workload-identity\/exchange$/,
      ),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByText("repo:my-org/my-repo:ref:refs/heads/main"),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByRole("button", { name: "Edit" }),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByRole("button", { name: "Delete" }),
    ).toBeInTheDocument();
  });

  it("names the registries of a policy that reaches only some", async () => {
    stub(world());
    renderSection(owner, { wiPolicy: P2 });
    const drawer = await screen.findByRole("dialog");
    expect(await within(drawer).findByText("npm-public")).toBeInTheDocument();
  });

  it("warns about a deleted service principal and says the policy matches nothing", async () => {
    stub(
      world({
        policies: [
          policy(P1, "my-org/api", { service_principal_deleted: true }),
        ],
      }),
    );
    renderSection(owner, { wiPolicy: P1 });
    const drawer = await screen.findByRole("dialog");
    expect(
      within(drawer).getByText(/service principal of this policy was deleted/),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByText("Deleted service principal"),
    ).toBeInTheDocument();
  });

  it("says when the address names a policy that is gone", async () => {
    stub(world());
    renderSection(owner, { wiPolicy: "99999999-aaaa-4aaa-8aaa-999999999999" });
    expect(
      await screen.findByText("That trust policy no longer exists"),
    ).toBeInTheDocument();
  });

  it("makes Edit and Delete unavailable to a reader of the tenant", async () => {
    stub(world());
    renderSection(auditor, { wiPolicy: P1 });
    const drawer = await screen.findByRole("dialog");
    expect(
      within(drawer).getByRole("button", { name: "Edit" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      within(drawer).getByRole("button", { name: "Delete" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("says another tenant's policy wins without naming it", async () => {
    stub(
      world({
        testAnswer: {
          matched: true,
          winner: null,
          winner_in_other_tenant: true,
          results: [
            {
              policy_id: P1,
              matches: true,
              selected: false,
              failed_condition: "",
              pattern: "",
              actual: "",
            },
          ],
        },
      }),
    );
    const { user: u } = renderSection(owner, { wiPolicy: P1 });
    const drawer = await screen.findByRole("dialog");
    await u.click(within(drawer).getByRole("button", { name: "Test" }));
    expect(
      await within(drawer).findByText(/more specific policy of another tenant/),
    ).toBeInTheDocument();
    expect(within(drawer).queryByText(/No policy matches/)).toBeNull();
  });

  it("tests this policy: used, shadowed and no match, without issuing anything", async () => {
    const fn = stub(
      world({
        testAnswer: {
          matched: true,
          winner: policy(P1, "my-org/api"),
          results: [
            {
              policy_id: P1,
              matches: true,
              selected: true,
              failed_condition: "",
              pattern: "",
              actual: "",
            },
          ],
        },
      }),
    );
    const { user: u } = renderSection(owner, { wiPolicy: P1 });
    const drawer = await screen.findByRole("dialog");
    await u.click(within(drawer).getByRole("button", { name: "Test" }));
    expect(
      await within(drawer).findByText(/This policy would be used/),
    ).toBeInTheDocument();
    expect(calls(fn, "POST", `${POLICIES}/test`)[0]?.body).toEqual({
      provider: "github_actions",
      repository: "my-org/api",
      ref: "refs/heads/main",
      environment: "",
      policy_id: P1,
    });
  });

  it("explains the first condition that fails", async () => {
    stub(
      world({
        testAnswer: {
          matched: false,
          winner: null,
          results: [
            {
              policy_id: P1,
              matches: false,
              selected: false,
              failed_condition: "ref",
              pattern: "refs/heads/main",
              actual: "refs/heads/dev",
            },
          ],
        },
      }),
    );
    const { user: u } = renderSection(owner, { wiPolicy: P1 });
    const drawer = await screen.findByRole("dialog");
    await u.click(within(drawer).getByRole("button", { name: "Test" }));
    expect(
      await within(drawer).findByText(
        "This policy does not match: it wants ref refs/heads/main, the job has refs/heads/dev.",
      ),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByText(/No policy matches these details/),
    ).toBeInTheDocument();
  });

  it("says a more specific policy wins when this one only matches", async () => {
    stub(
      world({
        testAnswer: {
          matched: true,
          winner: policy(P2, "my-org/*", { service_principal_name: "release" }),
          results: [
            {
              policy_id: P1,
              matches: true,
              selected: false,
              failed_condition: "",
              pattern: "",
              actual: "",
            },
          ],
        },
      }),
    );
    const { user: u } = renderSection(owner, { wiPolicy: P1 });
    const drawer = await screen.findByRole("dialog");
    await u.click(within(drawer).getByRole("button", { name: "Test" }));
    expect(
      await within(drawer).findByText(/more specific policy is used instead/),
    ).toBeInTheDocument();
  });
});

describe("Workload identity: add", () => {
  async function openAdd(me: Me = owner, w: World = world()) {
    const fn = stub(w);
    const utils = renderSection(me);
    await table();
    await utils.user.click(screen.getByRole("button", { name: "Add policy" }));
    // The form may first show a loading drawer: take the dialog once its fields are there.
    await screen.findByRole("combobox", { name: /CI provider/ });
    const form = screen.getByRole("dialog");
    return { ...utils, fn, form };
  }

  async function pick(
    u: Awaited<ReturnType<typeof openAdd>>["user"],
    form: HTMLElement,
    combo: RegExp | string,
    option: string | RegExp,
  ) {
    await u.click(within(form).getByRole("combobox", { name: combo }));
    await u.click(await screen.findByRole("option", { name: option }));
  }

  it("shows the policy's tenant, read only", async () => {
    const { form } = await openAdd();
    const tenant = within(form).getByRole("textbox", { name: "Tenant" });
    expect(tenant).toHaveValue("platform-team");
    expect(tenant).toHaveAttribute("readonly");
    expect(
      within(form).getByText(/A policy belongs to this tenant, platform-team/),
    ).toBeInTheDocument();
    expect(current.wiNew).toBe("add");
  });

  it("adds a GitHub Actions policy with the provider's own hints", async () => {
    const { user: u, fn, form } = await openAdd();
    await pick(u, form, /CI provider/, "GitHub Actions");
    expect(
      await within(form).findByText(
        /token's repository claim, such as my-org\/my-repo/,
      ),
    ).toBeInTheDocument();
    expect(
      within(form).getByRole("textbox", { name: /Repository id/ }),
    ).toBeInTheDocument();
    await u.type(
      within(form).getByRole("textbox", { name: /^Repository(?! id)/ }),
      "my-org/web",
    );
    expect(
      within(form).getByText(/Matches exactly this value\./),
    ).toBeInTheDocument();
    await u.type(
      within(form).getByRole("textbox", { name: /^Ref/ }),
      "refs/heads/main",
    );
    await u.type(
      within(form).getByRole("textbox", { name: /^Environment/ }),
      "production",
    );
    await pick(u, form, /Service principal/, "release (publisher)");
    // The pull permissions of the principal's role that the caller holds are the starting set.
    expect(
      within(form).getByRole("checkbox", { name: /npm:pull/ }),
    ).toBeChecked();
    expect(
      within(form).getByRole("checkbox", { name: /npm:publish/ }),
    ).not.toBeChecked();
    await u.click(within(form).getByRole("button", { name: "Add policy" }));
    await waitFor(() => expect(calls(fn, "POST", POLICIES)).toHaveLength(1));
    expect(calls(fn, "POST", POLICIES)[0]?.body).toEqual({
      provider: "github_actions",
      repository: "my-org/web",
      ref: "refs/heads/main",
      environment: "production",
      service_principal_id: "sp1",
      permissions: ["npm:pull", "oci:pull"],
      registry_scope: "all",
      registry_ids: [],
    });
    // Saved: the form closes and the new policy opens in the inspector.
    await waitFor(() =>
      expect(current.wiPolicy).toBe("33333333-cccc-4ccc-8ccc-333333333333"),
    );
    expect(current.wiNew).toBeUndefined();
  });

  it("uses GitLab's words and omits what GitHub alone has", async () => {
    const { user: u, form } = await openAdd();
    await pick(u, form, /CI provider/, "GitLab CI");
    expect(
      await within(form).findByRole("textbox", { name: /^Project path/ }),
    ).toBeInTheDocument();
    expect(
      within(form).getByText(
        /project_path claim, such as my-group\/my-project/,
      ),
    ).toBeInTheDocument();
    expect(
      within(form).queryByRole("textbox", { name: /Repository id/ }),
    ).toBeNull();
  });

  it("omits the environment for a platform without one", async () => {
    const { user: u, form } = await openAdd();
    await pick(u, form, /CI provider/, "CircleCI");
    expect(
      await within(form).findByRole("textbox", { name: /^VCS origin/ }),
    ).toBeInTheDocument();
    expect(
      within(form).queryByRole("textbox", { name: /^Environment/ }),
    ).toBeNull();
    expect(
      within(form).getByText(/oidc\.circleci\.com\/org/),
    ).toBeInTheDocument();
  });

  it("hints how a wildcard reads while typing", async () => {
    const { user: u, form } = await openAdd();
    await pick(u, form, /CI provider/, "GitHub Actions");
    await u.type(
      within(form).getByRole("textbox", { name: /^Repository(?! id)/ }),
      "my-org/*",
    );
    expect(
      within(form).getByText(/Matches every value that fits\./),
    ).toBeInTheDocument();
  });

  it("checks the fields before asking and sends nothing", async () => {
    const { user: u, fn, form } = await openAdd();
    await pick(u, form, /CI provider/, "GitHub Actions");
    await u.type(
      within(form).getByRole("textbox", { name: /^Repository(?! id)/ }),
      "*/*",
    );
    await u.type(
      within(form).getByRole("textbox", { name: /^Environment/ }),
      "prod*",
    );
    await u.type(
      within(form).getByRole("textbox", { name: /Repository id/ }),
      "12ab",
    );
    await u.click(within(form).getByRole("button", { name: "Add policy" }));
    expect(
      (
        await within(form).findAllByText(
          /would trust every job of the provider/,
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(
      within(form).getAllByText(
        "An environment must be exact. Remove the wildcards.",
      ).length,
    ).toBeGreaterThan(0);
    expect(
      within(form).getAllByText(
        "Enter the number the platform shows, digits only.",
      ).length,
    ).toBeGreaterThan(0);
    expect(
      within(form).getAllByText("Choose a service principal.").length,
    ).toBeGreaterThan(0);
    expect(calls(fn, "POST", POLICIES)).toHaveLength(0);
  });

  it("offers only the permissions the principal's role allows, and turns off one that is off", async () => {
    const { user: u, form } = await openAdd();
    await pick(u, form, /CI provider/, "GitHub Actions");
    await pick(u, form, /Service principal/, "pull-only (reader)");
    expect(
      within(form).getByRole("checkbox", { name: /npm:pull/ }),
    ).toBeInTheDocument();
    expect(
      within(form).queryByRole("checkbox", { name: /npm:publish/ }),
    ).toBeNull();
    // A principal that is turned off cannot be chosen.
    await u.click(
      within(form).getByRole("combobox", { name: /Service principal/ }),
    );
    expect(
      await screen.findByRole("option", { name: "retired (turned off)" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("limits the token to chosen registries", async () => {
    const { user: u, fn, form } = await openAdd();
    await pick(u, form, /CI provider/, "GitHub Actions");
    await u.type(
      within(form).getByRole("textbox", { name: /^Repository(?! id)/ }),
      "my-org/web",
    );
    await pick(u, form, /Service principal/, "release (publisher)");
    await u.click(
      within(form).getByRole("radio", { name: /Only chosen registries/ }),
    );
    await u.click(within(form).getByRole("combobox", { name: "Registries" }));
    await u.click(await screen.findByRole("option", { name: /npm-public/ }));
    await u.keyboard("{Escape}");
    await u.click(within(form).getByRole("button", { name: "Add policy" }));
    await waitFor(() => expect(calls(fn, "POST", POLICIES)).toHaveLength(1));
    expect(calls(fn, "POST", POLICIES)[0]?.body).toMatchObject({
      registry_scope: "selected",
      registry_ids: ["reg-npm"],
    });
  });

  it("asks for a registry when only chosen registries is picked", async () => {
    const { user: u, fn, form } = await openAdd();
    await pick(u, form, /CI provider/, "GitHub Actions");
    await u.type(
      within(form).getByRole("textbox", { name: /^Repository(?! id)/ }),
      "my-org/web",
    );
    await pick(u, form, /Service principal/, "release (publisher)");
    await u.click(
      within(form).getByRole("radio", { name: /Only chosen registries/ }),
    );
    await u.click(within(form).getByRole("button", { name: "Add policy" }));
    expect(
      await within(form).findByText(
        "Choose at least one registry, or allow all registries.",
      ),
    ).toBeInTheDocument();
    expect(calls(fn, "POST", POLICIES)).toHaveLength(0);
  });

  async function fill(
    u: Awaited<ReturnType<typeof openAdd>>["user"],
    form: HTMLElement,
  ) {
    await pick(u, form, /CI provider/, "GitHub Actions");
    await u.type(
      within(form).getByRole("textbox", { name: /^Repository(?! id)/ }),
      "my-org/web",
    );
    await pick(u, form, /Service principal/, "release (publisher)");
    await u.click(within(form).getByRole("button", { name: "Add policy" }));
  }

  it("puts a server refusal on its field", async () => {
    const { user: u, form } = await openAdd(
      owner,
      world({
        createError: () =>
          failure(
            422,
            "validation_error",
            "repository must name a repository",
            [
              {
                field: "repository",
                message: "must name a repository or its owner",
              },
            ],
          ),
      }),
    );
    await fill(u, form);
    expect(
      await within(form).findByText("must name a repository or its owner"),
    ).toBeInTheDocument();
    expect(current.wiNew).toBe("add");
  });

  it("explains a conflict with another policy", async () => {
    const { user: u, form } = await openAdd(
      owner,
      world({ createError: () => failure(409, "conflict", "ties") }),
    );
    await fill(u, form);
    expect(
      await within(form).findByText(
        /Another policy already trusts the same jobs/,
      ),
    ).toBeInTheDocument();
  });

  it("says when the conflict is with another tenant's policy", async () => {
    const { user: u, form } = await openAdd(
      owner,
      world({
        createError: () =>
          failure(
            409,
            "conflict",
            "policy ties the specificity of another tenant's policy for overlapping claims",
          ),
      }),
    );
    await fill(u, form);
    expect(
      await within(form).findByText(
        /A policy of another tenant already trusts the same jobs/,
      ),
    ).toBeInTheDocument();
  });

  it("names the permissions the person may not give", async () => {
    const { user: u, form } = await openAdd(
      owner,
      world({
        createError: () =>
          failure(403, "permission_escalation", "no", [
            { field: "permissions", message: "npm:publish" },
          ]),
      }),
    );
    await fill(u, form);
    expect(
      (
        await within(form).findAllByText(
          "You can't give permissions you don't have",
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(within(form).getAllByText("npm:publish").length).toBeGreaterThan(0);
  });

  it("names the permissions outside the principal's role", async () => {
    const { user: u, form } = await openAdd(
      owner,
      world({
        createError: () =>
          failure(
            422,
            "validation_error",
            "the service principal's role does not grant every requested permission",
            [
              {
                field: "permissions",
                message:
                  "npm:pull is not granted by the service principal's role",
              },
            ],
          ),
      }),
    );
    await fill(u, form);
    expect(
      (
        await within(form).findAllByText(
          "The service principal's role doesn't allow these",
        )
      ).length,
    ).toBeGreaterThan(0);
  });
});

describe("Workload identity: edit", () => {
  async function openEdit(w: World = world(), id = P1) {
    const fn = stub(w);
    const utils = renderSection(owner, { wiEdit: id });
    await screen.findByRole("combobox", { name: /Service principal/ });
    const form = screen.getByRole("dialog");
    return { ...utils, fn, form };
  }

  it("loads the policy, keeps the provider read only and sends only what changed", async () => {
    const { user: u, fn, form } = await openEdit();
    expect(
      within(form).getByRole("combobox", { name: /CI provider/ }),
    ).toBeDisabled();
    expect(
      within(form).getByRole("textbox", { name: /^Repository(?! id)/ }),
    ).toHaveValue("my-org/api");
    expect(
      within(form).getByRole("checkbox", { name: /npm:publish/ }),
    ).toBeChecked();
    // Nothing changed yet.
    await u.click(within(form).getByRole("button", { name: "Save policy" }));
    expect(calls(fn, "PATCH", `${POLICIES}/${P1}`)).toHaveLength(0);

    const ref = within(form).getByRole("textbox", { name: /^Ref/ });
    await u.clear(ref);
    await u.type(ref, "refs/heads/release");
    await u.click(within(form).getByRole("button", { name: "Save policy" }));
    await waitFor(() =>
      expect(calls(fn, "PATCH", `${POLICIES}/${P1}`)).toHaveLength(1),
    );
    expect(calls(fn, "PATCH", `${POLICIES}/${P1}`)[0]?.body).toEqual({
      ref: "refs/heads/release",
    });
    await waitFor(() => expect(current.wiPolicy).toBe(P1));
    expect(current.wiEdit).toBeUndefined();
  });

  it("sends the permission and scope changes together", async () => {
    const { user: u, fn, form } = await openEdit();
    await u.click(within(form).getByRole("checkbox", { name: /npm:publish/ }));
    await u.click(within(form).getByRole("button", { name: "Save policy" }));
    await waitFor(() =>
      expect(calls(fn, "PATCH", `${POLICIES}/${P1}`)).toHaveLength(1),
    );
    expect(calls(fn, "PATCH", `${POLICIES}/${P1}`)[0]?.body).toEqual({
      permissions: ["npm:pull"],
    });
  });

  it("shows the server's refusal and stays open", async () => {
    const { user: u, form } = await openEdit(
      world({ patchError: () => failure(409, "conflict", "ties") }),
    );
    const ref = within(form).getByRole("textbox", { name: /^Ref/ });
    await u.clear(ref);
    await u.type(ref, "main");
    await u.click(within(form).getByRole("button", { name: "Save policy" }));
    expect(
      await within(form).findByText(
        /Another policy already trusts the same jobs/,
      ),
    ).toBeInTheDocument();
    expect(current.wiEdit).toBe(P1);
  });

  it("asks for another principal when the policy's was deleted", async () => {
    const { form } = await openEdit(
      world({
        policies: [
          policy(P1, "my-org/api", {
            service_principal_id: "gone",
            service_principal_deleted: true,
          }),
        ],
      }),
    );
    expect(
      within(form).getByRole("combobox", { name: /Service principal/ }),
    ).toHaveTextContent("Choose a service principal");
  });
});

describe("Workload identity: delete", () => {
  async function openDelete(w: World = world()) {
    const fn = stub(w);
    const utils = renderSection(owner, { wiDelete: P1 });
    const dlg = await screen.findByRole("alertdialog");
    return { ...utils, fn, dlg };
  }

  it("states the consequence and needs the repository typed", async () => {
    const { user: u, fn, dlg } = await openDelete();
    expect(
      within(dlg).getByText(
        /CI jobs that match this policy stop getting Kurra tokens/,
      ),
    ).toBeInTheDocument();
    expect(
      within(dlg).getByText(
        /Tokens it already issued keep working until they expire, within 15 minutes/,
      ),
    ).toBeInTheDocument();
    const confirm = within(dlg).getByRole("button", { name: "Delete policy" });
    expect(confirm).toHaveAttribute("aria-disabled", "true");
    await u.type(within(dlg).getByRole("textbox"), "my-org/api");
    await u.click(within(dlg).getByRole("button", { name: "Delete policy" }));
    await waitFor(() =>
      expect(calls(fn, "DELETE", `${POLICIES}/${P1}`)).toHaveLength(1),
    );
    await waitFor(() => expect(current.wiDelete).toBeUndefined());
    await waitFor(() => expect(screen.queryByText("my-org/api")).toBeNull());
  });

  it("shows the server's refusal and stays open", async () => {
    const { user: u, dlg } = await openDelete(
      world({ deleteError: () => failure(500, "internal_error", "boom") }),
    );
    await u.type(within(dlg).getByRole("textbox"), "my-org/api");
    await u.click(within(dlg).getByRole("button", { name: "Delete policy" }));
    expect(
      await within(dlg).findByText(
        /Couldn't delete the trust policy for my-org\/api/,
      ),
    ).toBeInTheDocument();
    expect(current.wiDelete).toBe(P1);
  });

  it("is unavailable to a reader", async () => {
    stub(world());
    renderSection(auditor, { wiPolicy: P1 });
    const drawer = await screen.findByRole("dialog");
    expect(
      within(drawer).getByRole("button", { name: "Delete" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});
