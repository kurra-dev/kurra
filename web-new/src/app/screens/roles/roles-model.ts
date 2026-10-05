// Pure rules for Access > Roles: permission grouping by resource, filtering, diffs, advisory checks, name validation.
import { i18n, type MessageDescriptor } from "@lingui/core";
import { msg } from "@lingui/core/macro";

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

// Group and resource names are descriptors resolved when a group is built, so they follow the active locale.
const RESOURCE_LABELS: Readonly<Record<string, MessageDescriptor>> = {
  artifacts: msg({ id: "roles.resource.artifacts", message: "Packages" }),
  audit: msg({ id: "roles.resource.audit", message: "Audit log" }),
  bucket: msg({ id: "roles.resource.bucket", message: "Storage bucket" }),
  cargo: msg({ id: "roles.resource.cargo", message: "Cargo" }),
  composer_packages: msg({
    id: "roles.resource.composer-packages",
    message: "Composer packages",
  }),
  credentials: msg({
    id: "roles.resource.credentials",
    message: "Upstream credentials",
  }),
  go_modules: msg({ id: "roles.resource.go-modules", message: "Go modules" }),
  governance: msg({ id: "roles.resource.governance", message: "Governance" }),
  helm_registries: msg({
    id: "roles.resource.helm-registries",
    message: "Helm registries",
  }),
  license_policy: msg({
    id: "roles.resource.license-policy",
    message: "License policy",
  }),
  maven: msg({ id: "roles.resource.maven", message: "Maven" }),
  npm: msg({ id: "roles.resource.npm", message: "npm" }),
  nuget: msg({ id: "roles.resource.nuget", message: "NuGet" }),
  oci: msg({ id: "roles.resource.oci", message: "Docker" }),
  oci_images: msg({
    id: "roles.resource.oci-images",
    message: "Docker images",
  }),
  provenance: msg({ id: "roles.resource.provenance", message: "Provenance" }),
  pypi: msg({ id: "roles.resource.pypi", message: "PyPI" }),
  roles: msg({ id: "roles.resource.roles", message: "Roles" }),
  rpm_packages: msg({
    id: "roles.resource.rpm-packages",
    message: "RPM packages",
  }),
  rubygems: msg({ id: "roles.resource.rubygems", message: "RubyGems" }),
  sbom: msg({ id: "roles.resource.sbom", message: "SBOM" }),
  sessions: msg({ id: "roles.resource.sessions", message: "Sessions" }),
  settings: msg({ id: "roles.resource.settings", message: "Settings" }),
  terraform_modules: msg({
    id: "roles.resource.terraform-modules",
    message: "Terraform modules",
  }),
  tokens: msg({ id: "roles.resource.tokens", message: "Tokens" }),
  upstream_access: msg({
    id: "roles.resource.upstream-access",
    message: "Upstream access",
  }),
  upstreams: msg({ id: "roles.resource.upstreams", message: "Registries" }),
  registries: msg({ id: "roles.resource.registries", message: "Registries" }),
  usage: msg({ id: "roles.resource.usage", message: "Usage" }),
  users: msg({ id: "roles.resource.users", message: "Members" }),
};

export const resourceOf = (key: string): string => key.split(":")[0] ?? key;
/** `charts:write` for `helm_registries:charts:write`. */
export const actionOf = (key: string): string =>
  key.split(":").slice(1).join(":");

// A resource with no entry above is named from its key (a key the catalog gained after this list).
const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
export const resourceLabel = (resource: string): string => {
  const known = RESOURCE_LABELS[resource];
  return known ? i18n._(known) : capitalize(resource.replace(/_/g, " "));
};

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
  label: MessageDescriptor;
  resources: readonly string[];
}> = [
  {
    id: "identity",
    label: msg({
      id: "roles.group.identity",
      message: "Identity and access",
      comment:
        "Name of a group of permissions about members, sessions, tokens and roles.",
    }),
    resources: ["users", "sessions", "tokens", "roles"],
  },
  {
    id: "upstreams",
    label: msg({
      id: "roles.group.registries",
      message: "Registries and upstream credentials",
      comment:
        "Name of a group of permissions about registries, upstream credentials and upstream access. The permission keys in it still use the older word upstreams.",
    }),
    resources: ["upstreams", "credentials", "upstream_access"],
  },
  {
    id: "artifacts",
    label: msg({
      id: "roles.group.packages",
      message: "Packages and publishing",
      comment:
        "Name of a group of permissions about reading and publishing packages.",
    }),
    resources: [
      "artifacts",
      "oci_images",
      "oci",
      "helm",
      "npm",
      "maven",
      "nuget",
      "cargo",
      "pypi",
      "rubygems",
      "go",
      "go_modules",
      "terraform",
      "terraform_modules",
      "composer",
      "composer_packages",
      "rpm",
      "rpm_packages",
      "apt",
      "apt_packages",
      "apk",
      "apk_packages",
      "bucket",
    ],
  },
  {
    id: "governance",
    label: msg({
      id: "roles.group.governance",
      message: "Governance and SBOM",
      comment:
        "Name of a group of permissions about governance, SBOMs, provenance, license policy and the audit log. SBOM means software bill of materials.",
    }),
    resources: ["governance", "sbom", "provenance", "license_policy", "audit"],
  },
  {
    id: "helm",
    label: msg({
      id: "roles.group.helm",
      message: "Helm registries",
      comment: "Name of a group of permissions about Helm registries.",
    }),
    resources: ["helm_registries"],
  },
  {
    id: "organization",
    label: msg({
      id: "roles.group.organization",
      message: "Organization",
      comment: "Name of a group of permissions about usage and settings.",
    }),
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
      label: c === -1 ? resourceLabel(resource) : i18n._(CURATED[c]!.label),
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

/**
 * The role search: name, description, the permission keys the role grants, and `shown` (the display name and summary
 * the screen writes for a system role).
 */
export function matchesRole(
  role: RoleRecord,
  query: string,
  shown: readonly (string | undefined)[] = [],
): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return (
    role.name.toLowerCase().includes(q) ||
    (role.description ?? "").toLowerCase().includes(q) ||
    shown.some((s) => (s ?? "").toLowerCase().includes(q)) ||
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
