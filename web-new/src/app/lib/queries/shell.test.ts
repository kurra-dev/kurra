import { afterEach, describe, expect, it, vi } from "vitest";

import {
  entitlementsQuery,
  firstPageCount,
  planAllows,
  planLacks,
  planRoute,
  shellApi,
  shellCountQueries,
} from "./shell";

const page = (n: number, more = false) => ({
  data: Array.from({ length: n }, (_, i) => ({ id: String(i) })),
  meta: more ? { has_more: true, next_cursor: "c" } : { has_more: false },
});

describe("firstPageCount", () => {
  it("is the row count when the first page is the whole list", async () => {
    expect(await firstPageCount(async () => page(3))).toBe(3);
    expect(await firstPageCount(async () => page(0))).toBe(0);
  });

  it("is unknown (null) when there is more, and never follows the cursor", async () => {
    let calls = 0;
    const n = await firstPageCount(async () => {
      calls++;
      return page(200, true);
    });
    expect(n).toBeNull();
    expect(calls).toBe(1);
  });
});

const scope = { tenantId: "t1", orgId: "o1" };
const all = {
  permissions: [
    "registries:read",
    "credentials:read",
    "users:read",
    "tokens:read",
    "governance:read",
    "org_tenants:read",
  ],
  entitlements: { artifact_governance: true } as never,
};
const enabledOf = (q: ReturnType<typeof shellCountQueries>): string[] =>
  Object.entries(q)
    .filter(([, o]) => o.enabled)
    .map(([k]) => k);

describe("shellCountQueries", () => {
  it("shares web/'s query keys for lists the pages already load", () => {
    const q = shellCountQueries(scope, all, {
      sections: ["registry", "compliance", "organization"],
      attention: true,
    });
    expect(q.mirrors.queryKey).toEqual([
      "registries",
      "t1",
      "mirror",
      "active",
    ]);
    expect(q.hosted.queryKey).toEqual(["registries", "t1", "hosted", "active"]);
    expect(q.credentials.queryKey).toEqual(["credentials", "t1"]);
    // Under ["governance-overrides", tenant], so any governance write invalidates it (the count asks for the total only).
    expect(q.governance.queryKey).toEqual([
      "governance-overrides",
      "t1",
      "isolated-count",
    ]);
    expect(q.tenants.queryKey).toEqual(["org-tenants", "o1"]);
  });

  it("caches for five minutes and never refetches on focus", () => {
    const q = shellCountQueries(scope, all, {
      sections: ["registry", "access", "organization"],
      attention: true,
    });
    for (const o of Object.values(q)) {
      expect(o.staleTime).toBe(5 * 60 * 1000);
      expect(o.refetchOnWindowFocus).toBe(false);
    }
  });

  it("fetches only counts of visible sections", () => {
    expect(
      enabledOf(
        shellCountQueries(scope, all, {
          sections: ["access"],
          attention: true,
        }),
      ),
    ).toEqual(["members", "tokens", "governance"]);
    expect(
      enabledOf(
        shellCountQueries(scope, all, {
          sections: ["registry"],
          attention: false,
        }),
      ),
    ).toEqual(["mirrors", "hosted", "credentials"]);
  });

  it("fetches nothing while the menu is not showing (closed drawer)", () => {
    expect(
      enabledOf(
        shellCountQueries(scope, all, { sections: [], attention: false }),
      ),
    ).toEqual([]);
  });

  it("skips sources the caller may not read and governance without the entitlement", () => {
    expect(
      enabledOf(
        shellCountQueries(
          scope,
          { permissions: ["governance:read"] },
          {
            sections: ["registry", "access", "organization"],
            attention: true,
          },
        ),
      ),
    ).toEqual([]);
  });
});

describe("shellApi.governanceIsolated", () => {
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

  it("asks for one row of the isolated decision and trusts meta.total", async () => {
    const fn = answer({
      data: [row("quarantine")],
      meta: { total: 42, batch: true },
    });
    expect(await shellApi.governanceIsolated("t1")).toBe(42);
    expect(String(fn.mock.calls[0]![0])).toBe(
      "/api/v1/tenants/t1/artifacts/governance?decision=quarantine&limit=1",
    );
  });

  it("falls back to counting the whole list from a server that ignores the params", async () => {
    answer({ data: [row("quarantine"), row("block"), row("quarantine")] });
    expect(await shellApi.governanceIsolated("t1")).toBe(2);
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
