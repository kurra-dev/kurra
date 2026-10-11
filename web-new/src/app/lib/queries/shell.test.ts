import { afterEach, describe, expect, it, vi } from "vitest";

import {
  entitlementsQuery,
  planAllows,
  planLacks,
  planRoute,
  shellApi,
  shellCountQueries,
  tenantCountsKey,
  toShellCounts,
} from "./shell";

const scope = { tenantId: "t1", orgId: "o1" };
const all = {
  permissions: ["tenants:read", "org_tenants:read", "governance:read"],
  entitlements: { artifact_governance: true } as never,
};
const enabledOf = (q: ReturnType<typeof shellCountQueries>): string[] =>
  Object.entries(q)
    .filter(([, o]) => o.enabled)
    .map(([k]) => k);

describe("shellCountQueries", () => {
  it("asks the tenant for all its counts at once, and the organization for its tenant count", () => {
    const q = shellCountQueries(scope, all, {
      sections: ["registry", "access", "organization"],
    });
    expect(q.counts.queryKey).toEqual(tenantCountsKey("t1"));
    expect(q.counts.queryKey).toEqual(["tenant-counts", "t1"]);
    expect(q.tenants.queryKey).toEqual(["org-tenants", "o1"]);
  });

  it("caches for five minutes and never refetches on focus", () => {
    const q = shellCountQueries(scope, all, {
      sections: ["registry", "access", "organization"],
    });
    for (const o of Object.values(q)) {
      expect(o.staleTime).toBe(5 * 60 * 1000);
      expect(o.refetchOnWindowFocus).toBe(false);
    }
  });

  it("asks for the tenant's counts only while a section that shows them is visible", () => {
    for (const section of ["registry", "access"] as const) {
      expect(
        enabledOf(shellCountQueries(scope, all, { sections: [section] })),
      ).toEqual(["counts"]);
    }
    expect(
      enabledOf(shellCountQueries(scope, all, { sections: ["compliance"] })),
    ).toEqual([]);
    expect(
      enabledOf(shellCountQueries(scope, all, { sections: ["organization"] })),
    ).toEqual(["tenants"]);
  });

  it("fetches nothing while the menu is not showing (closed drawer)", () => {
    expect(enabledOf(shellCountQueries(scope, all, { sections: [] }))).toEqual(
      [],
    );
  });

  it("skips what the caller may not read", () => {
    expect(
      enabledOf(
        shellCountQueries(
          scope,
          { permissions: ["governance:read"] },
          { sections: ["registry", "access", "organization"] },
        ),
      ),
    ).toEqual([]);
  });

  it("reads the counts from the tenant's counts route", async () => {
    const fn = vi.fn<(url: string) => Promise<Response>>(
      async () =>
        new Response(JSON.stringify({ mirrors: 2 }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
    );
    vi.stubGlobal("fetch", fn);
    try {
      expect(await shellApi.counts("t1")).toEqual({ mirrors: 2 });
      expect(String(fn.mock.calls[0]![0])).toBe("/api/v1/tenants/t1/counts");
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("toShellCounts", () => {
  it("passes through what the server sent and leaves out what it did not", () => {
    expect(
      toShellCounts(
        { mirrors: 2, credentials: 3, members: 7, tokens: 4 },
        5,
        undefined,
      ),
    ).toEqual({
      mirrors: 2,
      hosted: undefined,
      credentials: 3,
      members: 7,
      tokens: 4,
      tenants: 5,
    });
    expect(toShellCounts(undefined, undefined, undefined)).toEqual({
      mirrors: undefined,
      hosted: undefined,
      credentials: undefined,
      members: undefined,
      tokens: undefined,
      tenants: undefined,
    });
  });

  it("shows no hosted count of zero on a plan without hosted registries (it would only be noise)", () => {
    expect(toShellCounts({ hosted: 0 }, undefined, undefined).hosted).toBe(
      undefined,
    );
    expect(
      toShellCounts({ hosted: 0 }, undefined, {
        hosted_registry: false,
      } as never).hosted,
    ).toBe(undefined);
    expect(
      toShellCounts({ hosted: 0 }, undefined, {
        hosted_registry: true,
      } as never).hosted,
    ).toBe(0);
    expect(toShellCounts({ hosted: 3 }, undefined, undefined).hosted).toBe(3);
  });
});

describe("shellApi.governance", () => {
  afterEach(() => vi.unstubAllGlobals());
  const answer = (body: unknown) => {
    const fn = vi.fn<(url: string) => Promise<Response>>(
      async () =>
        new Response(JSON.stringify(body), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
    );
    vi.stubGlobal("fetch", fn);
    return fn;
  };
  const row = (decision: string) => ({ ecosystem: "npm", name: "x", decision });

  it("reads the whole list when no decision is given", async () => {
    const fn = answer({ data: [row("block"), row("allow")] });
    expect((await shellApi.governance("t1")).data).toHaveLength(2);
    expect(String(fn.mock.calls[0]![0])).toBe(
      "/api/v1/tenants/t1/artifacts/governance",
    );
  });

  it("filters by decision on the server", async () => {
    const fn = answer({ data: [row("allow")] });
    await shellApi.governance("t1", "allow");
    expect(String(fn.mock.calls[0]![0])).toBe(
      "/api/v1/tenants/t1/artifacts/governance?decision=allow",
    );
  });
});

describe("plan checks", () => {
  const plan = { advanced_rbac: false, custom_roles: true } as never;

  it("planLacks: only a loaded plan without the feature; never while loading or unknown", () => {
    expect(planLacks(plan, "advanced_rbac")).toBe(true);
    expect(planLacks(plan, "custom_roles")).toBe(false);
    expect(planLacks(undefined, "advanced_rbac")).toBe(false);
    expect(planLacks(null, "advanced_rbac")).toBe(false);
  });

  it("planAllows: a licensed feature, or a plan unknown to a caller without an organization role", () => {
    expect(planAllows(plan, "custom_roles")).toBe(true);
    expect(planAllows(plan, "advanced_rbac")).toBe(false);
    expect(planAllows(null, "advanced_rbac")).toBe(true);
    expect(planAllows(undefined, "advanced_rbac")).toBe(false);
  });
});

describe("reading the plan", () => {
  afterEach(() => vi.unstubAllGlobals());
  const answer = (body: unknown, status = 200) => {
    const fn = vi.fn<(url: string) => Promise<Response>>(
      async () =>
        new Response(JSON.stringify(body), {
          status,
          headers: { "content-type": "application/json" },
        }),
    );
    vi.stubGlobal("fetch", fn);
    return fn;
  };
  const refusal = (code: string) => ({ error: { code, message: code } });
  const orgPlan = {
    max_tenants: 5,
    max_upstreams: 10,
    max_members: 25,
    member_count: 7,
    artifact_governance: true,
  };

  it("planRoute: the organization route with entitlements:read, else the tenant's view with tenants:read, else none", () => {
    expect(planRoute(["entitlements:read", "tenants:read"])).toBe(
      "organization",
    );
    expect(planRoute(["entitlements:read"])).toBe("organization");
    expect(planRoute(["tenants:read", "users:read"])).toBe("tenant");
    expect(planRoute(["users:read", "org_tenants:read"])).toBeNull();
    expect(planRoute([])).toBeNull();
  });

  it("the organization route keeps seats and max_tenants", async () => {
    const fn = answer(orgPlan);
    const q = entitlementsQuery("organization", "o1", "t1");
    expect(q.readable).toBe(true);
    expect(q.queryKey).toEqual(["entitlements", "o1"]);
    expect(await q.queryFn()).toEqual(orgPlan);
    expect(String(fn.mock.calls[0]![0])).toBe(
      "/api/v1/organizations/o1/entitlements",
    );
  });

  it("the tenant's view never carries seats or max_tenants, even if a server sent them", async () => {
    const fn = answer(orgPlan);
    const q = entitlementsQuery("tenant", "o1", "t1");
    expect(q.readable).toBe(true);
    // Under the organization's prefix, so a member change's ["entitlements"] invalidation reaches it too.
    expect(q.queryKey).toEqual(["entitlements", "o1", "tenant", "t1"]);
    expect(await q.queryFn()).toEqual({
      max_upstreams: 10,
      artifact_governance: true,
    });
    expect(String(fn.mock.calls[0]![0])).toBe(
      "/api/v1/tenants/t1/entitlements",
    );
  });

  it("a refused (403) or missing (404) tenant view is an unknown plan; any other failure stays an error", async () => {
    answer(refusal("forbidden"), 403);
    expect(await entitlementsQuery("tenant", "o1", "t1").queryFn()).toBeNull();
    answer(refusal("not_found"), 404);
    expect(await entitlementsQuery("tenant", "o1", "t1").queryFn()).toBeNull();
    answer(refusal("internal_error"), 500);
    await expect(
      entitlementsQuery("tenant", "o1", "t1").queryFn(),
    ).rejects.toMatchObject({ status: 500 });
  });

  it("with neither key nothing is requested and the plan is null", async () => {
    const fn = answer(orgPlan);
    const q = entitlementsQuery(null, "o1", "t1");
    expect(q.readable).toBe(false);
    expect(await q.queryFn()).toBeNull();
    expect(fn).not.toHaveBeenCalled();
  });
});
