// The single table behind the menu, the command palette and the go-to chains. Labels and sub-links are the
// console's own tabs. Every sub-link names the read permission its page needs, so a
// person never sees a link to a page that would only show them a no-access state (SHL-08; Compliance needs
// governance:read, Organization Settings and Tenants use the permissions its landing logic checks). Every Organization item needs an
// organization key, which only an organization role grants, so a tenant admin without one sees no Organization
// section. Paths are below the app base. Flip `implemented` when a route exists in this app; until then the
// item shows in the menu as an entry that is not a link, and stays out of the palette and the go-to chains.
//
// Labels and keywords are message descriptors, resolved with `i18n._` when the menu or palette is built, so
// callers that memoize the result must depend on the active locale.
import { i18n, type MessageDescriptor } from "@lingui/core";
import { msg } from "@lingui/core/macro";

import type {
  ShellNavItemData,
  ShellSectionData,
  ShellSectionId,
} from "@/components/shell";
import type { IconName } from "@/components/icon";

import { APP_BASE } from "../lib/paths";
import type { Entitlements, ShellCounts } from "../lib/types-shell";

export const SEARCH_PATH = "/packages";
export const SEARCH_ID = "search";

export type NavCount = keyof ShellCounts;

export interface NavItem {
  /** The shell item id ("governance" is special: it carries the attention count). */
  id: string;
  section: ShellSectionId;
  label: MessageDescriptor;
  /** Path below the app base. */
  path: string;
  /** true: a route exists in this app (router link); false: the page is not built yet and the item is not a link. */
  implemented: boolean;
  /** Hidden without this permission (SHL-08). */
  permission?: string;
  /** Shown but marked locked while the organization lacks this entitlement. */
  entitlement?: keyof Entitlements;
  count?: NavCount;
  /** Search terms for the palette, comma separated, in the language of the label. Only terms the page covers. */
  keywords?: MessageDescriptor;
}

export interface NavSection {
  id: ShellSectionId;
  label: MessageDescriptor;
  icon: IconName;
  /** Section-level permission: hides the whole section (SHL-08). */
  permission?: string;
}

export const NAV_SECTIONS: readonly NavSection[] = [
  {
    id: "registry",
    label: msg({
      id: "navigation.section-registry",
      message: "Registry",
      comment:
        "Name of the menu section that holds mirrors, hosted registries and upstream credentials.",
    }),
    icon: "section-registry",
  },
  {
    id: "access",
    label: msg({
      id: "navigation.section-access",
      message: "Access",
      comment:
        "Name of the menu section that holds members, tokens, service principals and roles.",
    }),
    icon: "section-access",
  },
  {
    id: "compliance",
    label: msg({
      id: "navigation.section-compliance",
      message: "Compliance",
      comment:
        "Name of the menu section that holds governance, security advisories and policies.",
    }),
    icon: "section-compliance",
    permission: "governance:read",
  },
  {
    id: "organization",
    label: msg({
      id: "navigation.section-organization",
      message: "Organization",
      comment:
        "Name of the menu section that holds organization settings, tenants, activity and usage.",
    }),
    icon: "section-organization",
  },
];

export const NAV_ITEMS: readonly NavItem[] = [
  {
    id: "registry.mirrors",
    section: "registry",
    label: msg({
      id: "navigation.item-mirrors",
      message: "Mirrors",
      comment:
        "Menu link to the list of mirrors, the registries that cache packages from an upstream.",
    }),
    path: "/registry/mirrors",
    implemented: true,
    permission: "registries:read",
    count: "mirrors",
    keywords: msg({
      id: "navigation.keywords-mirrors",
      message: "upstream, cache, pull-through",
      comment:
        "Words people may type in the command palette to find the Mirrors page. Comma separated. Not shown.",
    }),
  },
  {
    id: "registry.hosted",
    section: "registry",
    label: msg({
      id: "navigation.item-hosted",
      message: "Hosted",
      comment:
        "Menu link to the list of hosted registries, which store packages that a team publishes to kurra.",
    }),
    path: "/registry/hosted",
    implemented: true,
    permission: "registries:read",
    entitlement: "hosted_registry",
    count: "hosted",
    keywords: msg({
      id: "navigation.keywords-hosted",
      message: "publish, internal packages",
      comment:
        "Words people may type in the command palette to find the Hosted page. Comma separated. Not shown.",
    }),
  },
  {
    id: "registry.credentials",
    section: "registry",
    label: msg({
      id: "navigation.item-credentials",
      message: "Upstream credentials",
      comment:
        "Menu link to the stored secrets that kurra uses to sign in to an upstream.",
    }),
    path: "/registry/credentials",
    implemented: true,
    permission: "credentials:read",
    count: "credentials",
  },
  {
    id: "registry.storage",
    section: "registry",
    label: msg({
      id: "navigation.item-storage",
      message: "Object storage",
      comment:
        "Menu link to the page where the tenant's S3-compatible bucket is set up. kurra keeps cached and published packages there.",
    }),
    path: "/registry/storage",
    implemented: true,
    permission: "bucket:read",
    keywords: msg({
      id: "navigation.keywords-storage",
      message: "bucket, s3, presigned, redirect, delivery",
      comment:
        "Words people may type in the command palette to find the Object storage page. Comma separated. Not shown.",
    }),
  },
  {
    id: "access.members",
    section: "access",
    label: msg({
      id: "navigation.item-members",
      message: "Members",
      comment:
        "Menu link to the people who have access to the tenant, and to invites by GitHub username.",
    }),
    path: "/access/users",
    implemented: true,
    permission: "users:read",
    count: "members",
    keywords: msg({
      id: "navigation.keywords-members",
      message: "users, people, invite",
      comment:
        "Words people may type in the command palette to find the Members page. Comma separated. Not shown.",
    }),
  },
  {
    id: "access.tokens",
    section: "access",
    label: msg({
      id: "navigation.item-tokens",
      message: "Tokens",
      comment:
        "Menu link to the tokens that let a person or a machine call kurra and install packages.",
    }),
    path: "/access/tokens",
    implemented: false,
    permission: "tokens:read",
    count: "tokens",
  },
  {
    id: "access.service-principals",
    section: "access",
    label: msg({
      id: "navigation.item-service-principals",
      message: "Service principals",
      comment:
        "Menu link to the tenant's machine identities, which own tokens for CI jobs and other automation.",
    }),
    path: "/access/service-principals",
    implemented: true,
    permission: "service_principals:read",
    keywords: msg({
      id: "navigation.keywords-service-principals",
      message: "machine identity, automation, CI, bot",
      comment:
        "Words people may type in the command palette to find the Service principals page. Comma separated. Not shown.",
    }),
  },
  {
    id: "access.roles",
    section: "access",
    label: msg({
      id: "navigation.item-roles",
      message: "Roles",
      comment:
        "Menu link to the list of roles, a role being a named set of permissions.",
    }),
    path: "/access/rbac/roles",
    implemented: true,
    permission: "roles:read",
    entitlement: "custom_roles",
    keywords: msg({
      id: "navigation.keywords-roles",
      message: "custom roles, rbac",
      comment:
        "Words people may type in the command palette to find the Roles page. Comma separated. Not shown.",
    }),
  },
  {
    id: "governance",
    section: "compliance",
    label: msg({
      id: "navigation.item-governance",
      message: "Governance",
      comment:
        "Menu link to the page where people set and clear manual decisions on packages.",
    }),
    path: "/compliance/governance",
    implemented: true,
    permission: "governance:read",
    entitlement: "artifact_governance",
    count: "governance",
    keywords: msg({
      id: "navigation.keywords-governance",
      message: "quarantine, block, allow, manual decision",
      comment:
        "Words people may type in the command palette to find the Governance page. Comma separated. Not shown.",
    }),
  },
  {
    id: "compliance.advisories",
    section: "compliance",
    label: msg({
      id: "navigation.item-advisories",
      message: "Security advisories",
      comment:
        "Menu link to the published security notices that match packages in the tenant.",
    }),
    path: "/compliance/security",
    implemented: true,
    permission: "governance:read",
    keywords: msg({
      id: "navigation.keywords-advisories",
      message: "cve, ghsa, vulnerabilities, osv",
      comment:
        "Words people may type in the command palette to find the Security advisories page. Comma separated. Not shown.",
    }),
  },
  {
    id: "compliance.blocked",
    section: "compliance",
    label: msg({
      id: "navigation.item-blocked",
      message: "Blocked packages",
      comment:
        "Menu link to the list of package versions kurra refused to serve, including ones never downloaded.",
    }),
    path: "/compliance/blocked",
    implemented: true,
    permission: "governance:read",
    keywords: msg({
      id: "navigation.keywords-blocked",
      message: "refused, quarantine, denied, gate",
      comment:
        "Words people may type in the command palette to find the Blocked packages page. Comma separated. Not shown.",
    }),
  },
  {
    id: "compliance.policies",
    section: "compliance",
    label: msg({
      id: "navigation.item-policies",
      message: "Policies",
      comment:
        "Menu link to the rules that decide which packages are quarantined or blocked automatically.",
    }),
    path: "/compliance/policies",
    implemented: true,
    permission: "governance:read",
    keywords: msg({
      id: "navigation.keywords-policies",
      message: "severity threshold, ecosystem access, fail closed",
      comment:
        "Words people may type in the command palette to find the Policies page. Comma separated. Not shown.",
    }),
  },
  {
    id: "organization.settings",
    section: "organization",
    label: msg({
      id: "navigation.item-settings",
      message: "Settings",
      comment:
        "Menu link to the settings that apply to the whole organization.",
    }),
    path: "/organization/settings",
    implemented: true,
    permission: "org_settings:read",
    keywords: msg({
      id: "navigation.keywords-settings",
      message:
        "organization name, rename, token lifetime, workload identity token ttl, single sign-on, sso, saml, oidc, identity provider, group mapping, network allowlist, private network, cidr, ssrf, workload identity, ci, github actions, gitlab, trust policy",
      comment:
        "Words people may type in the command palette to find the organization Settings page. Comma separated. Not shown.",
    }),
  },
  {
    id: "organization.members",
    section: "organization",
    label: msg({
      id: "navigation.item-organization-members",
      message: "Organization members",
      comment:
        "Menu link to the page that lists who holds an organization role (owner, auditor or viewer). Not the same as Members under Access, which lists the people of one tenant.",
    }),
    path: "/organization/members",
    implemented: true,
    permission: "org_memberships:read",
    keywords: msg({
      id: "navigation.keywords-organization-members",
      message: "owner, auditor, viewer, organization roles",
      comment:
        "Words people may type in the command palette to find the Organization members page. Comma separated. Not shown. Owner, auditor and viewer are organization role names.",
    }),
  },
  {
    id: "organization.tenants",
    section: "organization",
    label: msg({
      id: "navigation.item-tenants",
      message: "Tenants",
      comment: "Menu link to the list of tenants in the organization.",
    }),
    path: "/organization/tenants",
    implemented: true,
    permission: "org_tenants:read",
    count: "tenants",
    keywords: msg({
      id: "navigation.keywords-tenants",
      message: "workspaces, teams, environments, switch",
      comment:
        "Words people may type in the command palette to find the Tenants page. Comma separated. Not shown.",
    }),
  },
  {
    id: "organization.activity",
    section: "organization",
    label: msg({
      id: "navigation.item-activity",
      message: "Activity",
      comment:
        "Menu link to the feed of things that happened in the organization.",
    }),
    path: "/organization/activity",
    implemented: true,
    permission: "org_audit:read",
    keywords: msg({
      id: "navigation.keywords-activity",
      message: "audit log, audit, events",
      comment:
        "Words people may type in the command palette to find the Activity page. Comma separated. Not shown.",
    }),
  },
  {
    id: "organization.blocked",
    section: "organization",
    label: msg({
      id: "navigation.item-org-blocked",
      message: "Blocked packages",
      comment:
        "Menu link to the organization-wide list of package versions that kurra refused in any tenant.",
    }),
    path: "/organization/blocked",
    implemented: true,
    permission: "org_security:read",
    keywords: msg({
      id: "navigation.keywords-org-blocked",
      message:
        "quarantine, refused, vulnerable, advisory, license, release age",
      comment:
        "Words people may type in the command palette to find the organization Blocked packages page. Comma separated. Not shown.",
    }),
  },
  {
    id: "organization.jobs",
    section: "organization",
    label: msg({
      id: "navigation.item-jobs",
      message: "Background jobs",
      comment:
        "Menu link to the page that shows the work kurra does in the background, such as syncing advisories.",
    }),
    path: "/organization/jobs",
    implemented: true,
    permission: "org_jobs:read",
    keywords: msg({
      id: "navigation.keywords-jobs",
      message: "queue, worker, scheduled, periodic, sync, retry",
      comment:
        "Words people may type in the command palette to find the Background jobs page. Comma separated. Not shown.",
    }),
  },
  {
    id: "organization.usage",
    section: "organization",
    label: msg({
      id: "navigation.item-usage",
      message: "Usage and plan",
      comment:
        "Menu link to the page that shows what the tenant used and the limits of the plan.",
    }),
    path: "/organization/usage",
    implemented: false,
    permission: "entitlements:read",
    keywords: msg({
      id: "navigation.keywords-usage",
      message: "limits, requests, cache hits",
      comment:
        "Words people may type in the command palette to find the Usage and plan page. Comma separated. Not shown.",
    }),
  },
];

/** Search is a router link into this app; it is not one of the four sections. */
export const SEARCH_ITEM = {
  id: SEARCH_ID,
  label: msg({
    id: "navigation.item-search",
    message: "Search",
    comment: "Menu and palette link to the page that searches packages.",
  }),
  keywords: msg({
    id: "navigation.keywords-search",
    message: "packages, find",
    comment:
      "Words people may type in the command palette to find the Search page. Comma separated. Not shown.",
  }),
  path: SEARCH_PATH,
  implemented: true,
} as const;

/** The text of a label in the active locale. */
export const labelOf = (descriptor: MessageDescriptor): string =>
  i18n._(descriptor);

/** The palette search terms of an item in the active locale. */
export function keywordsOf(item: {
  keywords?: MessageDescriptor | undefined;
}): string[] {
  if (!item.keywords) return [];
  return i18n
    ._(item.keywords)
    .split(",")
    .map((word) => word.trim())
    .filter(Boolean);
}

/** The address of a nav destination in this app (what the shell keys it by; it only works once `implemented`). */
export function hrefFor(item: { path: string }): string {
  return `${APP_BASE}${item.path}`;
}

/** The address to link to, or undefined while the destination has no page in this app. */
export function linkFor(item: {
  path: string;
  implemented: boolean;
}): string | undefined {
  return item.implemented ? hrefFor(item) : undefined;
}

/** `linkFor` by nav item id: for a screen that links to a sibling page and must not link to one that does not exist. */
export function linkForId(id: string): string | undefined {
  const item = NAV_ITEMS.find((i) => i.id === id);
  return item ? linkFor(item) : undefined;
}

const UNAVAILABLE_REASON = msg({
  id: "navigation.unavailable",
  message: "Not available yet",
  comment:
    "Tooltip on a menu entry that has no page yet. The entry is shown so the menu stays complete, but it cannot be opened.",
});

export const searchHref = hrefFor(SEARCH_ITEM);

export interface NavAccess {
  permissions: readonly string[];
  /** undefined while loading: nothing is marked locked until it is known. */
  entitlements?: Entitlements;
}

const allowed = (permission: string | undefined, access: NavAccess) =>
  permission === undefined || access.permissions.includes(permission);

const LOCKED_REASONS: Partial<Record<keyof Entitlements, MessageDescriptor>> = {
  artifact_governance: msg({
    id: "navigation.locked-governance",
    message: "Governance requires the Enterprise plan.",
    comment:
      "Tooltip on a locked menu link. Governance is where people set manual decisions on packages.",
  }),
  custom_roles: msg({
    id: "navigation.locked-custom-roles",
    message: "Custom roles require the Enterprise plan.",
    comment:
      "Tooltip on a locked menu link. A custom role is a role the tenant defines itself.",
  }),
  hosted_registry: msg({
    id: "navigation.locked-hosted",
    message: "Hosted registries require the Enterprise plan.",
    comment:
      "Tooltip on a locked menu link. A hosted registry stores packages that a team publishes.",
  }),
};

const LOCKED_FALLBACK = msg({
  id: "navigation.locked-fallback",
  message: "This page requires the Enterprise plan.",
  comment: "Tooltip on a locked menu link whose feature has no specific text.",
});

/** The tooltip reason for a locked item (G-52: names the feature). */
export function lockedReason(item: NavItem): string | undefined {
  if (!item.entitlement) return undefined;
  return i18n._(LOCKED_REASONS[item.entitlement] ?? LOCKED_FALLBACK);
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
        label: labelOf(item.label),
        href: hrefFor(item),
        hidden: !allowed(item.permission, access),
        ...(item.implemented
          ? {}
          : { unavailable: i18n._(UNAVAILABLE_REASON) }),
      };
      if (item.id === "governance") {
        // Amber attention count: only when something is quarantined (the count is manual quarantine decisions).
        return count && count > 0 ? { ...base, attention: { count } } : base;
      }
      return count !== undefined ? { ...base, count } : base;
    });
    return {
      id: section.id,
      label: labelOf(section.label),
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
    if (
      item.implemented &&
      matches(item.path) &&
      (!best || item.path.length > best.path.length)
    ) {
      best = item;
    }
  }
  return best?.id ?? null;
}

/** Look up a nav item by the href the shell renders (used by the link renderer for the locked mark). */
export function itemByHref(href: string): NavItem | undefined {
  return NAV_ITEMS.find((i) => hrefFor(i) === href);
}

/** The items a person can open (permission gate applied, page exists), in menu order. */
export function visibleItems(access: NavAccess): NavItem[] {
  return NAV_SECTIONS.flatMap((section) =>
    allowed(section.permission, access)
      ? NAV_ITEMS.filter(
          (i) =>
            i.section === section.id &&
            i.implemented &&
            allowed(i.permission, access),
        )
      : [],
  );
}
