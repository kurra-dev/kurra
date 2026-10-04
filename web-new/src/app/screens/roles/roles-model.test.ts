import { i18n } from "@lingui/core";
import { describe, expect, it } from "vitest";

import type { PermissionInfo, RoleRecord } from "../../lib/types-roles";
import {
  diffPermissions,
  filterGroups,
  groupCatalog,
  groupGranted,
  hasServerCounts,
  isInUse,
  matchesRole,
  roleUsage,
  resourceLabel,
  sortRoles,
  validateName,
  writesWithoutRead,
} from "./roles-model";

// The model resolves group names through the global i18n, which the app activates at startup.
i18n.loadAndActivate({ locale: "en", messages: {} });

const p = (key: string, description = `${key} sentence`): PermissionInfo => ({
  key,
  description,
});
const catalog = [
  p("upstreams:write"),
  p("upstreams:read"),
  p("artifacts:read"),
  p("helm_registries:charts:write"),
  p("org_settings:write"),
  p("workload_identity:read"),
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

describe("groupCatalog", () => {
  it("uses the old console's group titles and order, then a group per resource, and leaves organization-scoped keys out", () => {
    const groups = groupCatalog([
      ...catalog,
      p("users:write"),
      p("npm:publish"),
      p("mystery:read"),
    ]);
    expect(groups.map((g) => g.label)).toEqual([
      "Identity and access",
      "Registries and upstream credentials",
      "Packages and publishing",
      "Helm registries",
      "Mystery",
    ]);
    expect(groups[1]?.items.map((i) => i.key)).toEqual([
      "upstreams:read",
      "upstreams:write",
    ]);
    // Within a curated group: by resource in the old order, then by key.
    expect(groups[2]?.items.map((i) => i.key)).toEqual([
      "artifacts:read",
      "npm:publish",
    ]);
    expect(groups[3]?.items[0]?.action).toBe("charts:write");
    expect(groups.flatMap((g) => g.items.map((i) => i.key))).not.toContain(
      "org_settings:write",
    );
  });

  it("labels a resource it does not know from its key", () => {
    expect(resourceLabel("go_modules")).toBe("Go modules");
    expect(resourceLabel("brand_new_thing")).toBe("Brand new thing");
  });
});

describe("groupGranted", () => {
  it("shows only what the role holds, and keeps a key the catalog lacks", () => {
    const groups = groupGranted(["artifacts:read", "mystery:read"], catalog);
    expect(groups.map((g) => g.resource)).toEqual(["artifacts", "mystery"]);
    expect(groups[0]?.label).toBe("Packages and publishing");
    expect(groups[1]?.items[0]?.description).toBe("");
  });
});

describe("filterGroups", () => {
  const groups = groupCatalog(catalog);
  it("matches key, description and group name, case-insensitively", () => {
    expect(filterGroups(groups, "ARTIFACTS:READ")).toHaveLength(1);
    expect(filterGroups(groups, "charts:write sentence")).toHaveLength(1);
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
    expect(
      writesWithoutRead(
        new Set(["upstreams:write", "helm_registries:charts:write"]),
        catalog,
      ),
    ).toEqual(["upstreams:write"]);
    expect(
      writesWithoutRead(
        new Set(["upstreams:write", "upstreams:read"]),
        catalog,
      ),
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
