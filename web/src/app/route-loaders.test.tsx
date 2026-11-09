import { QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { act, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { I18nProvider } from "@/lib/i18n";
import { renderWithProviders } from "@/test/render";
import { mockResizeObserver } from "@/test/resize-observer";

import { createQueryClient } from "./lib/query-client";
import type { Me } from "./lib/types";
import { createAppRouter } from "./router";

// What the blocked packages page had asked of the API at the moment it first rendered.
const atFirstRender: { listRequests: number | null } = { listRequests: null };
let requests: string[] = [];
const listRequests = () =>
  requests.filter((u) => u.includes("/security/blocked-artifacts?")).length;

vi.mock("./screens/blocked-packages", async (original) => {
  const real = await original<typeof import("./screens/blocked-packages")>();
  return {
    ...real,
    BlockedPackages: (props: Parameters<typeof real.BlockedPackages>[0]) => {
      atFirstRender.listRequests ??= listRequests();
      return <real.BlockedPackages {...props} />;
    },
  };
});

// The same for the package browser.
const browserAtFirstRender: { listRequests: number | null } = {
  listRequests: null,
};
const packageListRequests = () =>
  requests.filter((u) => /\/tenants\/t1\/artifacts\?/.test(u)).length;

vi.mock("./screens/package-browser", async (original) => {
  const real = await original<typeof import("./screens/package-browser")>();
  return {
    ...real,
    PackageBrowser: (props: Parameters<typeof real.PackageBrowser>[0]) => {
      browserAtFirstRender.listRequests ??= packageListRequests();
      return <real.PackageBrowser {...props} />;
    },
  };
});

// What each of the other pages had asked of the API at the moment it first rendered: for every request the page's
// route is meant to start, how many matching requests had been made. A page that renders before its request is
// started sees 0 here.
const firstRender: Record<string, number[] | undefined> = {};
const seen = (id: string) => {
  firstRender[id] ??= (matchers[id] ?? []).map(requestCount);
};
const requestCount = (re: RegExp) => requests.filter((u) => re.test(u)).length;

vi.mock("./screens/members", async (original) => {
  const real = await original<typeof import("./screens/members")>();
  return {
    ...real,
    Members: (props: Parameters<typeof real.Members>[0]) => {
      seen("members");
      return <real.Members {...props} />;
    },
  };
});
vi.mock("./screens/activity", async (original) => {
  const real = await original<typeof import("./screens/activity")>();
  return {
    ...real,
    Activity: (props: Parameters<typeof real.Activity>[0]) => {
      seen("activity");
      return <real.Activity {...props} />;
    },
  };
});
vi.mock("./screens/jobs", async (original) => {
  const real = await original<typeof import("./screens/jobs")>();
  return {
    ...real,
    Jobs: (props: Parameters<typeof real.Jobs>[0]) => {
      seen("jobs");
      return <real.Jobs {...props} />;
    },
  };
});
vi.mock("./screens/org-members", async (original) => {
  const real = await original<typeof import("./screens/org-members")>();
  return {
    ...real,
    OrgMembers: (props: Parameters<typeof real.OrgMembers>[0]) => {
      seen("org-members");
      return <real.OrgMembers {...props} />;
    },
  };
});
vi.mock("./screens/tenants", async (original) => {
  const real = await original<typeof import("./screens/tenants")>();
  return {
    ...real,
    Tenants: (props: Parameters<typeof real.Tenants>[0]) => {
      seen("tenants");
      return <real.Tenants {...props} />;
    },
  };
});
vi.mock("./screens/mirrors", async (original) => {
  const real = await original<typeof import("./screens/mirrors")>();
  return {
    ...real,
    Mirrors: (props: Parameters<typeof real.Mirrors>[0]) => {
      seen("mirrors");
      return <real.Mirrors {...props} />;
    },
  };
});
vi.mock("./screens/hosted", async (original) => {
  const real = await original<typeof import("./screens/hosted")>();
  return {
    ...real,
    Hosted: (props: Parameters<typeof real.Hosted>[0]) => {
      seen("hosted");
      return <real.Hosted {...props} />;
    },
  };
});
vi.mock("./screens/credentials", async (original) => {
  const real = await original<typeof import("./screens/credentials")>();
  return {
    ...real,
    Credentials: (props: Parameters<typeof real.Credentials>[0]) => {
      seen("credentials");
      return <real.Credentials {...props} />;
    },
  };
});
vi.mock("./screens/service-principals", async (original) => {
  const real = await original<typeof import("./screens/service-principals")>();
  return {
    ...real,
    ServicePrincipals: (
      props: Parameters<typeof real.ServicePrincipals>[0],
    ) => {
      seen("service-principals");
      return <real.ServicePrincipals {...props} />;
    },
  };
});
vi.mock("./screens/security-advisories", async (original) => {
  const real = await original<typeof import("./screens/security-advisories")>();
  return {
    ...real,
    SecurityAdvisories: (
      props: Parameters<typeof real.SecurityAdvisories>[0],
    ) => {
      seen("advisories");
      return <real.SecurityAdvisories {...props} />;
    },
  };
});
vi.mock("./screens/policies", async (original) => {
  const real = await original<typeof import("./screens/policies")>();
  return {
    ...real,
    Policies: (props: Parameters<typeof real.Policies>[0]) => {
      seen("policies");
      return <real.Policies {...props} />;
    },
  };
});
vi.mock("./screens/storage", async (original) => {
  const real = await original<typeof import("./screens/storage")>();
  return {
    ...real,
    ObjectStorage: (props: Parameters<typeof real.ObjectStorage>[0]) => {
      seen("storage");
      return <real.ObjectStorage {...props} />;
    },
  };
});
vi.mock("./screens/org-settings", async (original) => {
  const real = await original<typeof import("./screens/org-settings")>();
  return {
    ...real,
    OrgSettings: (props: Parameters<typeof real.OrgSettings>[0]) => {
      seen("org-settings");
      return <real.OrgSettings {...props} />;
    },
  };
});
vi.mock("./screens/account", async (original) => {
  const real = await original<typeof import("./screens/account")>();
  return {
    ...real,
    Account: (props: Parameters<typeof real.Account>[0]) => {
      seen("account");
      return <real.Account {...props} />;
    },
  };
});

const baseMe: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["governance:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme Corp" },
  org_role: null,
  name: "Ada Lovelace",
};
let me: Me = baseMe;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const AT = "2026-10-01T00:00:00Z";
const empty = { data: [], meta: { has_more: false, total: 0 } };

function stubBackend(permissions = baseMe.permissions) {
  requests = [];
  me = { ...baseMe, permissions };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      requests.push(input);
      const p = new URL(input, "http://x").pathname;
      if (p === "/api/v1/me") return json(me);
      if (p === "/api/v1/tenants/t1/users") return json(empty);
      if (p === "/api/v1/organizations/o1/activity") {
        return json({
          data: [],
          meta: { has_more: false, available_actions: [] },
        });
      }
      if (p === "/api/v1/organizations/o1/jobs") {
        return json({
          data: [],
          meta: { has_more: false, limit: 50, scope: "organization" },
        });
      }
      if (p === "/api/v1/organizations/o1/memberships")
        return json({ data: [] });
      if (
        p === "/api/v1/organizations/o1/tenants" &&
        input.includes("limit=")
      ) {
        return json(empty);
      }
      if (p === "/api/v1/tenants/t1/registries") return json(empty);
      if (p === "/api/v1/tenants/t1/ever-hosted") return json(empty);
      if (p === "/api/v1/tenants/t1/upstream-credentials") return json(empty);
      if (p === "/api/v1/tenants/t1/service-principals") return json(empty);
      if (p === "/api/v1/tenants/t1/service-principals/sp1") {
        return json({
          id: "sp1",
          tenant_id: "t1",
          name: "release",
          description: "",
          role: "publisher",
          disabled: false,
          token_count: 0,
          created_at: AT,
          updated_at: AT,
        });
      }
      if (p === "/api/v1/tenants/t1/security/advisories") return json(empty);
      if (p === "/api/v1/tenants/t1/settings") {
        return json({ effective: {}, own: {} });
      }
      if (p === "/api/v1/organizations/o1/settings") return json({});
      if (p === "/api/v1/organizations/o1") {
        return json({ id: "o1", name: "Acme Corp", created_at: AT });
      }
      if (p === "/api/v1/tenants/t1/bucket") {
        return json({
          tenant_id: "t1",
          bucket: "acme-kurra",
          region: "eu-west-1",
          auth_mode: "static",
          access_key_id: "AKIAEXAMPLE",
          created_at: AT,
          can_presign: true,
          has_content: false,
        });
      }
      if (p === "/api/v1/me/tokens") return json({ data: [] });
      if (p === "/api/v1/me/sessions") return json({ data: [] });
      if (p === "/api/v1/me/invites") return json({ data: [] });
      if (p.endsWith("/tenants/mine")) {
        return json({
          data: [{ id: "t1", organization_id: "o1", name: "platform-team" }],
        });
      }
      if (p === "/api/v1/tenants/t1/artifacts") {
        return json({ data: [], meta: { has_more: false } });
      }
      if (p.endsWith("/security/blocked-artifacts/abc")) {
        return json({
          id: "abc",
          tenant_id: "t1",
          ecosystem: "npm",
          name: "left-pad",
          version: "1.0.0",
          gate: "advisory",
          status: "active",
          reasons: [],
          reference_ids: [],
          first_blocked_at: "2026-10-01T00:00:00Z",
          last_blocked_at: "2026-10-01T00:00:00Z",
          block_count: 1,
        });
      }
      if (p.endsWith("/security/blocked-artifacts")) {
        return json({ data: [], meta: { limit: 50, has_more: false } });
      }
      return json({ data: [] });
    }),
  );
}

function renderAt(path: string) {
  // The app's own client: its default freshness is what lets a page find the loader's request instead of repeating it.
  const client = createQueryClient();
  const router = createAppRouter(
    client,
    createMemoryHistory({ initialEntries: [path] }),
  );
  return renderWithProviders(
    <I18nProvider locale="en" syncDocument={false}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nProvider>,
    { providers: false },
  );
}

beforeEach(() => {
  for (const id of Object.keys(firstRender)) delete firstRender[id];
  atFirstRender.listRequests = null;
  browserAtFirstRender.listRequests = null;
  window.scrollTo = vi.fn();
  mockResizeObserver();
});
const realFetch = globalThis.fetch;
afterEach(() => {
  // Not vi.unstubAllGlobals(): that would also remove the observers the test setup stubs.
  globalThis.fetch = realFetch;
  vi.restoreAllMocks();
});

describe("route loaders", () => {
  it("blocked packages: the list is requested before the page renders, and the page does not ask again", async () => {
    stubBackend();
    renderAt("/dashboard/compliance/blocked");
    await screen.findByRole("heading", { level: 1, name: "Blocked packages" });
    await waitFor(() => expect(listRequests()).toBeGreaterThan(0));
    // The loader had already asked when the page first rendered.
    expect(atFirstRender.listRequests).toBe(1);
    // Give the page time to ask for itself; it finds the loader's request instead.
    await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
    expect(listRequests()).toBe(1);
  });

  it("blocked packages: opening an entry's drawer does not ask for the list again", async () => {
    stubBackend();
    renderAt("/dashboard/compliance/blocked?entry=abc");
    // The open drawer makes the rest of the page inert, so wait on the requests, not on the heading.
    await waitFor(() => expect(listRequests()).toBeGreaterThan(0));
    await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
    expect(listRequests()).toBe(1);
  });

  it.each([
    ["the landing page asks whether anything is cached", "/dashboard/packages"],
    ["a search asks for its results", "/dashboard/packages?q=left-pad"],
    [
      "a deep link to a package asks for its ecosystem's list",
      "/dashboard/packages?ecosystem=npm&name=left-pad",
    ],
  ])(
    "package browser: %s before the page renders, once",
    async (_name, path) => {
      stubBackend();
      renderAt(path);
      await waitFor(() => expect(packageListRequests()).toBeGreaterThan(0));
      await waitFor(() =>
        expect(browserAtFirstRender.listRequests).not.toBeNull(),
      );
      expect(browserAtFirstRender.listRequests).toBe(1);
      await act(() => new Promise((resolve) => setTimeout(resolve, 150)));
      expect(packageListRequests()).toBe(1);
    },
  );

  it("blocked packages: a view that is not the ledger starts no list request", async () => {
    stubBackend();
    renderAt("/dashboard/compliance/blocked?view=exceptions");
    await screen.findByRole("heading", { level: 1, name: "Blocked packages" });
    await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
    expect(listRequests()).toBe(0);
  });
});

interface Case {
  /** The screen's id in `firstRender`. */
  id: string;
  name: string;
  path: string;
  permissions: string[];
  /** One pattern per request the route starts; each is made exactly once. */
  requests: RegExp[];
}

const cases: Case[] = [
  {
    id: "members",
    name: "members: the list",
    path: "/dashboard/access/users",
    permissions: ["users:read"],
    requests: [/\/tenants\/t1\/users\?/],
  },
  {
    id: "members",
    name: "members: the list with the URL's filters",
    path: "/dashboard/access/users?q=ada&role=admin&activity=stale&sort=role&dir=desc",
    permissions: ["users:read"],
    requests: [/\/tenants\/t1\/users\?.*q=ada.*role=admin/],
  },
  {
    id: "members",
    name: "members: an open member drawer",
    path: "/dashboard/access/users?member=u2",
    permissions: ["users:read"],
    requests: [/\/tenants\/t1\/users\?/],
  },
  {
    id: "activity",
    name: "activity: the feed",
    path: "/dashboard/organization/activity",
    permissions: ["org_audit:read"],
    requests: [/\/organizations\/o1\/activity\?/],
  },
  {
    id: "activity",
    name: "activity: the feed with a filter and a page size",
    path: "/dashboard/organization/activity?action=tenant.create&limit=25",
    permissions: ["org_audit:read"],
    requests: [
      /\/organizations\/o1\/activity\?.*action=tenant\.create.*limit=25/,
    ],
  },
  {
    id: "jobs",
    name: "jobs: the list",
    path: "/dashboard/organization/jobs?state=discarded",
    permissions: ["org_jobs:read"],
    requests: [/\/organizations\/o1\/jobs\?.*state=discarded/],
  },
  {
    id: "jobs",
    name: "jobs: an open job drawer",
    path: "/dashboard/organization/jobs?job=42",
    permissions: ["org_jobs:read"],
    requests: [/\/organizations\/o1\/jobs\?/],
  },
  {
    id: "org-members",
    name: "organization members: the role holders",
    path: "/dashboard/organization/members",
    permissions: ["org_memberships:read"],
    requests: [/\/organizations\/o1\/memberships$/],
  },
  {
    id: "tenants",
    name: "tenants: the ledger",
    path: "/dashboard/organization/tenants",
    permissions: ["org_tenants:read"],
    requests: [/\/organizations\/o1\/tenants\?limit=200$/],
  },
  {
    id: "tenants",
    name: "tenants: the ledger with removed tenants shown",
    path: "/dashboard/organization/tenants?removed=show",
    permissions: ["org_tenants:read"],
    requests: [
      /\/organizations\/o1\/tenants\?limit=200$/,
      /\/organizations\/o1\/tenants\?limit=200&include_deleted=true$/,
    ],
  },
  {
    id: "mirrors",
    name: "mirrors: the active mirrors",
    path: "/dashboard/registry/mirrors",
    permissions: ["registries:read"],
    requests: [/\/tenants\/t1\/registries\?kind=mirror&state=active/],
  },
  {
    id: "mirrors",
    name: "mirrors: every state the URL shows",
    path: "/dashboard/registry/mirrors?state=active,removed",
    permissions: ["registries:read"],
    requests: [
      /\/tenants\/t1\/registries\?kind=mirror&state=active/,
      /\/tenants\/t1\/registries\?kind=mirror&state=removed/,
    ],
  },
  {
    id: "hosted",
    name: "hosted: the active registries",
    path: "/dashboard/registry/hosted",
    permissions: ["registries:read", "registries:admin"],
    requests: [/\/tenants\/t1\/registries\?kind=hosted&state=active/],
  },
  {
    id: "hosted",
    name: "hosted: the names tab",
    path: "/dashboard/registry/hosted?tab=names",
    permissions: ["registries:read", "registries:admin"],
    requests: [
      /\/tenants\/t1\/registries\?kind=hosted&state=active/,
      /\/tenants\/t1\/ever-hosted\?/,
    ],
  },
  {
    id: "credentials",
    name: "credentials: the first page of the ledger",
    path: "/dashboard/registry/credentials?q=npm",
    permissions: ["credentials:read"],
    requests: [/\/tenants\/t1\/upstream-credentials\?limit=200$/],
  },
  {
    id: "service-principals",
    name: "service principals: the list",
    path: "/dashboard/access/service-principals",
    permissions: ["service_principals:read"],
    requests: [/\/tenants\/t1\/service-principals\?/],
  },
  {
    id: "service-principals",
    name: "service principals: the one the URL opens",
    path: "/dashboard/access/service-principals?principal=sp1",
    permissions: ["service_principals:read"],
    requests: [/\/tenants\/t1\/service-principals\/sp1$/],
  },
  {
    id: "advisories",
    name: "security advisories: the list",
    path: "/dashboard/compliance/security?ecosystem=npm&min_severity=high",
    permissions: ["governance:read"],
    requests: [
      /\/tenants\/t1\/security\/advisories\?.*ecosystem=npm.*min_severity=high/,
    ],
  },
  {
    id: "policies",
    name: "policies: the tenant's settings and the organization's minimums",
    path: "/dashboard/compliance/policies",
    permissions: [
      "governance:read",
      "settings:read",
      "org_settings:read",
      "org_tenants:read",
    ],
    requests: [
      /\/tenants\/t1\/settings\?include=own$/,
      /\/organizations\/o1\/settings$/,
    ],
  },
  {
    id: "policies",
    name: "organization policies: the organization's and its tenants' settings",
    path: "/dashboard/organization/policies",
    permissions: ["org_settings:read", "org_tenants:read"],
    requests: [
      /\/organizations\/o1\/settings$/,
      /\/organizations\/o1\/tenants$/,
    ],
  },
  {
    id: "storage",
    name: "storage: the tenant's bucket",
    path: "/dashboard/registry/storage",
    permissions: ["bucket:read"],
    requests: [/\/tenants\/t1\/bucket$/],
  },
  {
    id: "org-settings",
    name: "organization settings: the record and the settings",
    path: "/dashboard/organization/settings",
    permissions: ["organizations:read", "org_settings:read"],
    requests: [/\/organizations\/o1$/, /\/organizations\/o1\/settings$/],
  },
  {
    id: "account",
    name: "account: invitations, tokens and sessions",
    path: "/dashboard/account",
    permissions: [],
    requests: [/\/me\/invites$/, /\/me\/tokens$/, /\/me\/sessions$/],
  },
  {
    id: "account",
    name: "account: the permission catalog of the create token page",
    path: "/dashboard/account?form=token",
    permissions: ["tokens:self"],
    requests: [/\/api\/v1\/permissions$/],
  },
];

const matchers: Record<string, RegExp[]> = {};
for (const c of cases) matchers[c.id] = c.requests;

describe("route loaders: first requests of the other pages", () => {
  it.each(cases)("$name: asked before the page renders, once", async (c) => {
    // Each case sets its own patterns: cases of one page differ in what they ask for.
    matchers[c.id] = c.requests;
    stubBackend(c.permissions);
    renderAt(c.path);
    await waitFor(() => expect(firstRender[c.id]).toBeDefined());
    expect(firstRender[c.id]).toEqual(c.requests.map(() => 1));
    // Give the page time to ask for itself; it finds the loader's requests instead.
    await act(() => new Promise((resolve) => setTimeout(resolve, 150)));
    expect(c.requests.map(requestCount)).toEqual(c.requests.map(() => 1));
  });

  it.each([
    ["members", "/dashboard/access/users", /\/tenants\/t1\/users\?/],
    [
      "activity",
      "/dashboard/organization/activity",
      /\/organizations\/o1\/activity\?/,
    ],
    ["jobs", "/dashboard/organization/jobs", /\/organizations\/o1\/jobs\?/],
    ["mirrors", "/dashboard/registry/mirrors", /\/tenants\/t1\/registries\?/],
    ["storage", "/dashboard/registry/storage", /\/tenants\/t1\/bucket$/],
  ])(
    "%s: without the permission to read, no request is started",
    async (id, path, re) => {
      matchers[id] = [re];
      stubBackend([]);
      renderAt(path);
      await waitFor(() => expect(firstRender[id]).toBeDefined());
      await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
      expect(requestCount(re)).toBe(0);
    },
  );
});
