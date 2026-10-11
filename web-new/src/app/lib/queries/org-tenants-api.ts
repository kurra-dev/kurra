// Reading an organization's tenants (GET /organizations/{o}/tenants). Kept apart from ./org-tenants (the write calls,
// which import the shell's keys) so the shell's menu count and the Tenants screen share one reader without an import cycle.
import { request } from "../api";
import type { OrgTenant } from "../types-shell";

/** Server page size (the most it allows). */
const PAGE = 200;
/** A guard against a cursor that never ends: 5,000 tenants is far beyond any organization. */
const MAX_PAGES = 25;

export const orgTenantsPath = (orgId: string) =>
  `/api/v1/organizations/${orgId}/tenants`;

interface Page {
  data: OrgTenant[];
  meta?: { has_more?: boolean; next_cursor?: string; total?: number };
}

export interface OrgTenantsResult {
  tenants: OrgTenant[];
  /**
   * The server's count of tenants it lists (`meta.total`). Present only on a server that also sends the per-tenant counts
   * and derives the slug on create: its presence is how the page tells a newer server from an older one.
   */
  total: number | undefined;
}

/** Every tenant of the organization, by name (the server's order), reading each page. */
export async function listOrgTenants(
  orgId: string,
  options: { includeDeleted?: boolean } = {},
): Promise<OrgTenantsResult> {
  const tenants: OrgTenant[] = [];
  let total: number | undefined;
  let cursor: string | undefined;
  for (let i = 0; i < MAX_PAGES; i++) {
    const query =
      `?limit=${PAGE}` +
      (options.includeDeleted ? "&include_deleted=true" : "") +
      (cursor ? `&cursor=${encodeURIComponent(cursor)}` : "");
    const page = await request<Page>("GET", `${orgTenantsPath(orgId)}${query}`);
    tenants.push(...page.data);
    if (typeof page.meta?.total === "number") total = page.meta.total;
    cursor = page.meta?.has_more ? page.meta.next_cursor : undefined;
    if (!cursor) break;
  }
  return { tenants, total };
}

/**
 * How many tenants the organization has, for the menu. A newer server says so in `meta.total` on the first page; an older one
 * does not, so the pages are read until the end (one request in all but the largest organizations).
 */
export async function countOrgTenants(orgId: string): Promise<number> {
  const first = await request<Page>(
    "GET",
    `${orgTenantsPath(orgId)}?limit=${PAGE}`,
  );
  if (typeof first.meta?.total === "number") return first.meta.total;
  if (!first.meta?.has_more || !first.meta.next_cursor)
    return first.data.length;
  const rest: OrgTenant[] = [...first.data];
  let cursor: string | undefined = first.meta.next_cursor;
  for (let i = 1; i < MAX_PAGES && cursor; i++) {
    const page: Page = await request<Page>(
      "GET",
      `${orgTenantsPath(orgId)}?limit=${PAGE}&cursor=${encodeURIComponent(cursor)}`,
    );
    rest.push(...page.data);
    cursor = page.meta?.has_more ? page.meta.next_cursor : undefined;
  }
  return rest.length;
}
