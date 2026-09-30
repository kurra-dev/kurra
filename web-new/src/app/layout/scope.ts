// Pure logic of the Organization / Tenant switcher (SHL-14, SHL-16).
import { resolveScopeLanding } from "@/components/shell";
import type { ShellScopeData, ShellSectionData } from "@/components/shell";

import type { Me } from "../lib/types";
import type { Organization, Tenant } from "../lib/types-shell";
import { SEARCH_ID, buildSections, hrefFor, NAV_ITEMS } from "./nav";

/**
 * The scope the shell shows: the session's own Organization and Tenant, plus every Organization and the
 * current Organization's Tenants the caller can switch into. Lists fall back to the session's own entry
 * until they load, and always contain the current one so its check mark shows.
 */
export function buildScope(
  me: Me,
  organizations: readonly Organization[] | undefined,
  tenants: readonly Tenant[] | undefined,
  manageHref: string | undefined,
): ShellScopeData {
  const orgs = withCurrent(
    (organizations ?? []).map((o) => ({ id: o.id, name: o.name })),
    { id: me.organization.id, name: me.organization.name },
  );
  const ts = withCurrent(
    (tenants ?? []).map((t) => ({ id: t.id, name: t.name })),
    { id: me.tenant.id, name: me.tenant.name },
  );
  return {
    organization: { id: me.organization.id, name: me.organization.name },
    tenant: { id: me.tenant.id, name: me.tenant.name },
    organizations: orgs,
    tenants: ts,
    manageHref,
  };
}

function withCurrent<T extends { id: string }>(list: T[], current: T): T[] {
  return list.some((x) => x.id === current.id) ? list : [current, ...list];
}

/**
 * Which Tenant to land in when the Organization changes: the one with the current Tenant's slug when it
 * exists there (the person keeps their place), else the first.
 */
export function pickTenantForOrg(
  tenants: readonly Tenant[],
  currentSlug: string,
): Tenant | undefined {
  return tenants.find((t) => t.slug === currentSlug) ?? tenants[0];
}

/**
 * SHL-16: where to go after a scope change, from the new session's permissions. The current page when the
 * new scope's menu still has it (or the page is Search), else the section's first sub-link.
 */
export function landingAfterSwitch(args: {
  permissions: readonly string[];
  currentId: string | null;
  currentUrl: string;
  searchUrl: string;
}): string {
  const { permissions, currentId, currentUrl, searchUrl } = args;
  if (currentId === null || currentId === SEARCH_ID) return currentUrl;
  const sections: ShellSectionData[] = buildSections({ permissions }, {});
  const landing = resolveScopeLanding(sections, currentId);
  if (landing === currentId) return currentUrl;
  const item = NAV_ITEMS.find((i) => i.id === landing);
  return item ? hrefFor(item) : searchUrl;
}
