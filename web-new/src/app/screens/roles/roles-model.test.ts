import { i18n } from "@lingui/core";
import { describe, expect, it } from "vitest";

import type {
  PermissionInfo,
  PermissionScope,
  PermissionVerbClass,
  RoleRecord,
} from "../../lib/types-roles";
import {
  diffPermissions,
  filterGroups,
  groupCatalog,
  groupGranted,
  hasServerCounts,
  isInUse,
  isOrgScoped,
  isRegistryScoped,
  matchesRole,
  roleUsage,
  resourceLabel,
  sortRoles,
  SYSTEM_ROLE_ORDER,
  validateName,
  writesWithoutRead,
} from "./roles-model";

// The model resolves group names through the global i18n, which the app activates at startup.
i18n.loadAndActivate({ locale: "en", messages: {} });

const p = (
  key: string,
  verb_class: PermissionVerbClass = key.endsWith(":read") ? "read" : "write",
  scope: PermissionScope = "tenant",
  description = `${key} sentence`,
): PermissionInfo => ({
  key,
  description,
  verb_class,
  scope,
  registry_scoped: scope === "registry",
});
const catalog = [
  p("registries:admin", "admin"),
  p("registries:read"),
  p("artifacts:read"),
  p("helm:publish", "publish", "registry"),
  p("org_settings:write", "write", "org"),
  p("workload_identity:read", "read", "org"),
];

const role = (over: Partial<RoleRecord>): RoleRecord => ({
  id: over.name ?? "x",
  name: "x",
  is_system: false,
  permissions: [],
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
  ...over,
});

describe("classification", () => {
  it("reads registry and organization scope from the catalog, not from the key", () => {
    expect(isRegistryScoped(p("helm:publish", "publish", "registry"))).toBe(
      true,
    );
    expect(isRegistryScoped(p("registries:read"))).toBe(false);
    // A key named like an organization key is tenant-scoped unless the catalog says otherwise.
    expect(isOrgScoped(p("org_lookalike:read"))).toBe(false);
    expect(isOrgScoped(p("org_audit:read", "read", "org"))).toBe(true);
    expect(isOrgScoped(p("sso_connections:read", "read", "org"))).toBe(true);
  });

  it("falls back to registry_scoped when an older server sends no scope", () => {
    // An older server's catalog entry has no scope (and sometimes no registry_scoped).
    const flagged = {
      key: "npm:pull",
      description: "",
      registry_scoped: true,
    } as PermissionInfo;
    const bare = { key: "npm:pull", description: "" } as PermissionInfo;
    expect(isRegistryScoped(flagged)).toBe(true);
    expect(isRegistryScoped(bare)).toBe(false);
  });
});

describe("groupCatalog", () => {
  it("groups registry permissions by verb class, the rest by resource, and leaves organization-scoped keys out", () => {
    const groups = groupCatalog([
      ...catalog,
      p("users:write"),
      p("npm:publish", "publish", "registry"),
      p("npm:pull", "pull", "registry"),
      p("oci:pull", "pull", "registry"),
      p("npm:delete", "delete", "registry"),
      p("org_audit:read", "read", "org"),
      p("mystery:read"),
    ]);
    expect(groups.map((g) => g.label)).toEqual([
      "Identity and access",
      "Registries and upstream credentials",
      "Packages and storage",
      "Pull packages",
      "Publish packages",
      "Delete packages",
      "Mystery",
    ]);
    expect(groups[1]?.items.map((i) => i.key)).toEqual([
      "registries:admin",
      "registries:read",
    ]);
    expect(groups[3]?.items.map((i) => i.key)).toEqual([
      "npm:pull",
      "oci:pull",
    ]);
    // Every ecosystem's publish key is in one group, whatever its resource.
    expect(groups[4]?.items.map((i) => i.key)).toEqual([
      "helm:publish",
      "npm:publish",
    ]);
    expect(groups[4]?.items[0]?.action).toBe("publish");
    expect(groups[5]?.items.map((i) => i.key)).toEqual(["npm:delete"]);
    const keys = groups.flatMap((g) => g.items.map((i) => i.key));
    expect(keys).not.toContain("org_settings:write");
    expect(keys).not.toContain("org_audit:read");
  });

  it("keeps a registry permission of an unknown verb class with its resource", () => {
    // An older server's catalog entry has no verb_class.
    const unclassified = {
      ...p("npm:pull", "pull", "registry"),
      verb_class: undefined,
    } as unknown as PermissionInfo;
    const groups = groupCatalog([unclassified]);
    expect(groups.map((g) => g.resource)).toEqual(["npm"]);
  });

  it("labels a resource it does not know from its key", () => {
    expect(resourceLabel("service_principals")).toBe("Service principals");
    expect(resourceLabel("brand_new_thing")).toBe("Brand new thing");
  });
});

describe("groupGranted", () => {
  it("shows only what the role holds, and keeps a key the catalog lacks", () => {
    const groups = groupGranted(
      ["artifacts:read", "helm:publish", "mystery:read"],
      catalog,
    );
    expect(groups.map((g) => g.resource)).toEqual([
      "artifacts",
      "publish",
      "mystery",
    ]);
    expect(groups[0]?.label).toBe("Packages and storage");
    expect(groups[2]?.items[0]?.description).toBe("");
  });
});

describe("filterGroups", () => {
  const groups = groupCatalog(catalog);
  it("matches key, description and group name, case-insensitively", () => {
    expect(filterGroups(groups, "ARTIFACTS:READ")).toHaveLength(1);
    expect(filterGroups(groups, "helm:publish sentence")).toHaveLength(1);
    expect(filterGroups(groups, "helm")[0]?.items).toHaveLength(1);
  });
  it("a group-name match keeps the whole group; blank keeps everything", () => {
    expect(filterGroups(groups, "credentials")[0]?.items).toHaveLength(2);
    expect(filterGroups(groups, "  ")).toHaveLength(3);
    expect(filterGroups(groups, "nothing like this")).toEqual([]);
  });
});

describe("diffPermissions", () => {
  it("lists what was added and removed, sorted", () => {
    expect(
      diffPermissions(
        new Set(["a:read", "b:read"]),
        new Set(["b:read", "c:read"]),
      ),
    ).toEqual({ added: ["c:read"], removed: ["a:read"] });
  });
});

describe("writesWithoutRead", () => {
  it("flags x:write without x:read only where the catalog has x:read", () => {
    const withTokens = [
      ...catalog,
      p("tokens:read"),
      p("tokens:write"),
      p("tokens:self"),
      p("bucket:write"),
    ];
    expect(
      writesWithoutRead(
        new Set(["tokens:write", "tokens:self", "bucket:write"]),
        withTokens,
      ),
    ).toEqual(["tokens:write"]);
    expect(
      writesWithoutRead(new Set(["tokens:write", "tokens:read"]), withTokens),
    ).toEqual([]);
  });
});

describe("validateName", () => {
  const roles = [
    role({ name: "admin", is_system: true, id: "a" }),
    role({ name: "Deploy bot", id: "d" }),
  ];
  it("requires a name, caps it, and refuses one already in use (any case)", () => {
    expect(validateName("   ", roles)).toBe("required");
    expect(validateName("x".repeat(65), roles)).toBe("too-long");
    expect(validateName("ADMIN", roles)).toBe("taken");
    expect(validateName("deploy BOT", roles)).toBe("taken");
    expect(validateName("Release", roles)).toBeNull();
  });
  it("counts characters, not UTF-16 units, like the server", () => {
    expect(validateName("😀".repeat(64), roles)).toBeNull();
    expect(validateName("😀".repeat(65), roles)).toBe("too-long");
  });
  it("lets a role keep its own name", () => {
    expect(validateName("Deploy bot", roles, "d")).toBeNull();
  });
});

describe("sortRoles and matchesRole", () => {
  const rows = [
    role({ name: "zeta" }),
    role({ name: "auditor", is_system: true }),
    role({ name: "admin", is_system: true }),
    role({ name: "alpha", description: "ships releases" }),
  ];
  it("puts system roles first in product order, custom roles by name", () => {
    const { system, custom } = sortRoles(rows);
    expect(system.map((r) => r.name)).toEqual(["admin", "auditor"]);
    expect(custom.map((r) => r.name)).toEqual(["alpha", "zeta"]);
  });
  it("orders the five system roles by their current names", () => {
    expect([...SYSTEM_ROLE_ORDER]).toEqual([
      "admin",
      "security_manager",
      "publisher",
      "reader",
      "auditor",
    ]);
    const { system } = sortRoles(
      ["reader", "auditor", "publisher", "admin", "security_manager"].map(
        (name) => role({ name, is_system: true }),
      ),
    );
    expect(system.map((r) => r.name)).toEqual([...SYSTEM_ROLE_ORDER]);
  });
  it("searches name, description and the text shown for a system role", () => {
    expect(matchesRole(rows[3]!, "releases")).toBe(true);
    expect(
      matchesRole(rows[2]!, "every permission", [
        "Admin",
        "Every permission in the tenant.",
      ]),
    ).toBe(true);
    expect(matchesRole(rows[2]!, "every permission")).toBe(false);
    expect(matchesRole(rows[0]!, "alpha")).toBe(false);
  });
});

describe("roleUsage", () => {
  const bot = role({ name: "bot", id: "b" });
  const counts = { byRole: { bot: 4 }, truncated: true };
  it("prefers the server's counts, tokens included", () => {
    const u = roleUsage(
      { ...bot, member_count: 1, token_count: 2 },
      counts,
      true,
    );
    expect(u).toEqual({ members: 1, atLeast: false, tokens: 2 });
    expect(isInUse(u)).toBe(true);
    expect(
      isInUse(
        roleUsage(
          { ...bot, member_count: 0, token_count: 0 },
          undefined,
          false,
        ),
      ),
    ).toBe(false);
  });
  it("falls back to the client-side member count, with no token count", () => {
    expect(roleUsage(bot, counts, true)).toEqual({
      members: 4,
      atLeast: true,
      tokens: undefined,
    });
    expect(roleUsage(bot, undefined, true).members).toBeUndefined();
    expect(roleUsage(bot, counts, false).members).toBeUndefined();
  });
  it("detects a server that sends counts", () => {
    expect(hasServerCounts([bot])).toBe(false);
    expect(hasServerCounts([{ ...bot, member_count: 0 }])).toBe(true);
  });
});
