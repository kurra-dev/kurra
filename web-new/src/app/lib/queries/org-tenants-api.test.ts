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
  it("uses meta.total from a newer server in a single request, even above one page", async () => {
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

  it("counts a single page from an older server by its length", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => reply({ data: [tenant("a"), tenant("b")] })),
    );
    await expect(countOrgTenants("o1")).resolves.toBe(2);
  });

  it("reads every page from an older server that has more than one", async () => {
    const fetchSpy = vi.fn(async (input: string) =>
      input.includes("cursor=c1")
        ? reply({ data: [tenant("c")], meta: { has_more: false } })
        : reply({
            data: [tenant("a"), tenant("b")],
            meta: { has_more: true, next_cursor: "c1" },
          }),
    );
    vi.stubGlobal("fetch", fetchSpy);
    await expect(countOrgTenants("o1")).resolves.toBe(3);
    expect(fetchSpy).toHaveBeenCalledTimes(2);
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

  it("leaves total undefined on an older server", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        reply({ data: [tenant("a")], meta: { has_more: false } }),
      ),
    );
    expect((await listOrgTenants("o1")).total).toBeUndefined();
  });
});
