// Pure rules of Access > Service principals: which roles may bound a principal, which permissions one of its tokens may
// hold, and reading the server's refusals. The server enforces all of it; the page never offers what it would refuse.
import { APIError } from "../../lib/api";
import type { PermissionInfo, RoleRecord } from "../../lib/types-roles";
import { isRegistryScoped } from "../roles/roles-model";

/** The system roles that may bound a service principal. Admin, auditor and security manager may not. */
export const CEILING_SYSTEM_ROLES = ["publisher", "reader"] as const;

export const SP_READ = "service_principals:read";
export const SP_WRITE = "service_principals:write";

export interface CeilingRole {
  name: string;
  system: boolean;
  /** The role's registry permissions; null when they aren't known (the roles or the catalog didn't load). */
  keys: string[] | null;
  /** Registry permissions of the role the caller doesn't hold: the server refuses such a role (403). */
  missing: string[];
}

const isSystemCeiling = (name: string) =>
  (CEILING_SYSTEM_ROLES as readonly string[]).includes(name);

/** Publisher and reader by their verb classes, for a build whose roles can't be read (they are fixed server side). */
function systemKeys(
  name: string,
  catalog: readonly PermissionInfo[],
): string[] {
  const classes = name === "publisher" ? ["pull", "publish"] : ["pull"];
  return catalog
    .filter(
      (p) =>
        isRegistryScoped(p) &&
        p.verb_class !== undefined &&
        classes.includes(p.verb_class),
    )
    .map((p) => p.key)
    .sort();
}

/** The registry permissions a role grants: from its record when there is one, else (system roles) from the catalog. */
export function roleRegistryKeys(
  name: string,
  roles: readonly RoleRecord[] | undefined,
  catalog: readonly PermissionInfo[] | undefined,
): string[] | null {
  if (!catalog) return null;
  const byKey = new Map(catalog.map((p) => [p.key, p]));
  const record = roles?.find((r) => r.name === name);
  if (record) {
    return record.permissions
      .filter((k) => {
        const info = byKey.get(k);
        return info !== undefined && isRegistryScoped(info);
      })
      .sort();
  }
  return isSystemCeiling(name) ? systemKeys(name, catalog) : null;
}

/** A custom role may bound a principal when it holds at least one permission and every one acts on a registry. */
export function isCeilingCustomRole(
  role: RoleRecord,
  catalog: readonly PermissionInfo[],
): boolean {
  if (role.is_system || role.permissions.length === 0) return false;
  const byKey = new Map(catalog.map((p) => [p.key, p]));
  return role.permissions.every((k) => {
    const info = byKey.get(k);
    return info !== undefined && isRegistryScoped(info);
  });
}

/**
 * The roles offered as a principal's ceiling: publisher and reader always, then the tenant's custom roles of registry
 * permissions only (only when both the roles and the catalog are known), each with what the caller lacks of it.
 */
export function ceilingRoles(
  roles: readonly RoleRecord[] | undefined,
  catalog: readonly PermissionInfo[] | undefined,
  held: readonly string[],
): CeilingRole[] {
  const heldSet = new Set(held);
  const entry = (name: string, system: boolean): CeilingRole => {
    const keys = roleRegistryKeys(name, roles, catalog);
    return {
      name,
      system,
      keys,
      missing: keys ? keys.filter((k) => !heldSet.has(k)) : [],
    };
  };
  const custom =
    roles && catalog
      ? roles
          .filter((r) => isCeilingCustomRole(r, catalog))
          .map((r) => r.name)
          .sort((a, b) => a.localeCompare(b))
      : [];
  return [
    ...CEILING_SYSTEM_ROLES.map((n) => entry(n, true)),
    ...custom.map((n) => entry(n, false)),
  ];
}

/**
 * What a principal's token may be given, as a catalog for the token form: registry permissions only, within the
 * principal's role when its permissions are known. The form then keeps only what the caller holds.
 */
export function mintCatalog(
  catalog: readonly PermissionInfo[],
  roleKeys: readonly string[] | null,
): PermissionInfo[] {
  const inRole = roleKeys ? new Set(roleKeys) : null;
  return catalog.filter(
    (p) => isRegistryScoped(p) && (!inRole || inRole.has(p.key)),
  );
}

/** The first characters of an id, enough to tell principals apart in a list. */
export const shortId = (id: string) => id.slice(0, 8);

/** The permission keys a 422 names, from details like "npm:publish is not granted by the service principal's role". */
export function refusedKeys(error: unknown): string[] {
  if (!(error instanceof APIError)) return [];
  return (error.details ?? [])
    .filter((d) => d.field === "permissions")
    .map((d) => d.message.split(" ")[0] ?? "")
    .filter(Boolean);
}

export type MintRefusal =
  | { kind: "outside-role"; keys: string[] }
  | { kind: "not-registry"; keys: string[] }
  | { kind: "disabled" }
  | { kind: "registry-not-held" }
  | { kind: "gone" };

/** The service-principal-specific refusals of a mint; anything else is the personal token form's to explain. */
export function mintRefusal(error: unknown): MintRefusal | null {
  if (!(error instanceof APIError)) return null;
  const fields = (error.details ?? []).map((d) => d.field);
  if (error.status === 409) return { kind: "disabled" };
  if (error.status === 404) return { kind: "gone" };
  if (
    error.status === 403 &&
    error.code === "permission_escalation" &&
    fields.includes("registry_scope")
  )
    return { kind: "registry-not-held" };
  if (error.status === 422) {
    const details = error.details ?? [];
    if (details.some((d) => /not a registry permission/.test(d.message)))
      return { kind: "not-registry", keys: refusedKeys(error) };
    if (
      details.some((d) => /not granted by the service principal/.test(d.message)) ||
      /role does not grant/.test(error.message)
    )
      return { kind: "outside-role", keys: refusedKeys(error) };
  }
  return null;
}

export type PrincipalRefusal =
  | { kind: "role-not-allowed" }
  | { kind: "role-not-held"; keys: string[] }
  | { kind: "name-taken" }
  | { kind: "name-invalid" }
  | { kind: "description-invalid" }
  | { kind: "gone" }
  | { kind: "forbidden" };

/** A create or update refusal, by what the reader can fix. */
export function principalRefusal(error: unknown): PrincipalRefusal | null {
  if (!(error instanceof APIError)) return null;
  const field = error.details?.[0]?.field;
  if (error.status === 422 && field === "role")
    return { kind: "role-not-allowed" };
  if (error.status === 422 && field === "name") return { kind: "name-invalid" };
  if (error.status === 422 && field === "description")
    return { kind: "description-invalid" };
  if (error.status === 403 && error.code === "permission_escalation")
    return {
      kind: "role-not-held",
      keys: (error.details ?? [])
        .filter((d) => d.field === "permissions")
        .map((d) => d.message),
    };
  if (error.status === 403) return { kind: "forbidden" };
  if (error.status === 409) return { kind: "name-taken" };
  if (error.status === 404) return { kind: "gone" };
  return null;
}

/** The 501 a build without a service principal store answers. */
export const isNotAvailable = (error: unknown) =>
  error instanceof APIError && error.status === 501;
