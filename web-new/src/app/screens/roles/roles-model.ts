// Pure rules for Access > Roles: permission grouping by resource, filtering, diffs, advisory checks, name validation.
import type { PermissionInfo, RoleRecord } from "../../lib/types-roles";

/**
 * Catalog keys whose route is organization-wide (internal/rbac.OrgScopedPermissions). The server rejects them in a
 * tenant role (422), so the picker never offers them. Keep in sync with that list.
 */
export const ORG_SCOPED_KEYS: ReadonlySet<string> = new Set([
  "org_tenants:read",
  "org_tenants:write",
  "org_settings:read",
  "org_settings:write",
  "entitlements:read",
  "organizations:read",
  "organizations:write",
  "org_memberships:write",
  "sso_connections:write",
  "network_allowlist:read",
  "network_allowlist:write",
  "workload_identity:read",
  "workload_identity:write",
]);

/** The five built-in roles, in the order the product presents them (least to most privileged, then the auditor). */
export const SYSTEM_ROLE_ORDER = [
  "admin",
  "security_manager",
  "member",
  "read_only",
  "auditor",
] as const;

/** What each system role is for (the catalog has no text for roles). Unknown names show their API description. */
export const SYSTEM_ROLE_BLURB: Readonly<Record<string, string>> = {
  admin: "Full tenant configuration.",
  security_manager: "Governance overrides and SBOM retry.",
  member: "Day-to-day use; can create their own token.",
  read_only: "Sees everything, changes nothing.",
  auditor: "Compliance visibility, including governance history.",
};

const RESOURCE_LABELS: Readonly<Record<string, string>> = {
  artifacts: "Artifacts",
  audit: "Audit log",
  bucket: "Storage bucket",
  cargo: "Cargo",
  composer_packages: "Composer packages",
  credentials: "Credentials",
  go_modules: "Go modules",
  governance: "Governance",
  helm_registries: "Helm registries",
  license_policy: "License policy",
  maven: "Maven",
  npm: "npm",
  nuget: "NuGet",
  oci: "OCI",
  oci_images: "OCI images",
  provenance: "Provenance",
  pypi: "PyPI",
  roles: "Roles",
  rpm_packages: "RPM packages",
  rubygems: "RubyGems",
  sbom: "SBOM",
  sessions: "Sessions",
  settings: "Settings",
  terraform_modules: "Terraform modules",
  tokens: "Tokens",
  upstream_access: "Upstream access",
  upstreams: "Upstreams",
  usage: "Usage",
  users: "Users",
};

export const resourceOf = (key: string): string => key.split(":")[0] ?? key;
/** `charts:write` for `helm_registries:charts:write`. */
export const actionOf = (key: string): string =>
  key.split(":").slice(1).join(":");

const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
export const resourceLabel = (resource: string): string =>
  RESOURCE_LABELS[resource] ?? capitalize(resource.replace(/_/g, " "));

export interface PermissionItem {
  key: string;
  action: string;
  description: string;
}
export interface PermissionGroup {
  /** The curated group id, or the key's resource for a key no curated group claims. */
  resource: string;
  label: string;
  items: PermissionItem[];
}

/**
 * The curated groups the old console's role form used (web/src/lib/permission-groups.ts), in its order, widened to the keys
 * the catalog has since gained. A key claimed by none falls back to a group of its own resource, listed after these.
 */
const CURATED: ReadonlyArray<{
  id: string;
  label: string;
  resources: readonly string[];
}> = [
  {
    id: "identity",
    label: "Identity & access",
    resources: ["users", "sessions", "tokens", "roles"],
  },
  {
    id: "upstreams",
    label: "Upstreams & credentials",
    resources: ["upstreams", "credentials", "upstream_access"],
  },
  {
    id: "artifacts",
    label: "Artifacts & publishing",
    resources: [
      "artifacts",
      "oci_images",
      "oci",
      "npm",
      "maven",
      "nuget",
      "cargo",
      "pypi",
      "rubygems",
      "go_modules",
      "terraform_modules",
      "composer_packages",
      "rpm_packages",
      "bucket",
    ],
  },
  {
    id: "governance",
    label: "Governance & SBOM",
    resources: ["governance", "sbom", "provenance", "license_policy", "audit"],
  },
  {
    id: "helm",
    label: "Helm registries",
    resources: ["helm_registries"],
  },
  {
    id: "organization",
    label: "Organization",
    resources: ["usage", "settings"],
  },
];

const curatedOf = (resource: string) =>
  CURATED.findIndex((g) => g.resources.includes(resource));

function build(items: PermissionItem[]): PermissionGroup[] {
  const groups = new Map<string, PermissionGroup>();
  for (const item of items) {
    const resource = resourceOf(item.key);
    const c = curatedOf(resource);
    const id = c === -1 ? resource : CURATED[c]!.id;
    const group = groups.get(id) ?? {
      resource: id,
      label: c === -1 ? resourceLabel(resource) : CURATED[c]!.label,
      items: [],
    };
    group.items.push(item);
    groups.set(id, group);
  }
  const order = (g: PermissionGroup) =>
    CURATED.findIndex((c) => c.id === g.resource);
  // Within a curated group the old order holds: by resource as listed above, then read before write (alphabetical).
  const within = (c: number, item: PermissionItem) =>
    c === -1 ? 0 : CURATED[c]!.resources.indexOf(resourceOf(item.key));
  return [...groups.values()]
    .map((g) => {
      const c = order(g);
      return {
        ...g,
        items: g.items.sort(
          (a, b) => within(c, a) - within(c, b) || a.key.localeCompare(b.key),
        ),
      };
    })
    .sort((a, b) => {
      const ia = order(a);
      const ib = order(b);
      if (ia !== -1 || ib !== -1) {
        return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
      }
      return a.label.localeCompare(b.label);
    });
}

/** The assignable catalog (organization-scoped keys left out) in the curated groups. */
export function groupCatalog(
  catalog: readonly PermissionInfo[],
): PermissionGroup[] {
  return build(
    catalog
      .filter((p) => !ORG_SCOPED_KEYS.has(p.key))
      .map((p) => ({
        key: p.key,
        action: actionOf(p.key),
        description: p.description,
      })),
  );
}

/** Only what a role holds, in the same groups. A key the catalog does not know still shows, without a description. */
export function groupGranted(
  granted: readonly string[],
  catalog: readonly PermissionInfo[],
): PermissionGroup[] {
  const known = new Map(catalog.map((p) => [p.key, p.description]));
  return build(
    [...new Set(granted)].map((key) => ({
      key,
      action: actionOf(key),
      description: known.get(key) ?? "",
    })),
  );
}

/** Keep the groups and items matching `query` (key, description or resource name); a group-name match keeps the whole group. */
export function filterGroups(
  groups: readonly PermissionGroup[],
  query: string,
): PermissionGroup[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...groups];
  const out: PermissionGroup[] = [];
  for (const g of groups) {
    if (g.label.toLowerCase().includes(q) || g.resource.includes(q)) {
      out.push(g);
      continue;
    }
    const items = g.items.filter(
      (i) =>
        i.key.toLowerCase().includes(q) ||
        i.description.toLowerCase().includes(q),
    );
    if (items.length > 0) out.push({ ...g, items });
  }
  return out;
}

export interface PermissionDiff {
  added: string[];
  removed: string[];
}
export function diffPermissions(
  base: ReadonlySet<string>,
  next: ReadonlySet<string>,
): PermissionDiff {
  return {
    added: [...next].filter((k) => !base.has(k)).sort(),
    removed: [...base].filter((k) => !next.has(k)).sort(),
  };
}

/** `x:write` keys picked without `x:read` while the catalog has it: legal for the server, usually a mistake. */
export function writesWithoutRead(
  selected: ReadonlySet<string>,
  catalog: readonly PermissionInfo[],
): string[] {
  const keys = new Set(catalog.map((p) => p.key));
  return [...selected]
    .filter((k) => {
      if (!k.endsWith(":write")) return false;
      const read = k.replace(/:write$/, ":read");
      return keys.has(read) && !selected.has(read);
    })
    .sort();
}

export const NAME_MAX = 64;

export type NameProblem = "required" | "too-long" | "taken";
/** The server's rule: trimmed, non-empty, at most 64 characters, unique case-insensitively among every visible role. */
export function validateName(
  name: string,
  roles: readonly RoleRecord[],
  ownId?: string,
): NameProblem | null {
  const trimmed = name.trim();
  if (!trimmed) return "required";
  if ([...trimmed].length > NAME_MAX) return "too-long";
  const lower = trimmed.toLowerCase();
  if (roles.some((r) => r.id !== ownId && r.name.toLowerCase() === lower))
    return "taken";
  return null;
}

export function sortRoles(roles: readonly RoleRecord[]): {
  system: RoleRecord[];
  custom: RoleRecord[];
} {
  const rank = (name: string) => {
    const i = (SYSTEM_ROLE_ORDER as readonly string[]).indexOf(name);
    return i === -1 ? SYSTEM_ROLE_ORDER.length : i;
  };
  return {
    system: roles
      .filter((r) => r.is_system)
      .sort(
        (a, b) => rank(a.name) - rank(b.name) || a.name.localeCompare(b.name),
      ),
    custom: roles
      .filter((r) => !r.is_system)
      .sort((a, b) => a.name.localeCompare(b.name)),
  };
}

/** The role search: name, description, the system blurb, and the permission keys the role grants. */
export function matchesRole(role: RoleRecord, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return (
    role.name.toLowerCase().includes(q) ||
    (role.description ?? "").toLowerCase().includes(q) ||
    (SYSTEM_ROLE_BLURB[role.name] ?? "").toLowerCase().includes(q) ||
    role.permissions.some((k) => k.toLowerCase().includes(q))
  );
}

export interface RoleUsage {
  /** Undefined when no count is known (an older server and no `users:read`, or the count is still loading). */
  members: number | undefined;
  /** True when the number is a lower bound (the client-side count stopped at its page limit). */
  atLeast: boolean;
  /** Only a server that sends `token_count` can say; undefined on an older one. */
  tokens: number | undefined;
}

/**
 * Who holds a role. The server's `member_count` and `token_count` win when present (feature detection: an older server omits
 * them); otherwise members come from the client-side count of the user list and tokens are unknown.
 */
export function roleUsage(
  role: RoleRecord,
  counts: { byRole: Record<string, number>; truncated: boolean } | undefined,
  canCount: boolean,
): RoleUsage {
  if (typeof role.member_count === "number") {
    return {
      members: role.member_count,
      atLeast: false,
      tokens: role.token_count,
    };
  }
  if (!canCount || !counts) {
    return { members: undefined, atLeast: false, tokens: undefined };
  }
  const members = counts.byRole[role.name] ?? 0;
  return {
    members,
    atLeast: counts.truncated && members > 0,
    tokens: undefined,
  };
}

/** Deleting is refused (409) while any member or token holds the role. */
export const isInUse = (u: RoleUsage): boolean =>
  (u.members ?? 0) > 0 || (u.tokens ?? 0) > 0;

/** True when the server sent counts on any role: the client-side member read is then not needed. */
export const hasServerCounts = (roles: readonly RoleRecord[] | undefined) =>
  !!roles?.some((r) => typeof r.member_count === "number");
