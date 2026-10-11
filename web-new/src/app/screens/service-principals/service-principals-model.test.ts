import { describe, expect, it } from "vitest";

import { APIError } from "../../lib/api";
import type { PermissionInfo, RoleRecord } from "../../lib/types-roles";
import {
  ceilingRoles,
  mintCatalog,
  mintRefusal,
  principalRefusal,
  roleRegistryKeys,
} from "./service-principals-model";
import { validateServicePrincipalsSearch } from "./service-principals-state";

const CATALOG: PermissionInfo[] = (
  [
    ["artifacts:read", "read", "tenant"],
    ["npm:pull", "pull", "registry"],
    ["npm:publish", "publish", "registry"],
    ["npm:delete", "delete", "registry"],
    ["oci:pull", "pull", "registry"],
    ["users:read", "read", "tenant"],
  ] as const
).map(([key, verb_class, scope]) => ({
  key,
  description: key,
  verb_class,
  scope,
  registry_scoped: scope === "registry",
}));

const role = (
  name: string,
  permissions: string[],
  is_system = false,
): RoleRecord => ({
  id: name,
  name,
  is_system,
  permissions,
  created_at: "",
  updated_at: "",
});

describe("ceiling roles", () => {
  it("always offers publisher and reader, by their verb classes when roles can't be read", () => {
    const roles = ceilingRoles(undefined, CATALOG, ["npm:pull", "oci:pull"]);
    expect(roles.map((r) => r.name)).toEqual(["publisher", "reader"]);
    expect(roles[0]?.keys).toEqual(["npm:publish", "npm:pull", "oci:pull"]);
    expect(roles[0]?.missing).toEqual(["npm:publish"]);
    expect(roles[1]?.keys).toEqual(["npm:pull", "oci:pull"]);
    expect(roles[1]?.missing).toEqual([]);
  });

  it("adds custom roles whose every permission acts on a registry, never admin or a mixed role", () => {
    const roles = ceilingRoles(
      [
        role("admin", ["users:read"], true),
        role("publisher", ["artifacts:read", "npm:pull", "npm:publish"], true),
        role("reader", ["artifacts:read", "npm:pull"], true),
        role("pull-only", ["npm:pull"]),
        role("mixed", ["npm:pull", "users:read"]),
        role("empty", []),
        role("unknown-key", ["cargo:pull"]),
      ],
      CATALOG,
      ["npm:pull"],
    );
    expect(roles.map((r) => r.name)).toEqual([
      "publisher",
      "reader",
      "pull-only",
    ]);
    // A system role's record wins over the verb classes; only its registry permissions count.
    expect(roles[0]?.keys).toEqual(["npm:publish", "npm:pull"]);
    expect(roles[0]?.missing).toEqual(["npm:publish"]);
  });

  it("doesn't know a custom role's permissions without the roles", () => {
    expect(roleRegistryKeys("pull-only", undefined, CATALOG)).toBeNull();
    expect(roleRegistryKeys("reader", undefined, undefined)).toBeNull();
  });
});

describe("mint catalog", () => {
  it("keeps registry permissions within the role, or every registry permission when the role is unknown", () => {
    expect(mintCatalog(CATALOG, ["npm:pull"]).map((p) => p.key)).toEqual([
      "npm:pull",
    ]);
    expect(mintCatalog(CATALOG, null).map((p) => p.key)).toEqual([
      "npm:pull",
      "npm:publish",
      "npm:delete",
      "oci:pull",
    ]);
  });
});

describe("refusals", () => {
  const err = (
    status: number,
    code: string,
    message: string,
    details?: { field: string; message: string }[],
  ) => new APIError(status, code, message, details);

  it("reads a mint refusal by what can be fixed", () => {
    expect(
      mintRefusal(
        err(422, "validation_error", "x", [
          {
            field: "permissions",
            message: "npm:pull is not granted by the service principal's role",
          },
        ]),
      ),
    ).toEqual({ kind: "outside-role", keys: ["npm:pull"] });
    expect(
      mintRefusal(
        err(422, "validation_error", "x", [
          { field: "permissions", message: "users:read is not a registry permission" },
        ]),
      ),
    ).toEqual({ kind: "not-registry", keys: ["users:read"] });
    expect(mintRefusal(err(409, "conflict", "disabled"))).toEqual({
      kind: "disabled",
    });
    expect(
      mintRefusal(
        err(403, "permission_escalation", "x", [
          { field: "registry_scope", message: "all" },
        ]),
      ),
    ).toEqual({ kind: "registry-not-held" });
    // The personal token form explains these itself.
    expect(
      mintRefusal(
        err(403, "permission_escalation", "x", [
          { field: "permissions", message: "npm:publish" },
        ]),
      ),
    ).toBeNull();
    expect(
      mintRefusal(
        err(422, "validation_error", "x", [
          { field: "registry_ids", message: "not found" },
        ]),
      ),
    ).toBeNull();
  });

  it("reads a create or update refusal", () => {
    expect(
      principalRefusal(
        err(422, "validation_error", "x", [{ field: "role", message: "x" }]),
      ),
    ).toEqual({ kind: "role-not-allowed" });
    expect(
      principalRefusal(
        err(403, "permission_escalation", "x", [
          { field: "permissions", message: "oci:publish" },
        ]),
      ),
    ).toEqual({ kind: "role-not-held", keys: ["oci:publish"] });
    expect(principalRefusal(err(409, "conflict", "taken"))).toEqual({
      kind: "name-taken",
    });
    expect(principalRefusal(err(403, "forbidden", "no"))).toEqual({
      kind: "forbidden",
    });
  });
});

describe("search", () => {
  it("keeps the create token page only with a principal, and drops malformed values", () => {
    expect(
      validateServicePrincipalsSearch({ principal: "sp1", form: "token" }),
    ).toEqual({ principal: "sp1", form: "token" });
    expect(validateServicePrincipalsSearch({ form: "token" })).toEqual({});
    expect(
      validateServicePrincipalsSearch({ create: "1", edit: "", x: 1 }),
    ).toEqual({ create: true });
  });
});
