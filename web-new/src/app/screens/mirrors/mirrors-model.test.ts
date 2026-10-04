import { describe, expect, it } from "vitest";

import { reg } from "../registry-common/registries-stub";
import {
  addressOf,
  appliedFilterCount,
  applyFilters,
  effectiveSort,
  looksLikeCidr,
  matchesQuery,
  mirrorHref,
  sortRows,
} from "./mirrors-model";
import { statesOf, validateMirrorsSearch } from "./mirrors-state";

const rows = [
  reg({
    id: "npmjs",
    display_name: "npm",
    upstream_url: "https://registry.npmjs.org",
    seed_key: "npmjs",
  }),
  reg({
    id: "hub",
    ecosystem: "docker",
    display_name: "Docker Hub",
    upstream_url: "https://registry-1.docker.io",
    created_at: "2026-02-01T00:00:00Z",
  }),
  reg({
    id: "deb",
    ecosystem: "apt",
    display_name: "Debian",
    upstream_url: "https://deb.debian.org/debian",
    created_at: "2026-04-01T00:00:00Z",
  }),
];

describe("validateMirrorsSearch", () => {
  it("keeps known params and drops empty, stale and malformed ones", () => {
    expect(
      validateMirrorsSearch({
        q: "x",
        eco: "npm,pypi",
        state: "removed",
        sort: "ecosystem",
        dir: "desc",
        mirror: "m1",
        edit: "m2",
        new: "helm-oci",
      }),
    ).toEqual({
      q: "x",
      eco: "npm,pypi",
      state: "removed",
      sort: "ecosystem",
      dir: "desc",
      mirror: "m1",
      edit: "m2",
      new: "helm-oci",
    });
    const dropped = validateMirrorsSearch({
      q: "",
      sort: "bogus",
      dir: "desc",
    });
    expect(dropped.q).toBeUndefined();
    expect(dropped.sort).toBeUndefined();
    // A direction without a valid sort means nothing.
    expect(dropped.dir).toBeUndefined();
  });

  it("reads the states asked for, active alone by default, unknown values dropped", () => {
    expect(statesOf(undefined)).toEqual(["active"]);
    expect(statesOf("purged,active")).toEqual(["active", "purged"]);
    expect(statesOf("bogus")).toEqual(["active"]);
  });
});

describe("list model", () => {
  it("addresses a path-addressed mirror by its path and a hostname-addressed one by its host", () => {
    expect(addressOf(rows[0]!)).toBe("/npm/npmjs/");
    expect(addressOf(rows[1]!)).toBe("hub.registry.test");
  });

  it("searches name, slug, address, upstream and ecosystem", () => {
    expect(matchesQuery(rows[0]!, "NPMJS")).toBe(true);
    expect(matchesQuery(rows[1]!, "registry-1.docker")).toBe(true);
    expect(matchesQuery(rows[2]!, "debian.org")).toBe(true);
    expect(matchesQuery(rows[2]!, "apt")).toBe(true);
    expect(matchesQuery(rows[2]!, "zzz")).toBe(false);
    expect(matchesQuery(rows[2]!, "  ")).toBe(true);
  });

  it("filters by ecosystem and counts every applied filter, the default state excluded", () => {
    expect(applyFilters(rows, { eco: "docker,apt" }).map((r) => r.id)).toEqual([
      "hub",
      "deb",
    ]);
    expect(appliedFilterCount({})).toBe(0);
    expect(appliedFilterCount({ state: "active" })).toBe(0);
    expect(appliedFilterCount({ eco: "npm,apt", q: "x" })).toBe(3);
    expect(appliedFilterCount({ state: "active,removed" })).toBe(2);
    expect(appliedFilterCount({ state: "removed" })).toBe(1);
  });

  it("sorts by name by default, then ecosystem, then added, in either direction", () => {
    expect(effectiveSort({})).toEqual({ key: "name", direction: "asc" });
    const ids = (key: "name" | "ecosystem" | "created", dir: "asc" | "desc") =>
      sortRows(rows, key, dir).map((r) => r.id);
    expect(ids("name", "asc")).toEqual(["deb", "hub", "npmjs"]);
    expect(ids("name", "desc")).toEqual(["npmjs", "hub", "deb"]);
    // apt, npm, OCI (Docker): by the ecosystem's display name.
    expect(ids("ecosystem", "asc")).toEqual(["deb", "npmjs", "hub"]);
    expect(ids("created", "desc")).toEqual(["deb", "npmjs", "hub"]);
  });

  it("recognises a CIDR range", () => {
    for (const ok of [
      "10.0.0.0/8",
      "192.168.1.0/24",
      "2001:db8::/32",
      " 10.0.0.1/32 ",
    ])
      expect(looksLikeCidr(ok), ok).toBe(true);
    for (const bad of [
      "",
      "10.0.0.0",
      "10.0.0.0/33",
      "300.0.0.0/8",
      "10.0.0/8",
      "x/8",
      "::1/129",
    ])
      expect(looksLikeCidr(bad), bad).toBe(false);
  });

  it("links a mirror to the list with its drawer open", () => {
    expect(mirrorHref("a b")).toBe(
      "/dashboard-new/registry/mirrors?mirror=a%20b",
    );
  });
});
