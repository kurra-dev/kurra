import { afterEach, describe, expect, it, vi } from "vitest";

import { countOrgTenants, listOrgTenants } from "./org-tenants-api";

const tenant = (id: string) => ({
  id,
  organization_id: "o1",
  name: id,
  slug: id,
  max_upstreams: 1,
  created_at: "2026-01-01T00:00:00Z",
});

const reply = (body: unknown) =>
  new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });

afterEach(() => vi.unstubAllGlobals());

describe("countOrgTenants", () => {
  it("uses meta.total in a single request, even above one page", async () => {
    const fetchSpy = vi.fn(async () =>
      reply({
        data: [tenant("a")],
        meta: { has_more: true, next_cursor: "c", total: 312 },
      }),
    );
    vi.stubGlobal("fetch", fetchSpy);
    await expect(countOrgTenants("o1")).resolves.toBe(312);
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(String((fetchSpy.mock.calls as unknown[][])[0]?.[0])).toBe(
      "/api/v1/organizations/o1/tenants?limit=200",
    );
  });
});

describe("listOrgTenants", () => {
  it("asks for removed tenants only when told to, and reports the server's total", async () => {
    const fetchSpy = vi.fn(async () =>
      reply({ data: [tenant("a")], meta: { has_more: false, total: 1 } }),
    );
    vi.stubGlobal("fetch", fetchSpy);
    const plain = await listOrgTenants("o1");
    expect(plain.total).toBe(1);
    await listOrgTenants("o1", { includeDeleted: true });
    const calls = fetchSpy.mock.calls as unknown[][];
    expect(String(calls[0]?.[0])).not.toContain("include_deleted");
    expect(String(calls[1]?.[0])).toContain("include_deleted=true");
  });

  it("reads every page and reports the total", async () => {
    const fetchSpy = vi.fn(async (input: string) =>
      input.includes("cursor=c1")
        ? reply({
            data: [tenant("c")],
            meta: { has_more: false, total: 3 },
          })
        : reply({
            data: [tenant("a"), tenant("b")],
            meta: { has_more: true, next_cursor: "c1", total: 3 },
          }),
    );
    vi.stubGlobal("fetch", fetchSpy);
    const result = await listOrgTenants("o1");
    expect(result.tenants.map((t) => t.id)).toEqual(["a", "b", "c"]);
    expect(result.total).toBe(3);
    expect(fetchSpy).toHaveBeenCalledTimes(2);
  });
});
