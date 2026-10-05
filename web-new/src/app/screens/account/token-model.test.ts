import { describe, expect, it } from "vitest";

import type { PermissionInfo } from "../../lib/types-roles";
import { grantable, presetKeys, reconcile } from "./token-model";

const p = (key: string, registryScoped: boolean): PermissionInfo => ({
  key,
  description: key,
  registry_scoped: registryScoped,
});

const CATALOG: PermissionInfo[] = [
  p("npm:pull", true),
  p("npm:publish", true),
  p("npm:unpublish", true),
  p("oci:pull", true),
  p("oci:push", true),
  p("helm:read", true),
  p("go_modules:write", true),
  p("terraform:pull", true),
  p("tokens:write", false),
  p("users:read", false),
  p("registries:admin", false),
];
const ALL = new Set(CATALOG.map((c) => c.key));

describe("grantable", () => {
  it("offers only what the person holds", () => {
    const held = new Set(["npm:pull", "tokens:write"]);
    expect(grantable(CATALOG, held, false).map((c) => c.key)).toEqual([
      "npm:pull",
      "tokens:write",
    ]);
  });

  it("offers only registry permissions once registries are chosen", () => {
    expect(grantable(CATALOG, ALL, true).map((c) => c.key)).not.toContain(
      "tokens:write",
    );
    expect(grantable(CATALOG, ALL, true).map((c) => c.key)).toContain(
      "npm:pull",
    );
  });

  it("treats a catalog without the flag as having no registry permissions", () => {
    const old: PermissionInfo[] = [{ key: "npm:pull", description: "x" }];
    expect(grantable(old, ALL, true)).toEqual([]);
  });
});

describe("presetKeys", () => {
  it("install and pull selects every pull permission, and nothing that publishes", () => {
    expect([...presetKeys("pull", CATALOG, ALL)].sort()).toEqual([
      "helm:read",
      "npm:pull",
      "oci:pull",
      "terraform:pull",
    ]);
  });

  it("install, pull and publish adds what puts packages into a registry", () => {
    const keys = presetKeys("publish", CATALOG, ALL);
    for (const k of ["npm:pull", "npm:publish", "oci:push", "go_modules:write"])
      expect(keys.has(k)).toBe(true);
    for (const k of ["tokens:write", "users:read", "registries:admin"])
      expect(keys.has(k)).toBe(false);
  });

  it("never selects what the person doesn't hold", () => {
    const held = new Set(["npm:pull", "oci:push"]);
    expect([...presetKeys("publish", CATALOG, held)].sort()).toEqual([
      "npm:pull",
      "oci:push",
    ]);
  });

  it("none selects nothing", () => {
    expect(presetKeys("none", CATALOG, ALL).size).toBe(0);
  });
});

describe("reconcile", () => {
  it("drops a selected permission the offered list no longer allows, and says which", () => {
    const offered = grantable(CATALOG, ALL, true);
    const { kept, dropped } = reconcile(
      new Set(["npm:pull", "tokens:write", "users:read"]),
      offered,
    );
    expect(kept).toEqual(["npm:pull"]);
    expect(dropped).toEqual(["tokens:write", "users:read"]);
  });

  it("keeps everything when nothing is limited", () => {
    const { kept, dropped } = reconcile(
      new Set(["npm:pull", "tokens:write"]),
      grantable(CATALOG, ALL, false),
    );
    expect(kept).toEqual(["npm:pull", "tokens:write"]);
    expect(dropped).toEqual([]);
  });
});
