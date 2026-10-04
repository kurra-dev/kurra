// The single table behind the menu, the command palette and the go-to chains. Labels and sub-links are the
// console's own tabs (web/src/screens/*-layout.tsx); gating mirrors web/ (Compliance needs governance:read,
// Organization Settings and Tenants use the permissions its landing logic checks); paths are the same as
// under /dashboard/. Flip `implemented` when a route exists in this app.
import type {
  ShellNavItemData,
  ShellSectionData,
  ShellSectionId,
} from "@/components/shell";
import type { IconName } from "@/components/icon";

import { APP_BASE } from "../lib/paths";
import type { Entitlements, ShellCounts } from "../lib/types-shell";

/** The existing console, served under the same origin. */
export const OLD_APP_BASE = "/dashboard";

export const SEARCH_PATH = "/packages";
export const SEARCH_ID = "search";

export type NavCount = keyof ShellCounts;

export interface NavItem {
  /** The shell item id ("governance" is special: it carries the attention count). */
  id: string;
  section: ShellSectionId;
  label: string;
  /** Path below the app base, identical in both apps. */
  path: string;
  /** true: a route exists in this app (router link); false: full navigation to the same path under /dashboard/. */
  implemented: boolean;
  /** Hidden without this permission (SHL-08). */
  permission?: string;
  /** Shown but marked locked while the organization lacks this entitlement. */
  entitlement?: keyof Entitlements;
  count?: NavCount;
  keywords?: readonly string[];
}

export interface NavSection {
  id: ShellSectionId;
  label: string;
  icon: IconName;
  /** Section-level permission: hides the whole section (SHL-08). */
  permission?: string;
}

export const NAV_SECTIONS: readonly NavSection[] = [
  { id: "registry", label: "Registry", icon: "section-registry" },
  { id: "access", label: "Access", icon: "section-access" },
  {
    id: "compliance",
    label: "Compliance",
    icon: "section-compliance",
    permission: "governance:read",
  },
  { id: "organization", label: "Organization", icon: "section-organization" },
];

export const NAV_ITEMS: readonly NavItem[] = [
  {
    id: "registry.mirrors",
    section: "registry",
    label: "Mirrors",
    path: "/registry/mirrors",
    implemented: true,
    count: "mirrors",
    keywords: ["upstreams", "proxy", "cache"],
  },
  {
    id: "registry.hosted",
    section: "registry",
    label: "Hosted",
    path: "/registry/hosted",
    implemented: true,
    entitlement: "hosted_registry",
    count: "hosted",
    keywords: ["publish", "private", "internal packages"],
  },
  {
    id: "registry.credentials",
    section: "registry",
    label: "Credentials",
    path: "/registry/credentials",
    implemented: false,
    count: "credentials",
  },
  {
    id: "registry.access",
    section: "registry",
    label: "Access",
    path: "/registry/access",
    implemented: false,
    entitlement: "advanced_rbac",
  },
  {
    id: "access.members",
    section: "access",
    label: "Members",
    path: "/access/users",
    implemented: false,
    count: "members",
    keywords: ["users"],
  },
  {
    id: "access.tokens",
    section: "access",
    label: "Tokens",
    path: "/access/tokens",
    implemented: false,
    count: "tokens",
  },
  {
    id: "access.permissions",
    section: "access",
    label: "Permissions",
    path: "/access/rbac",
    implemented: false,
    keywords: ["rbac"],
  },
  {
    id: "access.roles",
    section: "access",
    label: "Roles",
    path: "/access/rbac/roles",
    implemented: true,
    entitlement: "custom_roles",
  },
  {
    id: "governance",
    section: "compliance",
    label: "Governance",
    path: "/compliance/governance",
    implemented: true,
    permission: "governance:read",
    entitlement: "artifact_governance",
    count: "governance",
    keywords: ["quarantine", "blocked", "isolated", "review"],
  },
  {
    id: "compliance.advisories",
    section: "compliance",
    label: "Security advisories",
    path: "/compliance/security",
    implemented: true,
    permission: "governance:read",
    keywords: ["cve", "vulnerabilities"],
  },
  {
    id: "compliance.policies",
    section: "compliance",
    label: "Policies",
    path: "/compliance/policies",
    implemented: true,
    permission: "governance:read",
  },
  {
    id: "organization.settings",
    section: "organization",
    label: "Settings",
    path: "/organization/settings",
    implemented: false,
    permission: "org_memberships:write",
  },
  {
    id: "organization.tenants",
    section: "organization",
    label: "Tenants",
    path: "/organization/tenants",
    implemented: false,
    permission: "org_tenants:read",
    count: "tenants",
  },
  {
    id: "organization.activity",
    section: "organization",
    label: "Activity",
    path: "/organization/activity",
    implemented: true,
    keywords: ["audit"],
  },
  {
    id: "organization.usage",
    section: "organization",
    label: "Usage & entitlements",
    path: "/organization/usage",
    implemented: false,
    keywords: ["plan", "limits"],
  },
];

/** Search is a router link into this app; it is not one of the four sections. */
export const SEARCH_ITEM = {
  id: SEARCH_ID,
  label: "Search",
  path: SEARCH_PATH,
  implemented: true,
} as const;

/** The URL a nav destination links to: this app when implemented, else the same path in the old app. */
export function hrefFor(item: { path: string; implemented: boolean }): string {
  return `${item.implemented ? APP_BASE : OLD_APP_BASE}${item.path}`;
}

export const searchHref = hrefFor(SEARCH_ITEM);

export interface NavAccess {
  permissions: readonly string[];
  /** undefined while loading: nothing is marked locked until it is known. */
  entitlements?: Entitlements;
}

const allowed = (permission: string | undefined, access: NavAccess) =>
  permission === undefined || access.permissions.includes(permission);

const FEATURE_NAMES: Partial<Record<keyof Entitlements, string>> = {
  advanced_rbac: "Advanced RBAC",
  artifact_governance: "Artifact governance",
  custom_roles: "Custom roles",
  hosted_registry: "Hosted registry",
};

/** The tooltip reason for a locked item (G-52: names the feature). */
export function lockedReason(item: NavItem): string | undefined {
  if (!item.entitlement) return undefined;
  const name = FEATURE_NAMES[item.entitlement] ?? item.label;
  return `${name} is not included in this plan.`;
}

/** Whether the item's entitlement is known to be off (a locked state, not hidden: web/ shows the page's locked view). */
export function isLocked(item: NavItem, access: NavAccess): boolean {
  return (
    item.entitlement !== undefined &&
    access.entitlements !== undefined &&
    access.entitlements[item.entitlement] === false
  );
}

/** The four sections with gating and counts applied, in the shell's data shape. */
export function buildSections(
  access: NavAccess,
  counts: ShellCounts,
): ShellSectionData[] {
  return NAV_SECTIONS.map((section) => {
    const items: ShellNavItemData[] = NAV_ITEMS.filter(
      (i) => i.section === section.id,
    ).map((item) => {
      const count = item.count ? counts[item.count] : undefined;
      const base: ShellNavItemData = {
        id: item.id,
        label: item.label,
        href: hrefFor(item),
        hidden: !allowed(item.permission, access),
      };
      if (item.id === "governance") {
        // Amber attention count: only when there is something to review (Isolated overrides).
        return count && count > 0 ? { ...base, attention: { count } } : base;
      }
      return count !== undefined ? { ...base, count } : base;
    });
    return {
      id: section.id,
      label: section.label,
      icon: section.icon,
      items,
      hidden: !allowed(section.permission, access),
    };
  });
}

/** The nav item (or Search) whose path is the longest prefix of `pathname` (a path below the app base). */
export function currentNavId(pathname: string): string | null {
  const matches = (path: string) =>
    pathname === path || pathname.startsWith(`${path}/`);
  if (matches(SEARCH_PATH)) return SEARCH_ID;
  let best: NavItem | null = null;
  for (const item of NAV_ITEMS) {
    if (matches(item.path) && (!best || item.path.length > best.path.length)) {
      best = item;
    }
  }
  return best?.id ?? null;
}

/** Look up a nav item by the href the shell renders (used by the link renderer for the locked mark). */
export function itemByHref(href: string): NavItem | undefined {
  return NAV_ITEMS.find((i) => hrefFor(i) === href);
}

/** The items a person can reach (permission gate applied), in menu order. */
export function visibleItems(access: NavAccess): NavItem[] {
  return NAV_SECTIONS.flatMap((section) =>
    allowed(section.permission, access)
      ? NAV_ITEMS.filter(
          (i) => i.section === section.id && allowed(i.permission, access),
        )
      : [],
  );
}
