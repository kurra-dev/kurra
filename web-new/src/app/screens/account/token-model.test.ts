import { describe, expect, it } from "vitest";

import type {
  PermissionInfo,
  PermissionScope,
  PermissionVerbClass,
} from "../../lib/types-roles";
import { grantable, presetKeys, reconcile } from "./token-model";

const p = (
  key: string,
  verb_class: PermissionVerbClass,
  scope: PermissionScope,
): PermissionInfo => ({
  key,
  description: key,
  verb_class,
  scope,
  registry_scoped: scope === "registry",
});

const CATALOG: PermissionInfo[] = [
  p("npm:pull", "pull", "registry"),
  p("npm:publish", "publish", "registry"),
  p("npm:delete", "delete", "registry"),
  p("oci:pull", "pull", "registry"),
  p("oci:publish", "publish", "registry"),
  p("oci:delete", "delete", "registry"),
  p("helm:pull", "pull", "registry"),
  p("go:publish", "publish", "registry"),
  p("terraform:pull", "pull", "registry"),
  p("tokens:write", "write", "tenant"),
  p("tokens:self", "write", "tenant"),
  p("users:read", "read", "tenant"),
  p("registries:admin", "admin", "tenant"),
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
    const keys = grantable(CATALOG, ALL, true).map((c) => c.key);
    expect(keys).not.toContain("tokens:write");
    expect(keys).not.toContain("registries:admin");
    expect(keys).toContain("npm:pull");
    expect(keys).toContain("npm:delete");
  });

  it("reads the scope from the catalog, so a tenant permission is never registry-limited", () => {
    const tenantPull = [p("npm:pull", "pull", "tenant")];
    expect(grantable(tenantPull, ALL, true)).toEqual([]);
  });

  it("treats a catalog without scope or the flag as having no registry permissions", () => {
    // An older server's catalog entry has no verb_class, scope or registry_scoped.
    const old = [{ key: "npm:pull", description: "x" }] as PermissionInfo[];
    expect(grantable(old, ALL, true)).toEqual([]);
  });

  it("accepts an older server's registry_scoped flag when there is no scope", () => {
    // An older server's catalog entry has no verb_class or scope.
    const old = [
      { key: "npm:pull", description: "x", registry_scoped: true },
    ] as PermissionInfo[];
    expect(grantable(old, ALL, true).map((c) => c.key)).toEqual(["npm:pull"]);
  });
});

describe("presetKeys", () => {
  it("install and pull selects every pull permission, and nothing that publishes or deletes", () => {
    expect([...presetKeys("pull", CATALOG, ALL)].sort()).toEqual([
      "helm:pull",
      "npm:pull",
      "oci:pull",
      "terraform:pull",
    ]);
  });

  it("install, pull and publish adds the publish permissions", () => {
    const keys = presetKeys("publish", CATALOG, ALL);
    for (const k of ["npm:pull", "npm:publish", "oci:publish", "go:publish"])
      expect(keys.has(k)).toBe(true);
    for (const k of ["tokens:write", "users:read", "registries:admin"])
      expect(keys.has(k)).toBe(false);
  });

  it("never selects a delete permission, even for someone who holds every one", () => {
    const keys = presetKeys("publish", CATALOG, ALL);
    expect([...keys].filter((k) => k.endsWith(":delete"))).toEqual([]);
    expect(keys.has("npm:delete")).toBe(false);
    expect(keys.has("oci:delete")).toBe(false);
  });

  it("classifies by verb_class, not by the key's name", () => {
    const odd = [
      p("x:pull", "publish", "registry"),
      p("y:publish", "pull", "registry"),
      p("z:anything", "delete", "registry"),
    ];
    const held = new Set(odd.map((o) => o.key));
    expect([...presetKeys("pull", odd, held)]).toEqual(["y:publish"]);
    expect([...presetKeys("publish", odd, held)].sort()).toEqual([
      "x:pull",
      "y:publish",
    ]);
  });

  it("selects nothing from a catalog without verb classes", () => {
    // An older server's catalog entry has no verb_class or scope.
    const old = [
      { key: "npm:pull", description: "x", registry_scoped: true },
    ] as PermissionInfo[];
    expect(presetKeys("pull", old, new Set(["npm:pull"])).size).toBe(0);
  });

  it("never selects what the person doesn't hold", () => {
    const held = new Set(["npm:pull", "oci:publish"]);
    expect([...presetKeys("publish", CATALOG, held)].sort()).toEqual([
      "npm:pull",
      "oci:publish",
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
