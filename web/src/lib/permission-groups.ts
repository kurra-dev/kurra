// Client-side-only presentation grouping for the Phase 4 permission
// catalog (GET /permissions) — the backend has no notion of "groups",
// just a flat rbac.PermissionInfo list (see internal/rbac/rbac.go), so
// CustomRoleForm needs somewhere to turn 34 checkboxes into something a
// human can scan. Mirrors internal/rbac/permissions.go's own Core/
// Enterprise grouping and comment structure — keep this in sync with
// AllPermissions() if a key is ever added or renamed there.
export interface PermissionGroup {
  title: string;
  keys: string[];
}

export const PERMISSION_GROUPS: PermissionGroup[] = [
  {
    title: "Identity & access",
    keys: [
      "users:read",
      "users:write",
      "sessions:revoke",
      "tokens:read",
      "tokens:write",
      "roles:read",
      "roles:write",
    ],
  },
  {
    title: "Upstreams & credentials",
    keys: [
      "upstreams:read",
      "upstreams:write",
      "credentials:read",
      "credentials:write",
    ],
  },
  {
    title: "Artifacts & publishing",
    keys: [
      "artifacts:read",
      "oci_images:read",
      "oci:push",
      "npm:publish",
      "bucket:read",
      "bucket:write",
    ],
  },
  {
    title: "Governance & SBOM",
    keys: ["governance:read", "governance:write", "sbom:read", "sbom:retry"],
  },
  {
    title: "Helm registries",
    keys: [
      "helm_registries:read",
      "helm_registries:write",
      "helm_registries:charts:write",
    ],
  },
  {
    title: "Organization",
    keys: [
      "usage:read",
      "settings:read",
      "settings:write",
      "upstream_access:write",
    ],
  },
];

// ORG_SCOPED_KEYS mirrors internal/rbac.OrgScopedPermissions() exactly —
// catalog entries whose real route lives under /organizations/:org_id,
// reaching across every tenant in the org (or the org's own record)
// rather than staying inside the one tenant a custom role is scoped to.
// The server already rejects these (rbac.ErrOrgScopedPermission); this
// is groupPermissions' client-side mirror so the form doesn't even
// offer them as a checkbox to begin with, rather than letting a caller
// select one and only finding out it's invalid on submit.
export const ORG_SCOPED_KEYS = new Set<string>([
  "org_tenants:read",
  "org_tenants:write",
  "org_settings:read",
  "org_settings:write",
  "entitlements:read",
  "organizations:read",
  "organizations:write",
  "org_memberships:write",
  "sso_connections:write",
]);

// ENTERPRISE_KEYS mirrors permissions.go's "Enterprise" block exactly —
// used to badge a permission (or a whole group, when every key in it is
// enterprise-only) as Enterprise in the form, matching the real
// entitlement.FeatureCustomRoles gate: a key here still shows up and is
// selectable at any tier (the catalog itself is licensed regardless, per
// decision 9), it's the badge alone that flags "this needs a license to
// matter."
export const ENTERPRISE_KEYS = new Set<string>([
  "governance:read",
  "governance:write",
  "sbom:read",
  "sbom:retry",
  "helm_registries:read",
  "helm_registries:write",
  "helm_registries:charts:write",
  "org_memberships:write",
  "sso_connections:write",
  "upstream_access:write",
]);

// groupPermissions buckets a flat catalog into PERMISSION_GROUPS' order,
// preserving each group's declared key order and appending a trailing
// "Other" group for anything the map above doesn't know about yet — so a
// permission the catalog adds tomorrow still renders (uncategorized)
// rather than silently vanishing from the form.
export function groupPermissions<T extends { key: string }>(
  catalog: T[],
): { title: string; enterprise: boolean; items: T[] }[] {
  // Dropped entirely, not just left out of every named group — see
  // ORG_SCOPED_KEYS' doc. Without this they'd still surface via the
  // trailing "Other" group below.
  catalog = catalog.filter((p) => !ORG_SCOPED_KEYS.has(p.key));
  const byKey = new Map(catalog.map((p) => [p.key, p]));
  const seen = new Set<string>();
  const groups = PERMISSION_GROUPS.map((g) => {
    const items = g.keys
      .map((k) => byKey.get(k))
      .filter((p): p is T => {
        if (!p) return false;
        seen.add(p.key);
        return true;
      });
    return {
      title: g.title,
      enterprise:
        items.length > 0 && items.every((p) => ENTERPRISE_KEYS.has(p.key)),
      items,
    };
  }).filter((g) => g.items.length > 0);

  const leftover = catalog.filter((p) => !seen.has(p.key));
  if (leftover.length > 0) {
    groups.push({
      title: "Other",
      enterprise: leftover.every((p) => ENTERPRISE_KEYS.has(p.key)),
      items: leftover,
    });
  }
  return groups;
}
