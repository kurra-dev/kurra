// Pure logic of the Tenant switcher (SHL-14, SHL-16).
import { resolveScopeLanding } from "@/components/shell";
import type { ShellScopeData, ShellSectionData } from "@/components/shell";

import type { Me } from "../lib/types";
import type { Tenant } from "../lib/types-shell";
import { SEARCH_ID, buildSections, hrefFor, NAV_ITEMS } from "./nav";

/**
 * The scope the shell shows: the session's own Organization and Tenant, plus the Organization's Tenants the
 * caller can switch into. A session belongs to one Organization, so there is no Organization list. The Tenant
 * list falls back to the session's own entry until it loads, and always contains it so its check mark shows.
 * A session with no tenant shows `noTenantName` in its place, with no id, so no entry is checked.
 */
export function buildScope(
  me: Me,
  tenants: readonly Tenant[] | undefined,
  manageHref: string | undefined,
  noTenantName: string,
): ShellScopeData {
  const list = (tenants ?? []).map((t) => ({ id: t.id, name: t.name }));
  const organization = { id: me.organization.id, name: me.organization.name };
  if (me.tenant === null) {
    return {
      organization,
      tenant: { id: "", name: noTenantName },
      tenants: list,
      manageHref,
    };
  }
  const current = { id: me.tenant.id, name: me.tenant.name };
  return {
    organization,
    tenant: current,
    tenants: list.some((t) => t.id === current.id) ? list : [current, ...list],
    manageHref,
  };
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
